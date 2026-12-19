package nodekit

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// PromptProfileDirect is assistant.prepare's prompt_profile for the direct profile.
const PromptProfileDirect = "direct"

// WriteSupervisionReference keeps the full main policy for direct and slim guided instructions.
// An empty reference removes a previous profile's file.
func WriteSupervisionReference(dir, profile, reference string, writeIfChanged func(string, []byte) error) error {
	path := filepath.Join(dir, prompts.SupervisionReferenceFile)
	if (profile == PromptProfileDirect || profile == "") && reference != "" {
		return writeIfChanged(path, []byte(reference))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// DirectRole reports whether a conversation with these marks takes the direct launch in a direct directory: the main
// conversation, or a direction leader the manager names for it (directLeader: its leaderDirectOn, which leaves out a
// scheduled task's own conversation and an Inbox conversation). An Inbox-origin leader keeps the standard launch here
// too, whatever the manager sent. Side chats, the background supervisor and task Agents keep the standard launch.
func DirectRole(isMain bool, role assistantwire.SupervisionRole, directLeader, inbox bool) bool {
	return isMain || (role == assistantwire.SupervisionRoleLeader && directLeader && !inbox)
}

// GuidedMainPolicy shortens the launch text only when the manager, directory and file agree.
// Callers keep the full policy in session state and process fingerprints.
func GuidedMainPolicy(cwd, prepared string, role assistantwire.SupervisionRole, policy string) string {
	if role != assistantwire.SupervisionRoleMain || policy == "" || cwd == "" || prepared != policy {
		return policy
	}
	data, err := os.ReadFile(filepath.Join(cwd, prompts.SupervisionReferenceFile))
	if err != nil || string(data) != policy {
		return policy
	}
	return prompts.RenderGuidedSupervisionPointer()
}

// AgyMainPolicy resolves the supervision instructions delivered to an Antigravity main conversation.
// Antigravity inlines supervision instructions into its session AGENTS.md rule file and enforces hardcoded protection
// boundaries on supervision paths, so it must never be instructed to read .persona-supervision.md from disk:
//   - When policy is already full inline instructions (e.g. guided mode), keep it inline instead of shortening to a pointer.
//   - When policy is a file-backed pointer (e.g. direct/autonomous mode), inline the prepared full reference when
//     available, or fall back to the inline-only pointer that omits the file-read instruction.
func AgyMainPolicy(prepared string, role assistantwire.SupervisionRole, policy string) string {
	if role != assistantwire.SupervisionRoleMain || policy == "" {
		return policy
	}
	if autonomous, ok := prompts.MatchSupervisionPointer(policy); ok {
		if prepared != "" && !strings.Contains(prepared, prompts.SupervisionReferenceFile) {
			return prepared
		}
		return prompts.RenderSupervisionPointerInline(prompts.SupervisionParts{Autonomous: autonomous})
	}
	if policy == prompts.RenderGuidedSupervisionPointer() {
		if prepared != "" && !strings.Contains(prepared, prompts.SupervisionReferenceFile) {
			return prepared
		}
		return prompts.RenderSupervisionPointerInline(prompts.SupervisionParts{})
	}
	return policy
}

// RuntimeMainPolicy applies AgyMainPolicy when delivering supervision instructions to an Antigravity main conversation.
func RuntimeMainPolicy(isAgyMain bool, prepared string, role assistantwire.SupervisionRole, policy string) string {
	if !isAgyMain {
		return policy
	}
	return AgyMainPolicy(prepared, role, policy)
}
