package assistant

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/internal/node/agentexec"
)

// StopLossGroups reads the keyed-process snapshot and groups generations by conversation. Each conversation appears
// once in active, with every provisional generation ref the sweep saw.
func StopLossGroups(identities []ProvisionalIdentity) (active [][2]string, refs map[string][]Ref) {
	seen := map[string]bool{}
	refs = map[string][]Ref{}
	for _, provisional := range identities {
		idn := provisional.Identity()
		ref := provisional.Ref()
		if idn.ID == "" || ref.Process() == nil {
			continue
		}
		id := string(idn.ID)
		if !seen[id] {
			seen[id] = true
			active = append(active, [2]string{id, idn.Launcher})
		}
		refs[id] = append(refs[id], ref)
	}
	return active, refs
}

// InternalInterruptRequest builds the default InterruptRequest for an internal node interrupt (stop-loss when refs
// are pinned, otherwise a general internal assistant stop).
func InternalInterruptRequest(refs []Ref) agentexec.InterruptRequest {
	if len(refs) > 0 {
		return agentexec.InterruptRequest{Source: "stop_loss", Reason: "stop_loss_sweep"}
	}
	return agentexec.InterruptRequest{Source: "assistant_interrupt", Reason: "internal_stop"}
}

// InterruptRefs tries every generation ref a sweep grouped for one conversation. A ref that no longer has the
// conversation is stale; the first one that still owns it is stopped.
func (t Target) InterruptRefs(ctx context.Context, b agentexec.Binding, req agentexec.InterruptRequest, refs []Ref) (agentexec.InterruptOutcome, error) {
	var stale error
	for _, ref := range refs {
		outcome, err := t.InterruptPinned(ctx, b, req, ref)
		if err == nil || !errors.Is(err, ErrStaleGeneration) {
			return outcome, err
		}
		stale = err
	}
	if stale != nil {
		return 0, stale
	}
	return t.Interrupt(ctx, b, req)
}
