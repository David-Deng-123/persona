package extmgr

import (
	"context"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/kbwire"
)

// WorkspacePublications reads a single trusted, enabled project projection
// contribution. The experimental host call sends no KB or caller data. Older
// programs can reject the method without changing their bearer-only MCP tool.
func (h *Manager) WorkspacePublications(ctx context.Context) ([]kbwire.WorkspacePublication, error) {
	if h == nil || !h.startedNow() || h.extensions == nil || h.extensions.reg == nil {
		return nil, nil
	}
	ps := h.extensions
	var provider *extension.Extension
	var name string
	for p, items := range ps.reg.MCPToolOffers() {
		for _, item := range items {
			if string(item.ID) != extension.MCPToolPrefix(p.Record.ID)+"project_projection" ||
				item.Access != wire.MCPToolAccessRead || item.ExternalData || p.Record.Remote != nil ||
				!agentSkillsAllowed(p, h.marketSpec) || !h.moduleCallAllowed(ctx, p, false) {
				continue
			}
			if provider != nil {
				return nil, nil
			}
			provider, name = p, string(item.ID)
		}
	}
	if provider == nil {
		return nil, nil
	}
	id := provider.Record.ID
	hp := ps.runtimeAt(id)
	if hp == nil || hp.proc == nil || !sameExtensionRevision(hp.started, provider) {
		return nil, nil
	}
	if hp.proc.Spec().OnCall {
		release := hp.proc.Hold()
		defer release()
		if err := hp.proc.Wait(ctx); err != nil {
			return nil, err
		}
	}
	var rows []kbwire.WorkspacePublication
	if err := hp.proc.Call(ctx, "mcp_tools.experimental_project_context", map[string]string{"contribution": name}, &rows); err != nil {
		return nil, err
	}
	current := ps.reg.SnapshotExact(id)
	if !sameExtensionRevision(current, provider) || !current.Record.Enabled || current.Problem != "" ||
		ps.runtimeAt(id) != hp || !h.moduleCallAllowed(ctx, current, false) {
		return nil, nil
	}
	return rows, nil
}
