package assistant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec"
	"github.com/nwverse/persona/server/internal/node/sessionexec"
	"pgregory.net/rapid"
)

type stopTestEffects struct {
	stopAsked    int
	stopUndone   int
	recovery     int
	inputsClosed int
	stopping     int
	letGo        int
	turnStopped  int
	forgotten    int
	lastP        *Process
	logs         []string
}

func (e *stopTestEffects) StopAsked(string, time.Time) (func(), error) {
	e.stopAsked++
	return func() { e.stopUndone++ }, nil
}
func (e *stopTestEffects) RecoveryCancelled(string) { e.recovery++ }
func (e *stopTestEffects) InputsClosed(string) error {
	e.inputsClosed++
	return nil
}
func (e *stopTestEffects) Stopping(string) *Process { e.stopping++; return nil }
func (e *stopTestEffects) LetGo(string) *Process {
	e.letGo++
	return e.lastP
}
func (e *stopTestEffects) TurnStopped(p *Process, _ bool) { e.turnStopped++; e.lastP = p }
func (e *stopTestEffects) TasksForgotten(string)          { e.forgotten++ }
func (e *stopTestEffects) Logf(format string, args ...any) {
	e.logs = append(e.logs, fmt.Sprintf(format, args...))
}

type stopTestDriver struct{}

func (stopTestDriver) Carries(string) bool { return false }
func (stopTestDriver) Interrupt(context.Context, agentexec.Binding, agentexec.InterruptRequest) (agentexec.InterruptOutcome, error) {
	return agentexec.InterruptRequested, nil
}
func (stopTestDriver) Close(context.Context, agentexec.Binding, agentexec.CloseRequest) (agentexec.CloseAnswer, error) {
	return agentexec.CloseAnswer{}, nil
}

func pinnedTarget(t *testing.T, o *Owner, id string, ef *stopTestEffects, dir *sessionexec.Directory) Target {
	t.Helper()
	target, err := o.Bind(id, NewInput(time.Time{}, stopTestDriver{}, ef, dir))
	if err != nil {
		t.Fatal(err)
	}
	return target
}

// A recovering process found under its provisional key is published while the interrupt waits for the write lock. Once
// the lock is held it is the conversation's process and the stop goes through.
func TestPinnedInterruptStopsRecoveringProcessAfterLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "11111111-2222-3333-4444-555555555555"
		var o Owner
		p := newProcess(agentexec.ProcessStart{ID: id, Agent: "codex"})
		o.Register("", "proc-1", p)
		snap := o.ProvisionalIdentities()
		if len(snap) != 1 || snap[0].Ref().Process() != p {
			t.Fatalf("snapshot did not carry the process ref: %+v", snap)
		}
		ref := snap[0].Ref()

		ef := &stopTestEffects{lastP: p}
		dir := sessionexec.NewDirectory()
		release := dir.Writes().Take(id)
		target := pinnedTarget(t, &o, id, ef, dir)
		done := make(chan error, 1)
		go func() {
			_, err := target.InterruptPinned(context.Background(), target.Binding(), agentexec.InterruptRequest{}, ref)
			done <- err
		}()
		synctest.Wait() // the interrupt is blocked taking the write lock
		// Publishing the session index is what the write-lock holder does before releasing.
		o.Register(id, "", p)
		release()
		synctest.Wait()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("pinned interrupt: %v", err)
			}
		default:
			t.Fatal("pinned interrupt did not finish after the write lock was released")
		}
		if ef.stopAsked != 1 || ef.recovery != 1 || ef.letGo != 1 || ef.forgotten != 1 {
			t.Fatalf("effects = %+v, want one each", ef)
		}
		if !p.Stopped() {
			t.Fatal("the recovering process was not stopped")
		}
	})
}

// If the generation is replaced while the interrupt waits for the lock, it refuses after taking the lock without writing
// the stop clock, closing inputs or cancelling the new generation's recovery.
func TestPinnedInterruptRejectsReplacementWithoutSideEffects(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const id = "11111111-2222-3333-4444-555555555555"
		var o Owner
		old := newProcess(agentexec.ProcessStart{ID: id, Agent: "codex"})
		// The generation is published when the sweep runs, so a check before the lock passes and the old code writes its
		// stop side effects before waiting on the lock.
		o.Register(id, "proc-1", old)
		ref := o.ProvisionalIdentities()[0].Ref()

		ef := &stopTestEffects{}
		dir := sessionexec.NewDirectory()
		release := dir.Writes().Take(id)
		target := pinnedTarget(t, &o, id, ef, dir)
		done := make(chan error, 1)
		go func() {
			_, err := target.InterruptPinned(context.Background(), target.Binding(), agentexec.InterruptRequest{}, ref)
			done <- err
		}()
		synctest.Wait() // the interrupt is blocked taking the write lock
		next := newProcess(agentexec.ProcessStart{ID: id, Agent: "codex"})
		o.Register(id, "", next)
		release()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, ErrStaleGeneration) {
				t.Fatalf("err = %v, want ErrStaleGeneration", err)
			}
		default:
			t.Fatal("pinned interrupt did not finish after the write lock was released")
		}
		if ef.stopAsked != 0 || ef.recovery != 0 || ef.inputsClosed != 0 || ef.letGo != 0 || ef.forgotten != 0 {
			t.Fatalf("a rejected generation changed state: %+v", ef)
		}
		if next.Stopped() {
			t.Fatal("the replacement process was stopped")
		}
	})
}

// The sweep's reference comes from the same-lock snapshot, never from a caller-built Ref.
func TestProvisionalIdentitiesCarrySnapshotRef(t *testing.T) {
	var o Owner
	p := newProcess(agentexec.ProcessStart{ID: "11111111-2222-3333-4444-555555555555"})
	o.Register("", "proc-1", p)
	got := o.ProvisionalIdentities()
	if len(got) != 1 || got[0].Ref().Process() != p || got[0].Identity().Key != "proc-1" {
		t.Fatalf("snapshot = %+v", got)
	}
}

type recordingRuntimeDriver struct {
	outcome agentexec.InterruptOutcome
	reqs    []agentexec.InterruptRequest
}

func (d *recordingRuntimeDriver) Carries(string) bool { return true }
func (d *recordingRuntimeDriver) Interrupt(_ context.Context, _ agentexec.Binding, req agentexec.InterruptRequest) (agentexec.InterruptOutcome, error) {
	d.reqs = append(d.reqs, req)
	return d.outcome, nil
}
func (d *recordingRuntimeDriver) Close(context.Context, agentexec.Binding, agentexec.CloseRequest) (agentexec.CloseAnswer, error) {
	return agentexec.CloseAnswer{}, nil
}

func TestTargetInterruptPreservesMetadataAndOutcome(t *testing.T) {
	const id = "agy-11111111-2222-3333-4444-555555555555"
	for _, tc := range []struct {
		name        string
		req         agentexec.InterruptRequest
		driverOut   agentexec.InterruptOutcome
		wantReq     agentexec.InterruptRequest
		wantOutcome agentexec.InterruptOutcome
	}{
		{
			name:        "interactive caller metadata and settled outcome preserved",
			req:         agentexec.InterruptRequest{Interactive: true, Source: "voice", Reason: "voice_stop"},
			driverOut:   agentexec.InterruptSettled,
			wantReq:     agentexec.InterruptRequest{Interactive: true, Source: "voice", Reason: "voice_stop"},
			wantOutcome: agentexec.InterruptSettled,
		},
		{
			name:        "non-interactive internal caller metadata and cancelling outcome preserved",
			req:         agentexec.InterruptRequest{Interactive: false, Source: "supervise_review", Reason: "review_done"},
			driverOut:   agentexec.InterruptCancelling,
			wantReq:     agentexec.InterruptRequest{Interactive: false, Source: "supervise_review", Reason: "review_done"},
			wantOutcome: agentexec.InterruptCancelling,
		},
		{
			name:        "empty fields fall back by interactive flag",
			req:         agentexec.InterruptRequest{Interactive: true},
			driverOut:   agentexec.InterruptRequested,
			wantReq:     agentexec.InterruptRequest{Interactive: true, Source: "user_interrupt", Reason: "assistant_stop"},
			wantOutcome: agentexec.InterruptRequested,
		},
		{
			name:        "non-interactive empty fields default to assistant_interrupt",
			req:         agentexec.InterruptRequest{},
			driverOut:   agentexec.InterruptRequested,
			wantReq:     agentexec.InterruptRequest{Interactive: false, Source: "assistant_interrupt", Reason: "assistant_stop"},
			wantOutcome: agentexec.InterruptRequested,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var o Owner
			ef := &stopTestEffects{}
			drv := &recordingRuntimeDriver{outcome: tc.driverOut}
			dir := sessionexec.NewDirectory()
			hubAt := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
			target, err := o.Bind(id, NewInput(hubAt, drv, ef, dir).WithLogf(ef.Logf))
			if err != nil {
				t.Fatal(err)
			}
			got, err := target.Interrupt(context.Background(), target.Binding(), tc.req)
			if err != nil {
				t.Fatalf("Interrupt: %v", err)
			}
			if got != tc.wantOutcome {
				t.Fatalf("outcome = %v, want %v", got, tc.wantOutcome)
			}
			if len(drv.reqs) != 1 || drv.reqs[0] != tc.wantReq {
				t.Fatalf("driver reqs = %+v, want [%+v]", drv.reqs, tc.wantReq)
			}
			if len(ef.logs) == 0 || !strings.Contains(ef.logs[0], "applied") || !strings.Contains(ef.logs[0], tc.wantReq.Source) {
				t.Fatalf("interrupt logs = %v, want applied log with source %q", ef.logs, tc.wantReq.Source)
			}
		})
	}
}

func TestTargetInterruptHubOrderingGuards(t *testing.T) {
	const id = "agy-22222222-3333-4444-5555-666666666666"
	t0 := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Second)
	t2 := t0.Add(2 * time.Second)

	t.Run("stale stop after accepted newer turn is skipped without side effects", func(t *testing.T) {
		var o Owner
		ef := &stopTestEffects{}
		drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}
		dir := sessionexec.NewDirectory()
		dir.Input().AcceptHubInput(id, t2)

		target, err := o.Bind(id, NewInput(t1, drv, ef, dir).WithLogf(ef.Logf))
		if err != nil {
			t.Fatal(err)
		}
		got, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{Interactive: true, Source: "user_interrupt", Reason: "app_stop"})
		if err != nil {
			t.Fatalf("Interrupt: %v", err)
		}
		if got != agentexec.InterruptNotRunning {
			t.Fatalf("outcome = %v, want InterruptNotRunning", got)
		}
		if ef.stopAsked != 0 || ef.recovery != 0 || len(drv.reqs) != 0 {
			t.Fatalf("stale stop caused side effects: effects=%+v reqs=%+v", ef, drv.reqs)
		}
		if len(ef.logs) != 1 || !strings.Contains(ef.logs[0], "skipped_stale") {
			t.Fatalf("logs = %v, want skipped_stale", ef.logs)
		}
	})

	t.Run("explicit stop with T_stop >= T_turn and zero hub_input_at still apply", func(t *testing.T) {
		for _, stopAt := range []time.Time{t2, t2.Add(time.Second), {}} {
			var o Owner
			ef := &stopTestEffects{}
			drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}
			dir := sessionexec.NewDirectory()
			dir.Input().AcceptHubInput(id, t2)

			target, err := o.Bind(id, NewInput(stopAt, drv, ef, dir))
			if err != nil {
				t.Fatal(err)
			}
			got, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{Interactive: !stopAt.IsZero()})
			if err != nil || got != agentexec.InterruptSettled {
				t.Fatalf("stopAt=%v: got (%v, %v), want InterruptSettled", stopAt, got, err)
			}
			if ef.stopAsked != 1 || len(drv.reqs) != 1 {
				t.Fatalf("stopAt=%v: stopAsked=%d reqs=%d, want 1 each", stopAt, ef.stopAsked, len(drv.reqs))
			}
		}
	})

	t.Run("concurrent late stop waiting behind newer in-flight turn never clobbers StopUser or cancels it", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var o Owner
			ef := &stopTestEffects{}
			drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}
			dir := sessionexec.NewDirectory()

			release := dir.Writes().Take(id)
			finishInFlight := dir.Input().BeginHubInput(id, t2)

			target, err := o.Bind(id, NewInput(t1, drv, ef, dir).WithLogf(ef.Logf))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan agentexec.InterruptOutcome, 1)
			go func() {
				out, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{Interactive: true, Source: "user_interrupt", Reason: "app_stop"})
				if err != nil {
					t.Errorf("Interrupt: %v", err)
				}
				done <- out
			}()
			synctest.Wait()
			if ef.stopAsked != 0 {
				t.Fatalf("late stop called StopAsked before write lock while newer turn in flight: %+v", ef)
			}
			// Newer turn finishes and records its accepted hub_input_at before releasing the write lock.
			dir.Input().AcceptHubInput(id, t2)
			finishInFlight()
			release()
			synctest.Wait()

			if out := <-done; out != agentexec.InterruptNotRunning {
				t.Fatalf("outcome = %v, want InterruptNotRunning", out)
			}
			if ef.stopAsked != 0 || ef.recovery != 0 || len(drv.reqs) != 0 {
				t.Fatalf("late stop mutated state or cancelled newer turn: effects=%+v reqs=%+v", ef, drv.reqs)
			}
			if !dir.Input().HubInputStopped(id, t1) {
				t.Fatal("hub stop cutoff was not recorded for older inputs")
			}
		})
	})

	t.Run("stop deferred behind newer in-flight turn that fails still interrupts active turn", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var o Owner
			ef := &stopTestEffects{}
			drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}
			dir := sessionexec.NewDirectory()

			release := dir.Writes().Take(id)
			finishInFlight := dir.Input().BeginHubInput(id, t2)

			target, err := o.Bind(id, NewInput(t1, drv, ef, dir).WithLogf(ef.Logf))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan agentexec.InterruptOutcome, 1)
			go func() {
				out, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{Interactive: true})
				if err != nil {
					t.Errorf("Interrupt: %v", err)
				}
				done <- out
			}()
			synctest.Wait()
			// Newer turn was refused (no AcceptHubInput) and releases the write lock.
			finishInFlight()
			release()
			synctest.Wait()

			if out := <-done; out != agentexec.InterruptSettled {
				t.Fatalf("outcome = %v, want InterruptSettled", out)
			}
			if ef.stopAsked != 1 || len(drv.reqs) != 1 {
				t.Fatalf("deferred stop did not apply after failed newer send: effects=%+v reqs=%+v", ef, drv.reqs)
			}
		})
	})

	t.Run("pre-lock StopAsked rolls back StopUser if a newer turn commits before write lock", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			var o Owner
			ef := &stopTestEffects{}
			drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}
			dir := sessionexec.NewDirectory()

			// Simulate a write-lock holder that had not yet registered BeginHubInput when StopAsked ran.
			release := dir.Writes().Take(id)
			target, err := o.Bind(id, NewInput(t1, drv, ef, dir).WithLogf(ef.Logf))
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan agentexec.InterruptOutcome, 1)
			go func() {
				out, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{Interactive: true})
				if err != nil {
					t.Errorf("Interrupt: %v", err)
				}
				done <- out
			}()
			synctest.Wait()
			if ef.stopAsked != 1 {
				t.Fatalf("expected pre-lock StopAsked, got %d", ef.stopAsked)
			}
			dir.Input().AcceptHubInput(id, t2)
			release()
			synctest.Wait()

			if out := <-done; out != agentexec.InterruptNotRunning {
				t.Fatalf("outcome = %v, want InterruptNotRunning", out)
			}
			if ef.stopUndone != 1 || len(drv.reqs) != 0 {
				t.Fatalf("expected StopUser rollback without driver cancel: effects=%+v reqs=%+v", ef, drv.reqs)
			}
		})
	})
}

// TestRapidTargetInterruptHubOrdering verifies the Target.Interrupt + hub_input_at ordering state machine across
// randomized combinations of accepted turn times, in-flight turn times, stop times, interleaving modes (settled,
// in-flight accepted, in-flight refused, pre-lock overtake), and subsequent redelivery checks.
func TestRapidTargetInterruptHubOrdering(t *testing.T) {
	base := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	const id = "agy-33333333-4444-5555-6666-777777777777"

	rapid.Check(t, func(t *rapid.T) {
		var o Owner
		dir := sessionexec.NewDirectory()
		ef := &stopTestEffects{}
		drv := &recordingRuntimeDriver{outcome: agentexec.InterruptSettled}

		drawTime := func(name string) time.Time {
			sec := rapid.IntRange(0, 15).Draw(t, name)
			if sec == 0 {
				return time.Time{}
			}
			return base.Add(time.Duration(sec) * time.Second)
		}

		priorAccepted := drawTime("prior_accepted")
		if !priorAccepted.IsZero() {
			dir.Input().AcceptHubInput(id, priorAccepted)
		}
		stopAt := drawTime("stop_at")
		inFlightAt := drawTime("in_flight_at")
		// mode 0: no concurrent holder; 1: holder registered BeginHubInput and accepts;
		// 2: holder registered BeginHubInput and fails; 3: holder commits AcceptHubInput before lock without prior BeginHubInput.
		mode := rapid.IntRange(0, 3).Draw(t, "mode")
		interactive := rapid.Bool().Draw(t, "interactive")

		var release, finishInFlight func()
		if mode != 0 {
			release = dir.Writes().Take(id)
			if (mode == 1 || mode == 2) && !inFlightAt.IsZero() {
				finishInFlight = dir.Input().BeginHubInput(id, inFlightAt)
			}
		}

		target, err := o.Bind(id, NewInput(stopAt, drv, ef, dir).WithLogf(ef.Logf))
		if err != nil {
			t.Fatal(err)
		}

		done := make(chan agentexec.InterruptOutcome, 1)
		errCh := make(chan error, 1)
		go func() {
			out, err := target.Interrupt(context.Background(), target.Binding(), agentexec.InterruptRequest{
				Interactive: interactive,
				Source:      "user_interrupt",
				Reason:      "app_stop",
			})
			done <- out
			errCh <- err
		}()

		effectiveAccepted := priorAccepted
		if mode != 0 {
			if mode == 1 || mode == 3 {
				if !inFlightAt.IsZero() {
					dir.Input().AcceptHubInput(id, inFlightAt)
					if inFlightAt.After(effectiveAccepted) {
						effectiveAccepted = inFlightAt
					}
				}
			}
			if finishInFlight != nil {
				finishInFlight()
			}
			release()
		}

		out := <-done
		if err := <-errCh; err != nil {
			t.Fatalf("Interrupt returned error: %v", err)
		}

		wantStale := !stopAt.IsZero() && !effectiveAccepted.IsZero() && stopAt.Before(effectiveAccepted)
		netStopUser := ef.stopAsked - ef.stopUndone
		if wantStale {
			if out != agentexec.InterruptNotRunning {
				t.Fatalf("stale stop (stopAt=%v < accepted=%v, mode=%d): outcome=%v, want InterruptNotRunning", stopAt, effectiveAccepted, mode, out)
			}
			if len(drv.reqs) != 0 {
				t.Fatalf("stale stop cancelled newer turn (stopAt=%v < accepted=%v, mode=%d): reqs=%+v", stopAt, effectiveAccepted, mode, drv.reqs)
			}
			if netStopUser != 0 {
				t.Fatalf("stale stop clobbered StopUser (stopAt=%v < accepted=%v, mode=%d): stopAsked=%d stopUndone=%d", stopAt, effectiveAccepted, mode, ef.stopAsked, ef.stopUndone)
			}
		} else {
			if out != agentexec.InterruptSettled {
				t.Fatalf("valid stop (stopAt=%v, accepted=%v, mode=%d): outcome=%v, want InterruptSettled", stopAt, effectiveAccepted, mode, out)
			}
			if len(drv.reqs) != 1 || drv.reqs[0].Interactive != interactive {
				t.Fatalf("valid stop driver reqs=%+v, want 1 req with interactive=%v", drv.reqs, interactive)
			}
			if netStopUser != 1 {
				t.Fatalf("valid stop did not keep StopUser: stopAsked=%d stopUndone=%d", ef.stopAsked, ef.stopUndone)
			}
			// Any redelivery carrying hub_input_at <= stopAt must be intercepted; strictly newer ones must pass.
			if !stopAt.IsZero() {
				msgAt := drawTime("redelivery_at")
				if !msgAt.IsZero() {
					wantBlocked := !msgAt.After(stopAt)
					if got := dir.Input().HubInputStopped(id, msgAt); got != wantBlocked {
						t.Fatalf("HubInputStopped(msgAt=%v, stopAt=%v) = %v, want %v", msgAt, stopAt, got, wantBlocked)
					}
				}
			}
		}
	})
}
