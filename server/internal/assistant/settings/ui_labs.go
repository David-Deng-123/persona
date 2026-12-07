package settings

import "fmt"

// UILabs uses null for an unset preference. Older hubs omit the fields entirely.
type UILabs struct {
	TodoDetailLayout *bool `json:"todo_detail_layout"`
	VerifyDrawer     *bool `json:"verify_drawer"`
	ReviewReport     *bool `json:"review_report"`
	SidebarKeepPlace *bool `json:"sidebar_keep_place"`
	CodeProjects     *bool `json:"code_projects"`
	SidebarMainTasks *bool `json:"sidebar_main_tasks"`
}

var uiLabFields = []struct {
	id    string
	field func(*UILabs) **bool
}{
	{"todo_detail_layout", func(v *UILabs) **bool { return &v.TodoDetailLayout }},
	{"verify_drawer", func(v *UILabs) **bool { return &v.VerifyDrawer }},
	{"review_report", func(v *UILabs) **bool { return &v.ReviewReport }},
	{"sidebar_keep_place", func(v *UILabs) **bool { return &v.SidebarKeepPlace }},
	{"code_projects", func(v *UILabs) **bool { return &v.CodeProjects }},
	{"sidebar_main_tasks", func(v *UILabs) **bool { return &v.SidebarMainTasks }},
}

// PatchUILabs applies explicit choices whose stored values still match the patch expectations.
func PatchUILabs(current *UILabs, patch UILabs, expected map[string]*bool) error {
	for _, lab := range uiLabFields {
		next := *lab.field(&patch)
		if next == nil {
			continue
		}
		field := lab.field(current)
		if want, ok := expected[lab.id]; ok && !SameOptionalBool(*field, want) {
			return fmt.Errorf("%w: %s setting changed", ErrLabsConflict, lab.id)
		}
		*field = next
	}
	return nil
}

// SameOptionalBool distinguishes unset from explicit false.
func SameOptionalBool(a, b *bool) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

// UILabsChanged reports whether any stored preference has changed.
func UILabsChanged(before, after UILabs) bool {
	for _, lab := range uiLabFields {
		if !SameOptionalBool(*lab.field(&before), *lab.field(&after)) {
			return true
		}
	}
	return false
}
