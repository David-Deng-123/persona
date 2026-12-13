package assistantwire

import (
	"bytes"
	"errors"
)

// LabChoice keeps an unset preference distinct from a saved opt-out.
// Existing clients read and write null, false and true.
type LabChoice uint8

const (
	LabUnset LabChoice = iota
	LabOff
	LabOn
)

func (c LabChoice) MarshalJSON() ([]byte, error) {
	switch c {
	case LabUnset:
		return []byte("null"), nil
	case LabOff:
		return []byte("false"), nil
	case LabOn:
		return []byte("true"), nil
	default:
		return nil, errors.New("invalid Lab choice")
	}
}

func (c *LabChoice) UnmarshalJSON(data []byte) error {
	switch string(bytes.TrimSpace(data)) {
	case "null":
		*c = LabUnset
	case "false":
		*c = LabOff
	case "true":
		*c = LabOn
	default:
		return errors.New("Lab choice must be a boolean or null")
	}
	return nil
}

// UILabs advertises support with null until the user chooses a value. Unset is off.
type UILabs struct {
	TaskDetailTabs LabChoice `json:"task_detail_tabs"`
}

// BoolLabExpectations carries the last values read by a client updating Labs switches.
// The UI Labs map distinguishes a missing expectation from an explicit null.
type BoolLabExpectations struct {
	ExpectedUILabs              map[string]LabChoice `json:"expected_ui_labs"`
	ExpectedWorkGuide           LabChoice            `json:"expected_work_guide"`
	ExpectedAgentsHighlights    LabChoice            `json:"expected_agents_highlights"`
	ExpectedTimelineHighlights  LabChoice            `json:"expected_timeline_highlights"`
	ExpectedReadableWorkRows    LabChoice            `json:"expected_readable_work_rows"`
	ExpectedCollaborationRoles  LabChoice            `json:"expected_collaboration_roles"`
	ExpectedIntelligentUIV1     LabChoice            `json:"expected_intelligent_ui_v1"`
	ExpectedVisualAnswersLane2B LabChoice            `json:"expected_visual_answers_lane2b"`
	ExpectedWorktreeBuildCache  LabChoice            `json:"expected_worktree_build_cache"`
	ExpectedHealthStrengthAtlas LabChoice            `json:"expected_health_strength_atlas"`
	ExpectedSidebarDerivedNav   LabChoice            `json:"expected_sidebar_derived_nav"`
}
