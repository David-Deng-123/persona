package codexstart

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/screen"
)

const hooksReviewReason = "hooks_review"

// HooksReviewRefusal returns the coded refusal for a fresh Codex start paused
// on Codex's native "Hooks need review" prompt before the composer. Persona
// never trusts or skips hooks on the user's behalf.
func HooksReviewRefusal(ctx context.Context) error {
	data, _ := json.Marshal(map[string]any{
		"delivered": "none",
		"reason":    hooksReviewReason,
	})
	return &rpc.Error{
		Code:    proto.CodeAgentStartStalled,
		Message: i18n.T(i18n.From(ctx), "node-codex-start.hooks_review"),
		Data:    data,
	}
}

// IsHooksReviewRefusal reports whether err is a startup refusal caused by
// Codex's "Hooks need review" prompt.
func IsHooksReviewRefusal(err error) bool {
	var coded *rpc.Error
	if !errors.As(err, &coded) || coded.Code != proto.CodeAgentStartStalled {
		return false
	}
	var data map[string]any
	if err := json.Unmarshal(coded.Data, &data); err != nil {
		return false
	}
	return data["reason"] == hooksReviewReason
}

// FailureScreen reads the terminal lines preserved for a failed Codex start.
// On a tall pane whose bottom rows are blank, or where recent-unwrapped only
// captured the footer of a hooks review prompt, it falls back to visible rows.
func FailureScreen(ctx context.Context, pane string, err error, readPane func(context.Context, string, string, int) (string, error)) string {
	shown, _ := readPane(ctx, pane, "recent-unwrapped", 30)
	if strings.TrimSpace(shown) == "" {
		shown, _ = readPane(ctx, pane, "visible", screen.DialogLines)
		return shown
	}
	if IsHooksReviewRefusal(err) && !screen.CodexHooksReview(shown) {
		if vis, visErr := readPane(ctx, pane, "visible", screen.DialogLines); visErr == nil && strings.TrimSpace(vis) != "" {
			return vis
		}
	}
	return shown
}

// BoxWaitPorts are the node boundaries WaitBox needs. It is an alias over an
// unexported struct so the library stays free of exported-field records.
type BoxWaitPorts = boxWaitPorts

type boxWaitPorts struct {
	Poll             time.Duration
	Now              func() time.Time
	Sleep            func(ctx context.Context, d time.Duration) bool
	ReadPane         func(ctx context.Context, pane string) (string, error)
	StartupFailure   func(ctx context.Context, pane, text string) error
	AnswerDialog     func(ctx context.Context, pane, text string) bool
	Loading          func(text string) bool
	PaneIsCodex      func(ctx context.Context, pane string) bool
	Adopted          bool
	LateError        error
	SignInError      error
	HooksReviewError error
	NoBoxError       func(code, message string, data map[string]any) error
}

// WaitBox waits for Codex's input box for at most maxWait. It checks startup
// failures, sign-in, and Codex's "Hooks need review" prompt before answering
// any automatic startup dialog.
func WaitBox(ctx context.Context, pane string, maxWait time.Duration, p BoxWaitPorts) error {
	now := p.Now
	if now == nil {
		now = time.Now
	}
	sleep := p.Sleep
	if sleep == nil {
		sleep = func(ctx context.Context, d time.Duration) bool {
			select {
			case <-ctx.Done():
				return false
			case <-time.After(d):
				return true
			}
		}
	}
	deadline := now().Add(maxWait)
	for now().Before(deadline) {
		if !sleep(ctx, min(deadline.Sub(now()), p.Poll)) {
			return ctx.Err()
		}
		text, err := p.ReadPane(ctx, pane)
		if err != nil {
			continue
		}
		if err := p.StartupFailure(ctx, pane, text); err != nil {
			return err
		}
		if SignInScreen(text) {
			return p.SignInError
		}
		if screen.CodexHooksReview(text) {
			if p.HooksReviewError != nil {
				return p.HooksReviewError
			}
			return HooksReviewRefusal(ctx)
		}
		if p.AnswerDialog != nil && p.AnswerDialog(ctx, pane, text) {
			continue
		}
		if screen.ReadCodex(text).View == screen.CodexComposer && (p.Loading == nil || !p.Loading(text)) {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if p.PaneIsCodex != nil && p.PaneIsCodex(ctx, pane) {
		return p.LateError
	}
	args := i18n.Args{"seconds": maxWait.Seconds()}
	code, key := "codex_no_box", "node-codex-start.no_box"
	if p.Adopted {
		code, key = "codex_no_box_here", "node-codex-start.no_box_here"
	}
	return p.NoBoxError(code, i18n.T(i18n.Default, key, args), args)
}
