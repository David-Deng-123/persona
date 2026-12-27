package codexstart_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/node/agentexec/codex/codexstart"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	codexHooksReviewFrame = "  Hooks need review\n  8 hooks are new or changed.\n  Hooks can run outside the sandbox after you trust them.\n\n" +
		"› 1. Review hooks\n  2. Trust all and continue\n  3. Continue without trusting (hooks won't run)\n\n" +
		"  enter confirm · esc skip\n"
	codexHooksFooterOnly = "  enter confirm · esc skip\n"
	codexComposerReady   = "│ model:     gpt-6 xhigh   /model to change │\n│ directory: /tmp/proj                     │\n" +
		"╰──────────────────────────────────────────╯\n\n› Ask Codex to do anything\n\n  gpt-6 xhigh · /tmp/proj\n"
)

func TestWaitBoxHooksReviewAndFooterNegativeControl(t *testing.T) {
	lateErr := errors.New("codex box late")
	signInErr := &rpc.Error{Code: proto.CodeCodexNotLoggedIn, Message: "sign in"}

	t.Run("full hooks review frame fails promptly without answering", func(t *testing.T) {
		now := time.Now()
		cur := now
		answered := 0
		ctx := i18n.With(context.Background(), i18n.En)
		err := codexstart.WaitBox(ctx, "w1:p2", time.Minute, codexstart.BoxWaitPorts{
			Poll:  10 * time.Millisecond,
			Now:   func() time.Time { return cur },
			Sleep: func(_ context.Context, d time.Duration) bool { cur = cur.Add(d); return true },
			ReadPane: func(context.Context, string) (string, error) {
				return codexHooksReviewFrame, nil
			},
			StartupFailure:   func(context.Context, string, string) error { return nil },
			AnswerDialog:     func(context.Context, string, string) bool { answered++; return true },
			PaneIsCodex:      func(context.Context, string) bool { return true },
			LateError:        lateErr,
			SignInError:      signInErr,
			HooksReviewError: codexstart.HooksReviewRefusal(ctx),
			NoBoxError:       func(code, msg string, _ map[string]any) error { return &rpc.Error{Code: code, Message: msg} },
		})
		if !codexstart.IsHooksReviewRefusal(err) || answered != 0 || cur.Sub(now) >= time.Second {
			t.Fatalf("WaitBox(hooks review) = (%v, answered=%d, elapsed=%s), want immediate HooksReviewRefusal", err, answered, cur.Sub(now))
		}
		if errors.Is(err, lateErr) || !strings.Contains(err.Error(), "Hooks need review") {
			t.Fatalf("unexpected error text: %v", err)
		}
	})

	t.Run("footer-only control recovers when composer arrives", func(t *testing.T) {
		now := time.Now()
		cur := now
		reads, answered := 0, 0
		err := codexstart.WaitBox(context.Background(), "w1:p2", time.Minute, codexstart.BoxWaitPorts{
			Poll:  10 * time.Millisecond,
			Now:   func() time.Time { return cur },
			Sleep: func(_ context.Context, d time.Duration) bool { cur = cur.Add(d); return true },
			ReadPane: func(context.Context, string) (string, error) {
				reads++
				if reads < 3 {
					return codexHooksFooterOnly, nil
				}
				return codexComposerReady, nil
			},
			StartupFailure:   func(context.Context, string, string) error { return nil },
			AnswerDialog:     func(context.Context, string, string) bool { answered++; return false },
			PaneIsCodex:      func(context.Context, string) bool { return true },
			LateError:        lateErr,
			SignInError:      signInErr,
			HooksReviewError: codexstart.HooksReviewRefusal(context.Background()),
			NoBoxError:       func(code, msg string, _ map[string]any) error { return &rpc.Error{Code: code, Message: msg} },
		})
		if err != nil || reads < 3 || answered != 3 {
			t.Fatalf("WaitBox(footer->composer) = (%v, reads=%d, answered=%d), want nil after polling footer", err, reads, answered)
		}
	})

	t.Run("persistent footer-only times out as late box, not hooks review", func(t *testing.T) {
		now := time.Now()
		cur := now
		err := codexstart.WaitBox(context.Background(), "w1:p2", 50*time.Millisecond, codexstart.BoxWaitPorts{
			Poll:             10 * time.Millisecond,
			Now:              func() time.Time { return cur },
			Sleep:            func(_ context.Context, d time.Duration) bool { cur = cur.Add(d); return true },
			ReadPane:         func(context.Context, string) (string, error) { return codexHooksFooterOnly, nil },
			StartupFailure:   func(context.Context, string, string) error { return nil },
			PaneIsCodex:      func(context.Context, string) bool { return true },
			LateError:        lateErr,
			SignInError:      signInErr,
			HooksReviewError: codexstart.HooksReviewRefusal(context.Background()),
			NoBoxError:       func(code, msg string, _ map[string]any) error { return &rpc.Error{Code: code, Message: msg} },
		})
		if !errors.Is(err, lateErr) || codexstart.IsHooksReviewRefusal(err) {
			t.Fatalf("WaitBox(footer-only timeout) = %v, want lateErr without hooks-review match", err)
		}
	})
}

func TestFailureScreenRecoversVisibleHooksReview(t *testing.T) {
	hooksErr := codexstart.HooksReviewRefusal(i18n.With(context.Background(), i18n.En))
	otherErr := errors.New("other failure")

	t.Run("footer-only recent-unwrapped falls back to visible for hooks review", func(t *testing.T) {
		var sources []string
		got := codexstart.FailureScreen(context.Background(), "w1:p2", hooksErr, func(_ context.Context, _, source string, _ int) (string, error) {
			sources = append(sources, source)
			if source == "recent-unwrapped" {
				return codexHooksFooterOnly, nil
			}
			return codexHooksReviewFrame, nil
		})
		if !strings.Contains(got, "Hooks need review") || !strings.Contains(got, "Review hooks") || len(sources) != 2 {
			t.Fatalf("FailureScreen = (%q, sources=%v), want visible hooks review fallback", got, sources)
		}
	})

	t.Run("non-hooks error keeps non-empty recent-unwrapped without extra read", func(t *testing.T) {
		var sources []string
		got := codexstart.FailureScreen(context.Background(), "w1:p2", otherErr, func(_ context.Context, _, source string, _ int) (string, error) {
			sources = append(sources, source)
			return codexHooksFooterOnly, nil
		})
		if got != codexHooksFooterOnly || len(sources) != 1 {
			t.Fatalf("FailureScreen = (%q, sources=%v), want single recent-unwrapped read", got, sources)
		}
	})
}

func TestHooksReviewLocalization(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		err := codexstart.HooksReviewRefusal(i18n.With(context.Background(), lang))
		if !codexstart.IsHooksReviewRefusal(err) || !strings.Contains(err.Error(), "Hooks need review") {
			t.Errorf("locale %s HooksReviewRefusal = %v, want hooks review refusal mentioning heading", lang, err)
		}
	}
}
