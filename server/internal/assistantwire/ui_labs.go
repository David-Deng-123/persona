package assistantwire

// UILabs advertises support with null until the user chooses a value. Unset is off.
type UILabs struct {
	TaskDetailTabs *bool `json:"task_detail_tabs"`
}

// BoolLabExpectations carries the last values read by a client updating Labs switches.
// The UI Labs map distinguishes a missing expectation from an explicit null.
type BoolLabExpectations struct {
	ExpectedUILabs              map[string]*bool `json:"expected_ui_labs"`
	ExpectedWorkGuide           *bool            `json:"expected_work_guide"`
	ExpectedAgentsHighlights    *bool            `json:"expected_agents_highlights"`
	ExpectedTimelineHighlights  *bool            `json:"expected_timeline_highlights"`
	ExpectedReadableWorkRows    *bool            `json:"expected_readable_work_rows"`
	ExpectedCollaborationRoles  *bool            `json:"expected_collaboration_roles"`
	ExpectedIntelligentUIV1     *bool            `json:"expected_intelligent_ui_v1"`
	ExpectedVisualAnswersLane2B *bool            `json:"expected_visual_answers_lane2b"`
	ExpectedWorktreeBuildCache  *bool            `json:"expected_worktree_build_cache"`
	ExpectedHealthStrengthAtlas *bool            `json:"expected_health_strength_atlas"`
	ExpectedSidebarDerivedNav   *bool            `json:"expected_sidebar_derived_nav"`
}
