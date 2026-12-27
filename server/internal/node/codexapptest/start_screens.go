package codexapptest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/node/agentexec/codex/codexstart"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	CodexSignInScreen = "  Welcome to Codex, OpenAI's command-line coding agent\n\n" +
		"  Sign in with ChatGPT to use Codex as part of your paid plan\n  or connect an API key for usage-based billing\n\n" +
		"› 1. Sign in with ChatGPT\n     Usage included with paid plans\n" +
		"  2. Sign in with Device Code\n     Sign in from another device with a one-time code\n" +
		"  3. Sign in another way\n\n  Press enter to continue\n"
	CodexSignInOlderScreen = "  Sign in with ChatGPT to use Codex as part of your paid plan\n\n" +
		"> 1. Sign in with ChatGPT\n     Usage included with paid plans\n" +
		"  2. Provide your own API key\n     Pay for what you use\n\n  Press Enter to continue\n"
	CodexHooksReviewScreen = "  Hooks need review\n  8 hooks are new or changed.\n  Hooks can run outside the sandbox after you trust them.\n\n" +
		"› 1. Review hooks\n  2. Trust all and continue\n  3. Continue without trusting (hooks won't run)\n\n" +
		"  enter confirm · esc skip\n"
	CodexHooksFooterOnly = "  enter confirm · esc skip\n"
)

// FooterOnlyUnwrapRead builds a pane.read reply whose recent-unwrapped source
// returns only the generic footer while visible returns the real pane text.
func FooterOnlyUnwrapRead(pane, source string, visible func() string) map[string]any {
	text := visible()
	if pane == "w1:p2" && source == "recent-unwrapped" {
		text = CodexHooksFooterOnly
	}
	return map[string]any{"read": map[string]any{"text": text}}
}

// NewPreparedScreenDriver returns a concurrency-safe hook that yields the screen
// to install for a fake-herdr call, or "" for no change.
func NewPreparedScreenDriver(screen, ready string, recoverToComposer bool) func(method, pane, source, text string) string {
	var mu sync.Mutex
	var reads int
	return func(method, pane, source, text string) string {
		mu.Lock()
		defer mu.Unlock()
		if method == "pane.send_input" && strings.Contains(text, "codex-start") {
			return screen
		}
		if recoverToComposer && method == "pane.read" && pane == "w1:p2" && source == "visible" {
			reads++
			if reads >= 3 {
				return ready
			}
		}
		return ""
	}
}

// StartRun captures one Codex startup attempt against a real Node and fake terminal/daemon.
type StartRun struct {
	Session      any
	Err          error
	Took         time.Duration
	Keys         []string
	Closed       []string
	Turns        int
	Unsubscribed int
	Pending      int
}

// StartScreenHarness supplies the real node startup entrypoints for screen-blocking tests.
type StartScreenHarness struct {
	Unprepared func(t *testing.T, wait, delay time.Duration, screen, prompt string, tall, closeFail bool) StartRun
	Prepared   func(t *testing.T, wait time.Duration, screen string, footerOnlyUnwrap, closeFail, recoverToComposer bool) StartRun
}

func startRefusalOf(t *testing.T, err error) (string, map[string]any) {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("not a refusal: %v", err)
	}
	data := map[string]any{}
	_ = json.Unmarshal(re.Data, &data)
	return re.Code, data
}

func CheckCodexSignInStartup(t *testing.T, h StartScreenHarness) {
	for name, tc := range map[string]struct{ screen, prompt string }{
		"with a message":           {CodexSignInScreen, "do the task"},
		"older layout":             {CodexSignInOlderScreen, "do the task"},
		"without a message":        {CodexSignInScreen, ""},
		"older layout, no message": {CodexSignInOlderScreen, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := h.Unprepared(t, time.Minute, 0, tc.screen, tc.prompt, true, false)
			if r.Took > 15*time.Second {
				t.Errorf("took %s: waited on a screen no wait outlasts", r.Took)
			}
			if code, _ := startRefusalOf(t, r.Err); code != proto.CodeCodexNotLoggedIn ||
				!strings.Contains(r.Err.Error(), "codex login") ||
				!strings.Contains(r.Err.Error(), "Sign in with ChatGPT") {
				t.Fatalf("refusal %q: %v", code, r.Err)
			}
			if len(r.Keys) != 0 {
				t.Errorf("answered the sign-in screen: %v", r.Keys)
			}
			if len(r.Closed) == 0 {
				t.Error("left the failed start's tab open")
			}
			if r.Pending != 0 {
				t.Error("a closed tab remains pending")
			}
		})
	}
}

func CheckCodexSignInCleanupFailure(t *testing.T, h StartScreenHarness) {
	r := h.Unprepared(t, time.Minute, 0, CodexSignInScreen, "do the task", false, true)
	if code, _ := startRefusalOf(t, r.Err); code != proto.CodeCodexNotLoggedIn || !strings.Contains(r.Err.Error(), "terminal unavailable") {
		t.Fatalf("refusal %q: %v", code, r.Err)
	}
	if r.Pending != 1 {
		t.Fatalf("pending cleanups %d, want 1", r.Pending)
	}
}

func CheckCodexHooksReviewStartup(t *testing.T, h StartScreenHarness) {
	t.Run("prepared", func(t *testing.T) {
		for _, tc := range []struct {
			name               string
			footerOnlyUnwrap   bool
			cleanupUnavailable bool
		}{
			{name: "full hooks review frame"},
			{name: "tall pane with footer-only recent-unwrapped", footerOnlyUnwrap: true},
			{name: "cleanup failure keeps actionable reason", cleanupUnavailable: true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				r := h.Prepared(t, time.Minute, CodexHooksReviewScreen, tc.footerOnlyUnwrap, tc.cleanupUnavailable, false)
				if r.Took > 15*time.Second {
					t.Fatalf("took %s: waited out composer timeout on Hooks need review", r.Took)
				}
				code, data := startRefusalOf(t, r.Err)
				if code != proto.CodeAgentStartStalled {
					t.Fatalf("code = %q, want %q: %v", code, proto.CodeAgentStartStalled, r.Err)
				}
				if strings.Contains(r.Err.Error(), "codex box late") {
					t.Fatalf("reported raw codex box late instead of actionable hooks review reason: %v", r.Err)
				}
				if !strings.Contains(r.Err.Error(), "Hooks need review") || !strings.Contains(r.Err.Error(), "Review hooks") {
					t.Fatalf("missing hooks review reason or screen details: %v", r.Err)
				}
				if len(r.Keys) != 0 {
					t.Fatalf("sent keys to hooks review dialog: %v", r.Keys)
				}
				if r.Turns != 0 {
					t.Fatalf("sent queued first message while blocked on hooks review: %d", r.Turns)
				}
				if tc.cleanupUnavailable {
					if !strings.Contains(r.Err.Error(), "terminal unavailable") || r.Pending != 1 {
						t.Fatalf("cleanup failure detail or pending count lost: err=%v pending=%d", r.Err, r.Pending)
					}
					return
				}
				if data["delivered"] != "none" || !codexstart.IsHooksReviewRefusal(r.Err) {
					t.Fatalf("refusal data = %v, err = %v", data, r.Err)
				}
				if len(r.Closed) == 0 || r.Pending != 0 || r.Unsubscribed == 0 {
					t.Fatalf("cleanup incomplete: closed=%v pending=%d unsubscribed=%d", r.Closed, r.Pending, r.Unsubscribed)
				}
			})
		}
	})

	t.Run("prepared footer-only negative control", func(t *testing.T) {
		r := h.Prepared(t, 5*time.Second, CodexHooksFooterOnly, false, false, true)
		if sess, _ := r.Session.(*proto.Session); r.Err != nil || sess == nil || sess.SessionID == "" || len(r.Keys) != 0 || r.Turns != 1 {
			t.Fatalf("ordinary prepared start after footer-only frame failed: %+v", r)
		}
		timedOut := h.Prepared(t, 120*time.Millisecond, CodexHooksFooterOnly, false, false, false)
		if timedOut.Err == nil || codexstart.IsHooksReviewRefusal(timedOut.Err) || strings.Contains(timedOut.Err.Error(), "Hooks need review") {
			t.Fatalf("footer-only timeout misclassified as hooks review: %+v", timedOut)
		}
		if len(timedOut.Keys) != 0 || timedOut.Turns != 0 || len(timedOut.Closed) == 0 {
			t.Fatalf("footer-only timeout side effects: %+v", timedOut)
		}
	})

	t.Run("unprepared", func(t *testing.T) {
		for name, prompt := range map[string]string{"with a message": "do the task", "without a message": ""} {
			t.Run(name, func(t *testing.T) {
				r := h.Unprepared(t, time.Minute, 0, CodexHooksReviewScreen, prompt, true, false)
				if r.Took > 15*time.Second {
					t.Fatalf("took %s: waited out startup timeout on Hooks need review", r.Took)
				}
				code, data := startRefusalOf(t, r.Err)
				if code != proto.CodeAgentStartStalled || data["delivered"] != "none" || !codexstart.IsHooksReviewRefusal(r.Err) {
					t.Fatalf("refusal = (%q, %v): %v", code, data, r.Err)
				}
				if !strings.Contains(r.Err.Error(), "Hooks need review") || !strings.Contains(r.Err.Error(), "Review hooks") {
					t.Fatalf("missing hooks review explanation or screen: %v", r.Err)
				}
				if len(r.Keys) != 0 || len(r.Closed) == 0 || r.Pending != 0 {
					t.Fatalf("unexpected keys/cleanup: %+v", r)
				}
			})
		}
		t.Run("cleanup failure", func(t *testing.T) {
			r := h.Unprepared(t, time.Minute, 0, CodexHooksReviewScreen, "do the task", false, true)
			if code, _ := startRefusalOf(t, r.Err); code != proto.CodeAgentStartStalled ||
				!strings.Contains(r.Err.Error(), "Hooks need review") ||
				!strings.Contains(r.Err.Error(), "terminal unavailable") ||
				len(r.Keys) != 0 || r.Pending != 1 {
				t.Fatalf("cleanup failure: %+v", r)
			}
		})
	})

	t.Run("unprepared footer-only negative control", func(t *testing.T) {
		ok := h.Unprepared(t, 5*time.Second, 120*time.Millisecond, CodexHooksFooterOnly, "hello", false, false)
		if sess, _ := ok.Session.(map[string]any); ok.Err != nil || sess["session_id"] == "" || len(ok.Keys) != 0 {
			t.Fatalf("ordinary unprepared start failed on footer-only control: %+v", ok)
		}
		timedOut := h.Unprepared(t, 120*time.Millisecond, 0, CodexHooksFooterOnly, "do the task", false, false)
		if code, _ := startRefusalOf(t, timedOut.Err); code != proto.CodeAgentStartStalled ||
			codexstart.IsHooksReviewRefusal(timedOut.Err) ||
			strings.Contains(timedOut.Err.Error(), "Hooks need review") ||
			len(timedOut.Keys) != 0 || len(timedOut.Closed) == 0 {
			t.Fatalf("footer-only timeout misclassified: %+v", timedOut)
		}
	})

	t.Run("localization", func(t *testing.T) {
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			got := codexstart.HooksReviewRefusal(i18n.With(context.Background(), lang)).Error()
			if !strings.Contains(got, "Hooks need review") {
				t.Errorf("locale %s hooks_review = %q", lang, got)
			}
		}
	})
}
