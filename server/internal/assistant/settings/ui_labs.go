package settings

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// PatchUILabs checks the stored choice before applying a partial profile update.
func PatchUILabs(current *assistantwire.UILabs, patch assistantwire.UILabs, expected map[string]*bool) error {
	if patch.TaskDetailTabs == nil {
		return nil
	}
	if want, ok := expected["task_detail_tabs"]; ok && !sameOptionalBool(current.TaskDetailTabs, want) {
		return fmt.Errorf("%w: task_detail_tabs setting changed", ErrLabsConflict)
	}
	current.TaskDetailTabs = patch.TaskDetailTabs
	return nil
}

// UILabsChanged distinguishes an explicit opt-out from an unset preference.
func UILabsChanged(before, after assistantwire.UILabs) bool {
	return !sameOptionalBool(before.TaskDetailTabs, after.TaskDetailTabs)
}

func sameOptionalBool(a, b *bool) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}
