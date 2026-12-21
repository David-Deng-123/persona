package supervisepure

import (
	"strings"
	"testing"
)

func TestAcceptedReviewReplyVisibility(t *testing.T) {
	for _, verified := range []bool{false, true} {
		got := AcceptedReviewReply("task", "", false, verified, false, false)
		for _, want := range []string{"If the user is waiting", `supervision_finish(visibility="user"`, "reply and files fold"} {
			if !strings.Contains(got, want) {
				t.Errorf("verified=%v: missing %q in %q", verified, want, got)
			}
		}
	}
	for _, got := range []string{
		AcceptedReviewReply("task", "", true, false, false, false),
		AcceptedReviewReply("task", "", false, false, true, false),
		AcceptedReviewReply("task", "", false, false, false, true),
	} {
		if strings.Contains(got, "supervision_finish") {
			t.Errorf("unexpected delivery hint: %s", got)
		}
	}
}
