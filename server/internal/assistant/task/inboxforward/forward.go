// Package inboxforward takes an open Inbox item to the task it is about: it claims the receipt, checks again after every
// read that can block that the task still owns the event, and sends to the bound Agent or falls back to the supervising
// conversation. Which task an item is about, the receipts and the item's own writes are inboxlink's.
//
//persona:layer application
package inboxforward

import (
	"cmp"
	"context"
	"github.com/nwverse/persona/server/internal/assistant/task/inboxlink"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/devicelist"
	"github.com/nwverse/persona/server/internal/assistant/inbox/record"
	"github.com/nwverse/persona/server/internal/assistant/inbox/replyflow"
	"github.com/nwverse/persona/server/internal/assistant/inbox/source"
	"github.com/nwverse/persona/server/internal/assistant/inboxcontext"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	todobook "github.com/nwverse/persona/server/internal/assistant/task/book"
	"github.com/nwverse/persona/server/internal/assistant/task/links"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Delivery statuses persisted on the item and in the receipts.
const (
	Forwarded = "forwarded"
	Queued    = "queued"
	Resumed   = "resumed"
	FellBack  = "fallback"
	Failed    = "failed"

	statusUncertain = "uncertain" // retryable: the node's answer to a send or resume was ambiguous
)

// ForwardPass runs the deterministic opt-in forwarding pass over the open items; owner scopes what mentions them.
func (d *Forwarder) ForwardPass(ctx context.Context, owner string) {
	idx := d.host.LoadIndex(ctx)
	if idx == nil {
		return
	}
	err := d.receipts.Load(ctx, d.store)
	if err != nil {
		d.host.Logf("inbox: todo forward ledger check: %v", err)
	}
	inboxlink.ForwardPerTask(d.links, owner, d.receipts, err == nil, idx.Candidates,
		func(c inboxlink.Candidate) string { return c.Todo().ID },
		func(f inboxlink.Forward, c inboxlink.Candidate) bool { return d.stillCurrent(ctx, f, c, c.Todo()) },
		func(f inboxlink.Forward, c inboxlink.Candidate) { d.ForwardOne(ctx, f, c) })
}

// stillCurrent rebuilds ownership after blocking operations. A new owner needs a new scan, never the envelope that was
// prepared for the previous one.
func (d *Forwarder) stillCurrent(ctx context.Context, f inboxlink.Forward, c inboxlink.Candidate, t todobook.Todo) bool {
	it := f.Item()
	if !d.host.ForwardEnabled(ctx) {
		return false
	}
	if allowed, err := d.host.IDAllowed(ctx, it.ID); err != nil || !allowed {
		return false
	}
	if c.MatchKind() == inboxlink.MatchJudge {
		if !taskapp.InboxLinkAllowsAutomation(ctx, d.store, t.ID, it.ID, "") {
			return false
		}
	} else if taskapp.InboxLinkBlockedByTombstone(ctx, d.store, t.ID, it.ID) {
		return false
	}
	idx := d.host.LoadIndex(ctx)
	if idx == nil {
		return false
	}
	live, ok := d.links.Current(it.ID)
	if !ok {
		return false
	}
	matches := idx.Candidates(d.links.Subject(&live))
	if !slices.ContainsFunc(matches, func(current inboxlink.Candidate) bool {
		return current.Todo().ID == t.ID && (c.Peers() == nil || d.receipts.StillAssigned(it.ID, t.ID, it.Last, current.Peers())) &&
			current.CanonicalURL() == c.CanonicalURL() && current.Wait() == c.Wait() && current.MatchKind() == c.MatchKind()
	}) {
		return false
	}
	now, ok := d.book.Now(t.ID)
	if !ok || !sameOwner(now, t) {
		return false
	}
	// Deployment skips settle their exact wait first and are filtered at delivery.
	if live.Source != source.PostSource || live.Kind != inboxcontext.DeploymentSkipKind {
		if blocked, _ := d.host.StalePR(ctx, live, now, c.CanonicalURL(), StalePRModeRead()); blocked {
			return false
		}
	}
	return d.links.Stands(f, c.Wait())
}

func taskOpen(t todobook.Todo) bool { return t.DoneAt == nil && !t.Cancelled() }

// sameOwner reports whether a task still has the same owner and result agent.
func sameOwner(now, t todobook.Todo) bool {
	if !taskOpen(now) || todobook.SupervisorOf(now) != todobook.SupervisorOf(t) || now.Origin != t.Origin ||
		(todobook.TodoParking(now) == nil) != (todobook.TodoParking(t) == nil) {
		return false
	}
	return slices.EqualFunc(now.Agents, t.Agents, func(a, x todobook.TodoAgent) bool {
		return todobook.SameOwnerResultAgent(a, x) && a.StartError == x.StartError
	})
}

// targetCurrent checks ownership on both sides of the session lookup because either read can block.
func (d *Forwarder) targetCurrent(ctx context.Context, t todobook.Todo, want proto.Session, check func() bool) bool {
	found, current, _, _, _ := d.host.BoundAgent(ctx, t, "", "")
	now, ok := d.book.Now(t.ID)
	if !ok || now.PRURL != t.PRURL || !slices.Equal(now.PRs, t.PRs) || !sameOwner(now, t) {
		return false
	}
	stopped := func(c proto.Session) bool { return c.Status == proto.StatusOffline || c.ReadOnlyReason == "stopped" }
	return found && current.MachineID == want.MachineID && current.SessionID == want.SessionID &&
		stopped(current) == stopped(want) && check()
}

// ForwardOne claims the receipt, revalidates the target and delivers one item.
func (d *Forwarder) ForwardOne(ctx context.Context, f inboxlink.Forward, m inboxlink.Candidate) {
	snap := f.Item()
	if !d.links.Stands(f, m.Wait()) {
		return
	}
	allowed, visErr := d.host.IDAllowed(ctx, snap.ID)
	if visErr != nil || !allowed {
		return
	}
	if !m.Wait() && snap.Kind == "ci_failed" && d.host.ObserveCI(ctx, snap, m) {
		return
	}
	claimed, pending, err := d.receipts.Claim(ctx, d.store, snap.ID, m.Todo().ID, snap.Last, m.Peers()...)
	if err != nil {
		d.host.Logf("inbox: todo forward ledger check for %s -> %s: %v", snap.ID, m.Todo().ID, err)
		return
	}
	if pending != nil {
		m = m.WithoutPeers() // Verification and retries cannot introduce another destination.
	}
	if !claimed {
		if pending != nil && d.stillCurrent(ctx, f, m, m.Todo()) {
			d.NoticeUnconfirmed(ctx, m.Todo(), &snap, *pending, m.CanonicalURL(), func() bool { return d.stillCurrent(ctx, f, m, m.Todo()) })
		}
		return
	}
	release := func() { d.receipts.Release(inboxlink.ForwardKey(snap.ID, m.Todo().ID)) }
	// Re-check that the to-do is still open right before delivery.
	curTodo, ok := d.book.Now(m.Todo().ID)
	if !ok || !taskOpen(curTodo) {
		release()
		return
	}
	check := func() bool { return d.stillCurrent(ctx, f, m, curTodo) }
	if !check() {
		release()
		return
	}
	undo, won, err := d.receipts.Reserve(snap.ID, curTodo.ID, snap.Last, func(owner string) (func(context.Context) error, bool, error) {
		return d.sources.ReserveLegacyExternalInbox(ctx, snap, owner)
	})
	if !won || err != nil {
		if err != nil {
			d.host.Logf("inbox: check external receipt before legacy forwarding: %v", err)
		}
		release()
		return
	}
	d.host.Logf("inbox: legacy external receipt claimed todo=%s item=%s cursor=%s", curTodo.ID, snap.ID, snap.Last)

	envelope := FormatEnvelope(&snap, curTodo, m.CanonicalURL(), m.MatchKind())
	prs, _ := inboxlink.PRs(&snap)
	res := d.Deliver(ctx, &snap, curTodo, m.CanonicalURL(), envelope, pending, m.Wait(), check)
	withdraw := func() {
		if pending == nil && undo != nil && !res.uncertain {
			if err := undo(ctx); err != nil {
				d.host.Logf("inbox: release unused external claim: %v", err)
			}
		}
	}
	if res.status == "" { // Stale, or abandoned before sending. Keep the item eligible.
		withdraw()
		release()
		return
	}
	if res.status == Failed && curTodo.Supervision != nil {
		machine, supervisor, reporterStopped := d.host.Supervisor(ctx, curTodo)
		g := supervisequeue.Signal{Todo: curTodo.ID, Kind: supervisequeue.SigInbox, Report: supervisequeue.InboxForwardFailure, Key: snap.ID + "@" + snap.Last,
			Detail: "The Inbox event could not reach the task's Agent. Review the linked event and decide the next step.",
			Inbox: &prompts.SuperviseInbox{Item: snap.ID, URL: m.CanonicalURL(), PRs: prs,
				Title: textfmt.Clip(textfmt.OneLine(snap.Title), 80), Sender: textfmt.Clip(textfmt.OneLine(snap.Sender), 40), Count: 1}}
		if !reporterStopped && supervisor != "" && check() {
			if enqueued, err := d.host.QueueWake(ctx, WakeForwardFailed(), curTodo, g); err != nil {
				d.host.Logf("inbox: persist failed forward for supervision: %v", err)
			} else if enqueued {
				res.status, res.commitLedger = FellBack, true
				res.machineID, res.sessionID = machine, supervisor
			}
		}
	}
	now := time.Now().UTC()
	rec := inboxlink.ForwardRecord{
		InboxItemID: wireids.InboxItemID(snap.ID), TodoID: wireids.TodoID(curTodo.ID), Last: snap.Last, CanonicalURL: m.CanonicalURL(),
		Status: inboxlink.ForwardStatusOf(res.status), MachineID: wireids.MachineID(res.machineID), SessionID: wireids.SessionID(res.sessionID),
		ClientMsgID: wireids.ClientMsgID(res.clientMsgID), WasResume: res.wasResume, Reason: res.reason, ForwardedAt: now,
	}
	if res.uncertain {
		if pending != nil {
			release()
			return
		}
		// Keep the same client_msg_id retryable, and neither fall back nor mark it delivered.
		_ = d.finish(ctx, rec, true)
		return
	}
	if res.commitLedger {
		if err := d.finish(ctx, rec, true); err != nil {
			// The delivery succeeded but its record failed: advance the supervisor cursor so its second route does not
			// resend. The next pass retries the record with the same message id.
			d.links.Reached(f, curTodo.ID)
			if res.status != FellBack {
				d.emitNeedsUserInfo(ctx, curTodo, snap, m.CanonicalURL(), prs)
			}
			return
		}
	} else {
		withdraw()
		// An uncommitted failure releases the in-flight claim without a receipt.
		_ = d.finish(ctx, rec, false)
	}
	w := d.links.Forwarded(f, rec.Mark(curTodo.Title, m.MatchKind()), res.commitLedger, m.MatchKind() != inboxlink.MatchJudge, res.status == Failed)
	if w != nil {
		d.links.Save(ctx, "its deterministic todo forward", w)
	}
	if res.commitLedger {
		src, title, rawURL, prov := inboxlink.RefOf(&snap).Parts()
		if m.CanonicalURL() != "" {
			rawURL = m.CanonicalURL()
		}
		_, _, _, _ = taskapp.PersistGovernedInboxLink(ctx, d.store, curTodo.ID, snap.ID, src, title, rawURL, prov,
			links.SourceKindForward(), links.AuthorityAutomatic(), links.ConfidenceNone(), now)
	}
	// The PR-status route already told the feed of a coalesced fallback (#34981); a visible read-only item wakes nobody.
	if (res.commitLedger || w != nil) && !res.coalesced && res.status != inboxlink.StatusVisible {
		conv := cmp.Or(todobook.SupervisorOf(curTodo), curTodo.Origin)
		if err := d.host.AppendAudit(ctx, AuditRouted(), conv, curTodo.ID, "", rec.Audit(snap.Sender, "assistant"), now); err != nil {
			d.host.Logf("task %s: todo forward audit feed: %v", curTodo.ID, err)
		}
	}
	// The supervisor of a task in needs_user also hears what reached its Agent, to weigh it against the open ask (#13112).
	if res.commitLedger && res.status != FellBack {
		d.emitNeedsUserInfo(ctx, curTodo, snap, m.CanonicalURL(), prs)
	}
}

// finish persists a forward receipt and logs storage errors.
func (d *Forwarder) finish(ctx context.Context, rec inboxlink.ForwardRecord, persist bool) error {
	if err := d.receipts.Finish(ctx, d.store, rec, persist); err != nil {
		d.host.Logf("inbox: save todo forward ledger: %v", err)
		return err
	}
	return nil
}

// FormatEnvelope is the item as its task's Agent or supervisor receives it.
func FormatEnvelope(it *record.InboxItem, todo todobook.Todo, canonicalURL, matchKind string) string {
	return it.ForwardEnvelope(todo.ID, canonicalURL, matchKind, source.EventBody(it))
}

func (d *Forwarder) begin(ctx context.Context, rec inboxlink.ForwardRecord, check func() bool) bool {
	ok, err := d.receipts.Begin(ctx, d.store, rec, check)
	if err != nil {
		d.host.Logf("inbox: update pending forward: %v", err)
	}
	return ok
}

// emitNeedsUserInfo shares the "inbox:" key of the supervisor's own route, so the two dedupe on one wake.
func (d *Forwarder) emitNeedsUserInfo(ctx context.Context, curTodo todobook.Todo, snap record.InboxItem, canonicalURL string, prs []string) {
	if !inboxlink.NeedsUser(curTodo) {
		return
	}
	signal := supervisequeue.Signal{
		Todo: curTodo.ID, Kind: supervisequeue.SigInbox, Key: "inbox:" + snap.ID + "@" + snap.Last,
		Inbox: &prompts.SuperviseInbox{Item: snap.ID, Title: textfmt.Clip(textfmt.OneLine(snap.Title), 80), Sender: textfmt.Clip(textfmt.OneLine(snap.Sender), 40),
			Preview: textfmt.Clip(textfmt.OneLine(snap.Preview), 140), Count: max(snap.Count, 1), URL: canonicalURL, PRs: prs},
	}
	_, _ = d.host.QueueWake(ctx, WakeNeedsUser(), curTodo, signal)
}

// NoticeUnconfirmed asks a supervisor conversation to verify a delivery, once per event version even across task changes
// and manager restarts.
func (d *Forwarder) NoticeUnconfirmed(ctx context.Context, t todobook.Todo, it *record.InboxItem, pending inboxlink.ForwardRecord, url string, check func() bool) {
	_, conv, _ := d.host.Supervisor(ctx, t)
	if conv == "" || !check() {
		return
	}
	id := replyflow.NamedClientID("inbox verify\n" + it.ID + "\n" + pending.Last + "\n" + conv)
	_, _, sourceURL, _ := inboxlink.RefOf(it).Parts()
	body := map[string]string{"url": cmp.Or(sourceURL, url, pending.CanonicalURL)}
	if err := d.host.AppendAudit(ctx, AuditVerifyDelivery(), conv, t.ID, id, body, time.Now().UTC()); err != nil {
		d.host.Logf("inbox: append verification notice: %v", err)
	}
}

// Deliver sends, queues or resumes the bound Agent, and falls back to the supervising conversation only when it is
// definitely unavailable. pending is an earlier attempt whose outcome was ambiguous: its retries keep its target and
// client_msg_id and never emit a second notice.
func (d *Forwarder) Deliver(ctx context.Context, it *record.InboxItem, t todobook.Todo, canonicalURL, envelope string, pending *inboxlink.ForwardRecord, wait bool, check func() bool) Delivery {
	// Dispatch cannot rely on a display snapshot, even within one request.
	ctx = devicelist.Live(models.WithoutRequestDeviceMemo(ctx))
	clientMsgID := replyflow.NamedClientID("inbox-todo-forward\n" + it.ID + "\n" + t.ID + "\n" + it.Last)
	if pending != nil && pending.ClientMsgID != "" {
		clientMsgID = pending.ClientMsgID.String()
	}
	if it.Source == source.PostSource && it.Kind == inboxcontext.DeploymentSkipKind {
		mode := StalePRModeRead()
		if pending == nil && it.NowKey() != record.NowDoneMuted {
			mode = StalePRModeDeployment()
		}
		if blocked, waiting := d.host.StalePR(ctx, *it, t, canonicalURL, mode); waiting != nil {
			return *waiting
		} else if blocked {
			return Delivery{}
		}
	}
	if pending != nil && pending.Status == FellBack {
		return d.fallback(ctx, it, t, canonicalURL, envelope, pending.Reason, check, pending, RelayPhaseDirect())
	}
	if pending != nil && pending.MachineID != "" && pending.SessionID != "" {
		return d.retryUncertain(ctx, it, t, canonicalURL, envelope, *pending, clientMsgID, check)
	}
	// An event is evidence for the supervisor to verify, not authorization to restart a parked worker.
	if it.NowKey() == record.NowDoneMuted || t.Supervision != nil && t.Supervision.Parking() != nil {
		if !inboxlink.ForwardWakesSupervisor(it.Kind, canonicalURL, inboxlink.NeedsUser(t), wait, inboxlink.PRStatusUrgent(todobook.PrFacts(t, canonicalURL))) {
			return Delivery{status: inboxlink.StatusVisible, commitLedger: true, reason: "read-only PR activity stays in the Inbox while parked"}
		}
		if _, _, _, announced := d.host.RelayNotice(ctx, RelayPhasePeek(), t, "", "", "", canonicalURL, "", "", check); announced {
			return coalescedDelivery()
		}
		return d.fallback(ctx, it, t, canonicalURL, envelope, todobook.ReviewParked, check, nil, RelayPhaseAnnounce())
	}
	found, c, _, reason, _ := d.host.BoundAgent(ctx, t, "", "")
	if !found {
		return d.fallbackOrKeepVisible(ctx, it, t, canonicalURL, envelope, reason, wait, check)
	}
	if c.Status == proto.StatusOffline || c.ReadOnlyReason == "stopped" {
		return d.fallbackOrKeepVisible(ctx, it, t, canonicalURL, envelope, "the bound Agent is stopped", wait, check)
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	text, err := d.host.BudgetForward(sctx, c.MachineID, c.SessionID, clientMsgID, *it, canonicalURL, envelope)
	if err != nil {
		return Delivery{status: Failed, reason: err.Error()}
	}
	intent := inboxlink.ForwardRecord{
		InboxItemID: wireids.InboxItemID(it.ID), TodoID: wireids.TodoID(t.ID), Last: it.Last, CanonicalURL: canonicalURL,
		Status: statusUncertain, MachineID: wireids.MachineID(c.MachineID), SessionID: wireids.SessionID(c.SessionID), ClientMsgID: wireids.ClientMsgID(clientMsgID), ForwardedAt: time.Now().UTC(),
	}
	if !d.begin(ctx, intent, func() bool { return check() && d.targetCurrent(ctx, t, c, check) }) {
		return Delivery{}
	}
	unknown, err := d.host.SendAgent(sctx, c.MachineID, c.SessionID, text, clientMsgID)
	if err != nil {
		if unknown {
			return Delivery{status: statusUncertain, machineID: c.MachineID, sessionID: c.SessionID, clientMsgID: clientMsgID, reason: textfmt.Clip(textfmt.OneLine(err.Error()), 240), uncertain: true}
		}
		// A definite refusal is the only worker result that permits a new destination.
		if d.receipts.Intent(ctx, d.store, intent, false) != nil {
			return Delivery{}
		}
		return d.fallbackOrKeepVisible(ctx, it, t, canonicalURL, envelope, textfmt.Clip(textfmt.OneLine(err.Error()), 240), wait, check)
	}
	return sent(c, clientMsgID)
}

func (d *Forwarder) fallbackOrKeepVisible(ctx context.Context, it *record.InboxItem, t todobook.Todo, url, envelope, reason string, wait bool, check func() bool) Delivery {
	if !inboxlink.ForwardWakesSupervisor(it.Kind, url, inboxlink.NeedsUser(t), wait, inboxlink.PRStatusUrgent(todobook.PrFacts(t, url))) {
		return Delivery{status: inboxlink.StatusVisible, commitLedger: true, reason: "read-only PR activity stays in the Inbox"}
	}
	return d.fallback(ctx, it, t, url, envelope, reason, check, nil, RelayPhaseDirect())
}

// retryUncertain resolves an ambiguous delivery only through the original node's idempotent send or resume, under the
// same client_msg_id. It never falls back to the supervisor.
func (d *Forwarder) retryUncertain(ctx context.Context, it *record.InboxItem, t todobook.Todo, canonicalURL, envelope string, pending inboxlink.ForwardRecord, clientMsgID string, check func() bool) Delivery {
	stay := func(reason string) Delivery {
		return Delivery{status: statusUncertain, machineID: pending.MachineID.String(), sessionID: pending.SessionID.String(), clientMsgID: clientMsgID, wasResume: pending.WasResume, reason: textfmt.Clip(textfmt.OneLine(reason), 240), uncertain: true}
	}
	wait := func(reason string, temporary bool) Delivery {
		if !temporary || time.Since(pending.ForwardedAt) >= 3*time.Minute {
			d.NoticeUnconfirmed(ctx, t, it, pending, canonicalURL, check)
		}
		return stay(reason)
	}
	if !slices.ContainsFunc(t.Agents, func(a todobook.TodoAgent) bool {
		return a.MachineID == pending.MachineID.String() && a.SessionID == pending.SessionID.String() && a.ReleasedAt == nil && a.DismissedAt == nil && a.StartError == ""
	}) {
		return wait("original binding removed", false)
	}
	if todobook.TodoParking(t) != nil || it.NowKey() == record.NowDoneMuted {
		return wait("waiting for the original task to resume", true)
	}
	found, matched, device, _, unreachable := d.host.BoundAgent(ctx, t, pending.MachineID.String(), pending.SessionID.String())
	if !found || matched.MachineID != pending.MachineID.String() || matched.SessionID != pending.SessionID.String() {
		return wait("waiting for the original Agent binding", unreachable)
	}
	envelope, err := d.host.BudgetForward(ctx, matched.MachineID, matched.SessionID, clientMsgID, *it, canonicalURL, envelope)
	if err != nil {
		return stay(err.Error())
	}
	current := func() bool { return check() && d.targetCurrent(ctx, t, matched, check) }
	stopped := matched.Status == proto.StatusOffline || matched.ReadOnlyReason == "stopped"
	if stopped {
		if !pending.WasResume {
			return wait("original session stopped", true)
		}
		if err := d.host.ResumeAgent(ctx, t, device, matched, canonicalURL, envelope, clientMsgID, current); err != nil {
			return stay(err.Error())
		}
		return delivered(Resumed, matched, clientMsgID)
	}
	sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 90*time.Second)
	defer cancel()
	if !current() {
		return stay("task changed before retry")
	}
	if _, err := d.host.SendAgent(sctx, matched.MachineID, matched.SessionID, envelope, clientMsgID); err != nil {
		return stay(err.Error())
	}
	return sent(matched, clientMsgID)
}

// coalescedDelivery settles an event whose PR change the PR-status route already announced.
func coalescedDelivery() Delivery {
	return Delivery{status: FellBack, reason: "coalesced with the PR-status route", commitLedger: true, coalesced: true}
}

func (d *Forwarder) fallback(ctx context.Context, it *record.InboxItem, t todobook.Todo, canonicalURL, envelope, reason string, check func() bool, pending *inboxlink.ForwardRecord, phase RelayPhase) Delivery {
	reason = textfmt.Clip(textfmt.OneLine(reason), 240)
	machineID, convID, _ := d.host.Supervisor(ctx, t)
	if pending != nil && (pending.SessionID.String() != convID || pending.MachineID.String() != machineID) {
		d.NoticeUnconfirmed(ctx, t, it, *pending, canonicalURL, check)
		return Delivery{}
	}
	if machineID == "" || convID == "" {
		return Delivery{status: Failed, reason: reason + " (no supervising conversation)"}
	}
	key := replyflow.NamedClientID("inbox-todo-forward-fallback\n" + it.ID + "\n" + t.ID + "\n" + it.Last)
	if pending != nil && pending.ClientMsgID != "" {
		key = pending.ClientMsgID.String()
	}
	envelope, err := d.host.BudgetForward(ctx, machineID, convID, key, *it, canonicalURL, envelope)
	if err != nil {
		if pending != nil {
			return Delivery{uncertain: true}
		}
		return Delivery{status: Failed, reason: err.Error()}
	}
	intent := inboxlink.ForwardRecord{
		InboxItemID: wireids.InboxItemID(it.ID), TodoID: wireids.TodoID(t.ID), Last: it.Last, CanonicalURL: canonicalURL,
		Status: FellBack, MachineID: wireids.MachineID(machineID), SessionID: wireids.SessionID(convID), ClientMsgID: wireids.ClientMsgID(key), Reason: reason, ForwardedAt: time.Now().UTC(),
	}
	if pending == nil && !d.begin(ctx, intent, check) {
		return Delivery{}
	}
	accepted, failReason, ambiguous, coalesced := d.host.RelayNotice(ctx, phase, t, machineID, convID, key, canonicalURL, reason, envelope, check)
	if coalesced {
		return coalescedDelivery()
	}
	if !accepted {
		if pending != nil || ambiguous { // A refusal on a retry cannot rule out earlier acceptance.
			return Delivery{uncertain: true}
		}
		if err := d.receipts.Intent(ctx, d.store, intent, false); err != nil {
			d.host.Logf("inbox: withdraw rejected relay: %v", err)
		}
		if failReason == "" {
			return Delivery{}
		}
		return Delivery{status: Failed, reason: reason + " (" + failReason + ")"}
	}
	return Delivery{status: FellBack, machineID: machineID, sessionID: convID, reason: reason, commitLedger: true}
}
