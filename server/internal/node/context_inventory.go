package node

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/node/agyswarm"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Enrich live local rows only. A current config cannot reconstruct an offline
// session. Runtime observations take precedence over local estimates.
func (n *Node) addContextInventory(s *proto.Session, p *codexListPass) {
	b := s.ContextBreakdown()
	if b == nil || s.Status == proto.StatusOffline || !filepath.IsAbs(n.home) || s.SourceInstanceID == agyRemoteRuntimeID {
		return
	}
	if p == nil {
		p = newCodexListPass()
	}
	out := *b
	var rule, global, config string
	switch s.Agent {
	case "codex":
		global = n.codexHomeOf(s.SessionID)
		rule = "AGENTS.md"
		config = filepath.Join(global, "config.toml")
	case "claude":
		rule = "CLAUDE.md"
		// Consult the last process scan without triggering another one.
		var profile string
		if dirs := n.cdirs; dirs != nil {
			dirs.mu.Lock()
			profile = dirs.bySession[s.SessionID].ConfigDir
			dirs.mu.Unlock()
		}
		if filepath.IsAbs(profile) {
			global = profile
		} else if !s.Assistant {
			global = n.defaultClaudeDir()
			if global != filepath.Join(n.home, ".claude") || n.sessionScope != nil || os.Getenv("CLAUDE_CONFIG_DIR") != "" {
				profile = global
			}
		}
		if !s.Assistant && (profile == "" || filepath.IsAbs(profile)) {
			config = claudeGlobalConfigPath(n.home, profile)
		}
		if len(out.MCPServers) == 0 {
			n.mu.Lock()
			tools := n.ctxTools[s.SessionID]
			n.mu.Unlock()
			if len(tools) > 0 {
				out.MCPServers = transcript.ContextMCPServers(tools, false)
			}
		}
	case agyAgent:
		if len(out.MCPServers) == 0 {
			conversation, _, _ := agyswarm.ExtractConversationID(s.SessionID, s.SourceInstanceID)
			out.MCPServers = p.agySchemas(n.agyRootKnownFor(conversation))
		}
		global = filepath.Join(n.home, ".gemini")
		rule = "GEMINI.md"
	default:
		return
	}
	if len(out.RuleSources) == 0 {
		for i, dir := range []string{s.Cwd, global} {
			if !filepath.IsAbs(dir) || i == 0 && dir == global {
				continue
			}
			info, err := p.stat(filepath.Join(dir, rule))
			if err == nil && info.Mode().IsRegular() && info.Size() > 0 && info.Size() <= 1<<20 {
				label := rule
				if dir == global {
					label = "global " + rule
				}
				out.RuleSources = append(out.RuleSources, proto.ContextRuleSource{Label: label, EstimatedTokens: transcript.EstimateTokens(info.Size())})
			}
		}
	}
	if len(out.MCPServers) == 0 && config != "" {
		out.MCPServers = p.configuredServers(config, s.Cwd)
	}
	if !out.Equal(b) {
		s.SetContextBreakdown(out.Sanitized())
	}
}

// Share the bounded config read across live sessions in the same list pass.
// A configured name alone provides no evidence of a tool count or token cost.
func (p *codexListPass) configuredServers(path, cwd string) []proto.ContextMCPServer {
	cfg, ok := p.contextConfigs[path]
	if !ok {
		if p.contextConfigs == nil {
			p.contextConfigs = make(map[string]*localMCPConfig)
		}
		cfg, _ = readCLIConfigLimited(path, 256<<10)
		p.contextConfigs[path] = cfg
	}
	if cfg == nil {
		return nil
	}
	project := cfg.Projects[filepath.Clean(cwd)]
	entries := cfg.Servers
	if len(project.Servers) > 0 {
		entries = make(map[string]localMCPConfigEntry)
		maps.Copy(entries, cfg.Servers)
		maps.Copy(entries, project.Servers)
	}
	var servers []proto.ContextMCPServer
	for _, name := range slices.Sorted(maps.Keys(entries)) {
		if entry, valid := localMCPEntry(name, path, entries[name], project.Disabled); valid && entry.Enabled {
			servers = append(servers, proto.ContextMCPServer{Name: name, ConfiguredOnly: true})
			if len(servers) == proto.ContextInventoryLimit {
				break
			}
		}
	}
	return servers
}

// AGY lists lazy tool names in the prompt. The on-disk schemas themselves
// aren't resident. Read directory entries only, once per root per list pass.
func (p *codexListPass) agySchemas(root string) []proto.ContextMCPServer {
	if cached, ok := p.contextSchemas[root]; ok {
		return cached
	}
	if p.contextSchemas == nil {
		p.contextSchemas = make(map[string][]proto.ContextMCPServer)
	}
	dir := filepath.Join(root, "mcp")
	var servers []proto.ContextMCPServer
	for _, entry := range contextEntries(dir, proto.ContextInventoryLimit) {
		if !entry.IsDir() {
			continue
		}
		server := proto.ContextMCPServer{Name: entry.Name()}
		for _, tool := range contextEntries(filepath.Join(dir, entry.Name()), 256) {
			if name, ok := strings.CutSuffix(tool.Name(), ".json"); ok && tool.Type().IsRegular() && name != "" {
				server.LazyTools++
				server.EstimatedTokens += transcript.EstimateTokens(int64(len(name) + 1))
			}
		}
		if server.LazyTools > 0 {
			servers = append(servers, server)
		}
	}
	slices.SortFunc(servers, func(a, b proto.ContextMCPServer) int { return strings.Compare(a.Name, b.Name) })
	p.contextSchemas[root] = servers
	return servers
}

func contextEntries(dir string, limit int) []os.DirEntry {
	f, err := os.Open(dir)
	if err != nil {
		return nil
	}
	defer f.Close()
	entries, _ := f.ReadDir(limit)
	return entries
}
