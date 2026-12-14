package settings

import "github.com/nwverse/persona/server/internal/assistantwire"

// UILabsChanged distinguishes an explicit opt-out from an unset preference.
func UILabsChanged(before, after assistantwire.UILabs) bool {
	return before != after
}

type LabResets struct {
	focus, tabs, icons, mainContext bool
}

// UILabResets recognizes explicit nulls only when the client supplied its last observed value.
func UILabResets(patch assistantwire.UILabs, expected map[string]*bool, present func(string) bool) LabResets {
	reset := func(key string, value assistantwire.LabChoice) bool {
		_, ok := expected[key]
		return ok && value == assistantwire.LabUnset && present(key)
	}
	return LabResets{
		focus:       reset("focused_directions", patch.FocusedDirections),
		tabs:        reset("task_detail_tabs", patch.TaskDetailTabs),
		icons:       reset("rpg_role_icons", patch.RPGRoleIcons),
		mainContext: reset("main_context_menu", patch.MainContextMenu),
	}
}

// PatchUILabs checks the device's last read inside the settings transaction.
func PatchUILabs(current *assistantwire.UILabs, patch assistantwire.UILabs, expected map[string]*bool, resets LabResets) error {
	// Only an explicit null accompanied by its last observed value requests a reset.
	writeFocus := patch.FocusedDirections != assistantwire.LabUnset || resets.focus
	writeTabs := patch.TaskDetailTabs != assistantwire.LabUnset || resets.tabs
	writeIcons := patch.RPGRoleIcons != assistantwire.LabUnset || resets.icons
	writeContext := patch.MainContextMenu != assistantwire.LabUnset || resets.mainContext
	// Check all requested fields before applying any part of the patch.
	if want, ok := expected["focused_directions"]; ok && writeFocus &&
		current.FocusedDirections != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if want, ok := expected["task_detail_tabs"]; ok && writeTabs &&
		current.TaskDetailTabs != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if want, ok := expected["rpg_role_icons"]; ok && writeIcons &&
		current.RPGRoleIcons != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if want, ok := expected["main_context_menu"]; ok && writeContext &&
		current.MainContextMenu != assistantwire.LabChoiceOf(want) {
		return ErrLabsConflict
	}
	if writeContext {
		current.MainContextMenu = patch.MainContextMenu
	}
	if writeFocus {
		current.FocusedDirections = patch.FocusedDirections
	}
	if writeTabs {
		current.TaskDetailTabs = patch.TaskDetailTabs
	}
	if writeIcons {
		current.RPGRoleIcons = patch.RPGRoleIcons
	}
	return nil
}
