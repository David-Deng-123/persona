package tools

import (
	"strings"

	"github.com/nwverse/persona/server/internal/node/sessionexec/record"
	"github.com/nwverse/persona/server/internal/prompts"
)

// SetWorkspace retains only the current shared rules. A full preparation
// replaces the previous set even when the last extension was removed.
// frozenSections is the exact suffix appended to the prepared instructions;
// it lets a frozen opening whose fixed instructions already carry the rules
// suppress the identical live snapshot section.
func (p *Preparations) SetWorkspace(cwd, baseline, excerpts string, frozenSections ...string) {
	key := PrepareDir(cwd)
	p.mu.Lock()
	defer p.mu.Unlock()
	if v, ok := p.dirs[key]; ok {
		v.workspace = ""
		v.workspaceSections = ""
		if baseline != "" {
			v.workspace = prompts.RenderWorkspaceUpdate(baseline, excerpts)
		}
		if len(frozenSections) > 0 {
			v.workspaceSections = frozenSections[0]
		}
		p.dirs[key] = v
	}
}

// WorkspaceSnapshot sends the current set as one section to conversations
// whose opening cannot change until compaction. DeliveryBlock suppresses
// identical sections and commits only after successful delivery. No role
// instructions, pinned descriptions or user-editable SPACE.md enter it.
// When the frozen opening's fixed instructions already end with the exact
// rules suffix the latest preparation wrote, the section is omitted: the
// same "Working with sources" block is part of the system instructions. A
// genuine rule change (or a post-compaction refresh) breaks the suffix match
// and the update is sent again with its replacement semantics.
func (p *Preparations) WorkspaceSnapshot(st record.View, requested bool, snapshot string) string {
	if !requested || snapshot == "" || st.Visitor() || st.Guest() != nil || st.GuestKind() != "" ||
		st.GuestRoomID() != "" || st.SessionProfile() != "" || !st.Opening().Frozen() {
		return snapshot
	}
	if v, ok := p.lookup(st.Cwd()); ok && v.workspace != "" {
		if v.workspaceSections != "" {
			fixed, _, _, _, _ := st.Opening().Inputs().Parts()
			if strings.HasSuffix(strings.TrimRight(fixed, "\r\n"), strings.TrimRight(v.workspaceSections, "\r\n")) {
				return snapshot
			}
		}
		return snapshot + "\n" + v.workspace
	}
	return snapshot
}
