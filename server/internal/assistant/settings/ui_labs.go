package settings

import "github.com/nwverse/persona/server/internal/assistantwire"

// UILabsChanged distinguishes an explicit opt-out from an unset preference.
func UILabsChanged(before, after assistantwire.UILabs) bool {
	return before.TaskDetailTabs != after.TaskDetailTabs ||
		assistantwire.LabChoiceOf(before.FocusedDirections) != assistantwire.LabChoiceOf(after.FocusedDirections)
}

// PatchUILabs checks the device's last read inside the settings transaction.
func PatchUILabs(current *assistantwire.UILabs, patch assistantwire.UILabs, expected map[string]*bool) error {
	// Check all requested fields before applying any part of the patch.
	if want, ok := expected["focused_directions"]; ok && patch.FocusedDirections != nil &&
		assistantwire.LabChoiceOf(current.FocusedDirections) != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if want, ok := expected["task_detail_tabs"]; ok && patch.TaskDetailTabs != assistantwire.LabUnset &&
		current.TaskDetailTabs != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if patch.FocusedDirections != nil {
		current.FocusedDirections = patch.FocusedDirections
	}
	if patch.TaskDetailTabs != assistantwire.LabUnset {
		current.TaskDetailTabs = patch.TaskDetailTabs
	}
	return nil
}
