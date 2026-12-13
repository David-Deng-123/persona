package settings

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// PatchUILabs checks the stored choice before applying a partial profile update.
func PatchUILabs(current *assistantwire.UILabs, patch assistantwire.UILabs, expected map[string]assistantwire.LabChoice) error {
	if patch.TaskDetailTabs == assistantwire.LabUnset {
		return nil
	}
	if want, ok := expected["task_detail_tabs"]; ok && current.TaskDetailTabs != want {
		return fmt.Errorf("%w: task_detail_tabs setting changed", ErrLabsConflict)
	}
	current.TaskDetailTabs = patch.TaskDetailTabs
	return nil
}
