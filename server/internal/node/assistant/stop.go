package assistant

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec"
	"github.com/nwverse/persona/server/internal/node/nodekit"
)

// StopEffects is what stopping a conversation changes outside its process: its record, its input journal, its starts
// and recoveries, and who keeps it. Each method is one step and holds the locks it needs only while it runs.
type StopEffects interface {
	// StopAsked records the user stop clock, closes the input journal at the hub's input time, then cancels the
	// external starts and the recovery. A failure closing the journal returns before the last two steps.
	// The returned rollback function restores the replaced stop cause only if no newer stop superseded it.
	StopAsked(id string, hubAt time.Time) (func(), error)
	// RecoveryCancelled cancels the recovery after the operation took the write lock, so a continuation waiting for the
	// lock cannot send once it gets in.
	RecoveryCancelled(id string)
	// InputsClosed stops interactive input, forgets the cache warm and cancels the recovery for a close. The first
	// failure returns before the other two steps.
	InputsClosed(id string) error
	// Stopping returns the conversation's current process under the Node's mutex and marks a Codex turn stopping; nil
	// when there is none.
	Stopping(id string) *Process
	// LetGo retires the current process under its owner's lock. The caller
	// clears that process's task inventory exactly once.
	LetGo(id string) *Process
	// TurnStopped commits how a Codex interrupt ended; failed additionally retires the keeper's authority for p.
	TurnStopped(p *Process, failed bool)
	// TasksForgotten clears the conversation's remembered task list.
	TasksForgotten(id string)
	// Logf records structured, sanitized interrupt diagnostics.
	Logf(format string, args ...any)
}

// ErrStaleGeneration is returned to an internal sweep whose selected process was replaced by the time it acts. It
// never crosses the manager protocol: the sweep only uses a nil error to report an interrupted session.
var ErrStaleGeneration = errors.New("assistant process generation changed since the sweep selected it")

var (
	_ agentexec.Interrupter = Target{}
	_ agentexec.Closer      = Target{}
)

func resolveAssistantInterruptRequest(req agentexec.InterruptRequest) agentexec.InterruptRequest {
	defaultSource, defaultReason := "assistant_interrupt", "assistant_stop"
	if req.Interactive {
		defaultSource, defaultReason = "user_interrupt", "assistant_stop"
	}
	req.Source, req.Reason = nodekit.ResolveCancelMeta(defaultSource, defaultReason, req.Source, req.Reason)
	return req
}

func (t Target) logInterrupt(action, id string, req agentexec.InterruptRequest, hubAt, acceptedAt time.Time) {
	if t.in.effects == nil {
		return
	}
	resolved := resolveAssistantInterruptRequest(req)
	hubStr := ""
	if !hubAt.IsZero() {
		hubStr = hubAt.UTC().Format(time.RFC3339Nano)
	}
	if !acceptedAt.IsZero() {
		t.in.effects.Logf("assistant session.interrupt %s (session=%s, source=%s, reason=%s, interactive=%v, hub_input_at=%s, accepted_hub_at=%s)",
			action, id, resolved.Source, resolved.Reason, resolved.Interactive, hubStr, acceptedAt.UTC().Format(time.RFC3339Nano))
		return
	}
	t.in.effects.Logf("assistant session.interrupt %s (session=%s, source=%s, reason=%s, interactive=%v, hub_input_at=%s)",
		action, id, resolved.Source, resolved.Reason, resolved.Interactive, hubStr)
}

// Interrupt stops the current turn of the conversation this request names, in the order the node has always run it.
// It reads the process that has the conversation once it reaches the lock, not the one bound at request time.
// When both this stop and an accepted turn carry hub_input_at and T_stop < T_turn, the stale stop is skipped
// without cancelling the newer turn or clobbering its stop cause with StopUser.
func (t Target) Interrupt(ctx context.Context, b agentexec.Binding, req agentexec.InterruptRequest) (agentexec.InterruptOutcome, error) {
	id := string(b.SessionID)
	hubAt := t.in.hubInputAt
	if acceptedAt, stale := t.in.execution.Input().StopSuperseded(id, hubAt); stale {
		t.logInterrupt("skipped_stale", id, req, hubAt, acceptedAt)
		return agentexec.InterruptNotRunning, nil
	}
	var (
		undoStop    func()
		askedBefore bool
	)
	if !hubAt.IsZero() && t.in.execution.Input().HasNewerInFlightHubInput(id, hubAt) {
		// A strictly newer hub-timed input holds the write lock: record our stop cutoff for any older inputs,
		// and defer StopAsked until we hold the write lock so we neither clobber StopUser nor cancel the newer turn.
		t.in.execution.Input().RecordHubStop(id, hubAt)
	} else {
		var err error
		undoStop, err = t.in.effects.StopAsked(id, hubAt)
		if err != nil {
			return 0, err
		}
		askedBefore = true
		t.in.execution.Input().RecordHubStop(id, hubAt)
		// A message waiting for the round holds the write lock: let it in now, before taking that lock.
		if p := t.owner.Session(id); p != nil && p.StopForAwaiter() {
			t.in.effects.TasksForgotten(id)
			t.logInterrupt("applied_awaiter", id, req, hubAt, time.Time{})
			return agentexec.InterruptRequested, nil
		}
	}
	release := t.in.execution.Writes().Take(id)
	defer release()
	if acceptedAt, stale := t.in.execution.Input().StopSuperseded(id, hubAt); stale {
		if undoStop != nil {
			undoStop()
		}
		t.logInterrupt("skipped_stale", id, req, hubAt, acceptedAt)
		return agentexec.InterruptNotRunning, nil
	}
	if !askedBefore {
		if _, err := t.in.effects.StopAsked(id, hubAt); err != nil {
			return 0, err
		}
		t.in.execution.Input().RecordHubStop(id, hubAt)
	}
	outcome, err := t.interruptAfterWrites(ctx, b, req)
	if err == nil {
		t.logInterrupt("applied", id, req, hubAt, time.Time{})
	}
	return outcome, err
}

// InterruptPinned acts on the generation a stop-loss sweep selected. The write lock is taken before any side effect: a
// sweep sees a keyed process before it is published, and taking the lock waits for that publication to finish. If the
// conversation then has another generation, nothing is stopped and ErrStaleGeneration is returned.
func (t Target) InterruptPinned(ctx context.Context, b agentexec.Binding, req agentexec.InterruptRequest, pinned Ref) (agentexec.InterruptOutcome, error) {
	id := string(b.SessionID)
	release := t.in.execution.Writes().Take(id)
	defer release()
	// The keyed table holds Codex processes only (Claude registers with an empty key). A message waiting for a round
	// belongs to a Claude Code supervision round (assistant_round.go's tool-set rule), so no keyed process has an
	// awaiter and there is no StopForAwaiter step on this sweep path.
	current := t.owner.Session(id)
	if current == nil || current != pinned.p {
		return 0, ErrStaleGeneration
	}
	if _, err := t.in.effects.StopAsked(id, t.in.hubInputAt); err != nil {
		return 0, err
	}
	t.in.execution.Input().RecordHubStop(id, t.in.hubInputAt)
	outcome, err := t.interruptAfterWrites(ctx, b, req)
	if err == nil {
		t.logInterrupt("applied_pinned", id, req, t.in.hubInputAt, time.Time{})
	}
	return outcome, err
}

// interruptAfterWrites runs the steps that need the write lock held. Both interrupt paths call it once the lock is
// theirs, so the continuation cannot slip in between the second recovery cancel and the process lookup.
func (t Target) interruptAfterWrites(ctx context.Context, b agentexec.Binding, req agentexec.InterruptRequest) (agentexec.InterruptOutcome, error) {
	id := string(b.SessionID)
	t.in.effects.RecoveryCancelled(id)
	if t.in.driver.Carries(id) {
		callCtx := context.Background()
		if ctx != nil {
			callCtx = context.WithoutCancel(ctx)
		}
		outcome, err := t.in.driver.Interrupt(callCtx, t.Binding(), resolveAssistantInterruptRequest(req))
		if err != nil {
			return 0, err
		}
		if outcome == 0 {
			return agentexec.InterruptRequested, nil
		}
		return outcome, nil
	}
	if p := t.in.effects.Stopping(id); p != nil && p.Codex() != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := p.Codex().Interrupt(ctx)
		cancel()
		t.in.effects.TurnStopped(p, err != nil)
		if err != nil {
			p.Stop()
		}
		return agentexec.InterruptRequested, nil
	}
	if p := t.in.effects.LetGo(id); p != nil {
		p.ForgetTaskInventory()
		p.Stop()
	}
	t.in.effects.TasksForgotten(id)
	return agentexec.InterruptRequested, nil
}

// Close ends the conversation's process or stops its runtime turn, keeping the conversation's record. The runtime is
// asked before the write lock because that branch never took it; the local branch takes it and then lets the process go.
func (t Target) Close(ctx context.Context, b agentexec.Binding, _ agentexec.CloseRequest) (agentexec.CloseAnswer, error) {
	id := string(b.SessionID)
	if t.in.driver.Carries(id) {
		return t.in.driver.Close(ctx, t.Binding(), agentexec.CloseRequest{})
	}
	release := t.in.execution.Writes().Take(id)
	defer release()
	if err := t.in.effects.InputsClosed(id); err != nil {
		return agentexec.CloseAnswer{}, err
	}
	if p := t.in.effects.LetGo(id); p != nil {
		p.ForgetTaskInventory()
		p.Stop()
	}
	t.in.effects.TasksForgotten(id)
	return agentexec.CloseAnswer{}, nil
}
