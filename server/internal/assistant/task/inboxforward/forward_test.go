package inboxforward

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inbox/ledger"
	"github.com/nwverse/persona/server/internal/assistant/inbox/ledger/ledgertest"
	"github.com/nwverse/persona/server/internal/assistant/inbox/record"
	"github.com/nwverse/persona/server/internal/assistant/inbox/source"
	"github.com/nwverse/persona/server/internal/assistant/inboxcontext"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	todobook "github.com/nwverse/persona/server/internal/assistant/task/book"
	"github.com/nwverse/persona/server/internal/assistant/task/inboxlink"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// fakeHost plays the root Service. calls lists the delivery steps in order; an unset Host method panics.
type fakeHost struct {
	Host
	calls     []string
	stale     bool      // StalePR finds a newer observation
	waiting   *Delivery // what the deployment wait makes of the event
	announced bool      // the PR-status route already announced the change
	machine   string    // the supervisor
	conv      string
	bound     *proto.Session
	device    assistantwire.Device
	onceID    string
	resumed   todobook.Todo
	resumedOn assistantwire.Device
	index     *inboxlink.Index
	book      *todobook.Book
	sendErr   error
	unknown   bool // the node's answer to the send was ambiguous
}

func (h *fakeHost) StalePR(_ context.Context, _ record.InboxItem, _ todobook.Todo, _ string, mode StalePRMode) (bool, *Delivery) {
	if mode == StalePRModeDeployment() {
		h.calls = append(h.calls, "stale:deployment")
		if h.waiting != nil {
			return false, h.waiting
		}
	} else {
		h.calls = append(h.calls, "stale:read")
	}
	return h.stale, nil
}

func (h *fakeHost) BoundAgent(_ context.Context, _ todobook.Todo, _, _ string) (bool, proto.Session, assistantwire.Device, string, bool) {
	h.calls = append(h.calls, "bound")
	if h.bound == nil {
		return false, proto.Session{}, assistantwire.Device{}, "no bound Agent", false
	}
	return true, *h.bound, h.device, "", false
}

func (h *fakeHost) Supervisor(context.Context, todobook.Todo) (string, string, bool) {
	h.calls = append(h.calls, "supervisor")
	return h.machine, h.conv, false
}

func (h *fakeHost) BudgetForward(_ context.Context, _, _, _ string, _ record.InboxItem, _, envelope string) (string, error) {
	h.calls = append(h.calls, "budget")
	return envelope, nil
}

func (h *fakeHost) RelayNotice(_ context.Context, phase RelayPhase, _ todobook.Todo, _, _, onceID, _, _, _ string, _ func() bool) (bool, string, bool, bool) {
	switch phase {
	case RelayPhasePeek():
		h.calls = append(h.calls, "relay:peek")
		return false, "", false, h.announced
	case RelayPhaseAnnounce():
		h.calls = append(h.calls, "relay:announce")
		if h.announced {
			return false, "", false, true
		}
	default:
		h.calls = append(h.calls, "relay:direct")
	}
	h.onceID = onceID
	return true, "", false, false
}

func (h *fakeHost) ResumeAgent(_ context.Context, todo todobook.Todo, device assistantwire.Device, _ proto.Session, _, _, _ string, check func() bool) error {
	if !check() {
		return errors.New("changed")
	}
	h.calls = append(h.calls, "resume")
	h.resumed, h.resumedOn = todo, device
	return nil
}

func (h *fakeHost) SendAgent(context.Context, string, string, string, string) (bool, error) {
	h.calls = append(h.calls, "send")
	return h.unknown, h.sendErr
}

func (h *fakeHost) Logf(string, ...any)                        {}
func (h *fakeHost) ForwardEnabled(context.Context) bool        { return true }
func (h *fakeHost) LoadIndex(context.Context) *inboxlink.Index { return h.index }
func (h *fakeHost) IDAllowed(_ context.Context, id string) (bool, error) {
	h.calls = append(h.calls, "allowed:"+id)
	return false, nil
}

// settings is a store with no receipts yet; unread fails their read.
type settings struct {
	platform.Store
	unread bool
}

func (s *settings) Setting(context.Context, string, any) (bool, error) {
	if s.unread {
		return false, errors.New("unread")
	}
	return false, nil
}
func (s *settings) PutSetting(context.Context, string, any) error { return nil }

type itemCore struct{}

func (itemCore) Store() platform.Store { return nil }
func (itemCore) Now() time.Time        { return time.Now() }
func (itemCore) Lang() i18n.Lang       { return i18n.ZhHans }
func (itemCore) Logf(string, ...any)   {}

const deliverURL = "https://github.com/example/repo/pull/7"

func parkedTask() todobook.Todo {
	return todobook.Todo{ID: "t1", Supervision: &todobook.Supervision{State: todobook.ReviewParked, Reviews: []todobook.TaskReview{{Verdict: todobook.ReviewParked}}}}
}

func deliverTo(t *testing.T, host *fakeHost, it *record.InboxItem, task todobook.Todo, pending *inboxlink.ForwardRecord) Delivery {
	t.Helper()
	return New(host.book, &settings{}, nil, &inboxlink.ForwardLedger{}, nil, host).Deliver(t.Context(), it, task, deliverURL, "envelope", pending, true, func() bool { return true })
}

func wantCalls(t *testing.T, host *fakeHost, want ...string) {
	t.Helper()
	if !slices.Equal(host.calls, want) {
		t.Fatalf("calls = %v, want %v", host.calls, want)
	}
}

// Every skipped deployment is checked for staleness once. Only the first attempt at an unmuted one may reach the
// deployment wait.
func TestDeliverDeploymentSkipStaleness(t *testing.T) {
	waiting := QueuedDelivery("mac", "worker", "wait-1")
	pending := &inboxlink.ForwardRecord{Status: FellBack, MachineID: "mac", SessionID: "main", ClientMsgID: "first", Reason: todobook.ReviewParked}
	for _, tc := range []struct {
		name         string
		muted, stale bool
		pending      *inboxlink.ForwardRecord
		waiting      *Delivery
		status       string
		want         []string
	}{
		{name: "first attempt joins the wait", waiting: &waiting, status: Queued, want: []string{"stale:deployment"}},
		{name: "first attempt outside the wait", status: FellBack,
			want: []string{"stale:deployment", "relay:peek", "supervisor", "budget", "relay:announce"}},
		{name: "first attempt is stale", stale: true, want: []string{"stale:deployment"}},
		{name: "retry never joins the wait", pending: pending, waiting: &waiting, status: FellBack,
			want: []string{"stale:read", "supervisor", "budget", "relay:direct"}},
		{name: "stale retry", pending: pending, waiting: &waiting, stale: true, want: []string{"stale:read"}},
		{name: "muted never joins the wait", muted: true, waiting: &waiting, status: FellBack,
			want: []string{"stale:read", "relay:peek", "supervisor", "budget", "relay:announce"}},
		{name: "stale muted wakes nobody", muted: true, waiting: &waiting, stale: true, want: []string{"stale:read"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := &fakeHost{machine: "mac", conv: "main", stale: tc.stale, waiting: tc.waiting}
			it := &record.InboxItem{ID: "i1", Source: source.PostSource, Kind: inboxcontext.DeploymentSkipKind, Last: "c1"}
			if tc.muted {
				it.Done(time.Now(), "read")
				it.Chain = []record.InboxChainEntry{{Kind: record.ChainDone, By: ledger.DoneByMuted}}
				if it.NowKey() != record.NowDoneMuted {
					t.Fatalf("item state = %q, want muted", it.NowKey())
				}
			}
			if got := deliverTo(t, host, it, parkedTask(), tc.pending); got.Status() != tc.status {
				t.Fatalf("delivery = %+v, want status %q", got, tc.status)
			}
			wantCalls(t, host, tc.want...)
		})
	}
}

func TestDeliverParkedNotice(t *testing.T) {
	it := &record.InboxItem{ID: "i1", Source: "github", Kind: "review_conflict", Last: "c1"}

	t.Run("an announced change settles before any supervisor lookup", func(t *testing.T) {
		host := &fakeHost{announced: true}
		if got := deliverTo(t, host, it, parkedTask(), nil); !got.Coalesced() || !got.CommitLedger() || got.Status() != FellBack {
			t.Fatalf("delivery = %+v, want the event settled by the announcement", got)
		}
		wantCalls(t, host, "relay:peek")
	})
	t.Run("a retry keeps its first id outside the window", func(t *testing.T) {
		host := &fakeHost{machine: "mac", conv: "main", announced: true}
		pending := &inboxlink.ForwardRecord{Status: FellBack, MachineID: "mac", SessionID: "main", ClientMsgID: "first", Reason: todobook.ReviewParked}
		if got := deliverTo(t, host, it, parkedTask(), pending); got.Coalesced() || got.Status() != FellBack || got.SessionID() != "main" {
			t.Fatalf("delivery = %+v, want the retry sent", got)
		}
		wantCalls(t, host, "supervisor", "budget", "relay:direct")
		if host.onceID != "first" {
			t.Fatalf("retry used id %q, want the first one", host.onceID)
		}
	})
}

// linkedBook has task t1, which the session worker on mac works on.
func linkedBook(t *testing.T) *todobook.Book {
	t.Helper()
	book := todobook.New(todobook.NewConfig(todobook.WithConfigNow(time.Now)))
	if _, err := book.LoadInventory(t.Context(), todobook.NewInventoryDeps()); err != nil {
		t.Fatal(err)
	}
	book.AddRow(t.Context(), db.TodoRow{ID: "t1", Title: "renamed", Origin: "conv1"})
	if _, err := book.LinkAgent(t.Context(), todobook.NewAgentLinkRequest(todobook.WithAgentLinkRequestTodoID("t1"), todobook.WithAgentLinkRequestMachineID("mac"), todobook.WithAgentLinkRequestSessionID("worker"))); err != nil {
		t.Fatal(err)
	}
	return book
}

// Only a definite refusal may take the event to another destination: an ambiguous answer keeps the Agent and the id.
func TestDeliverSendOutcomes(t *testing.T) {
	for name, tc := range map[string]struct {
		err     error
		unknown bool
		status  string
		want    []string
	}{
		"accepted":  {status: Forwarded, want: []string{"bound", "budget", "bound", "send"}},
		"ambiguous": {err: errors.New("timeout"), unknown: true, status: statusUncertain, want: []string{"bound", "budget", "bound", "send"}},
		"refused":   {err: errors.New("gone"), status: FellBack, want: []string{"bound", "budget", "bound", "send", "supervisor", "budget", "relay:direct"}},
	} {
		t.Run(name, func(t *testing.T) {
			host := &fakeHost{book: linkedBook(t), bound: &proto.Session{MachineID: "mac", SessionID: "worker"}, machine: "mac", conv: "main", sendErr: tc.err, unknown: tc.unknown}
			task, _ := host.book.Now("t1")
			got := deliverTo(t, host, &record.InboxItem{ID: "i1", Source: "github", Kind: "review_conflict", Last: "c1"}, task, nil)
			if got.Status() != tc.status || got.CommitLedger() == tc.unknown {
				t.Fatalf("delivery = %+v, want status %q", got, tc.status)
			}
			wantCalls(t, host, tc.want...)
		})
	}
}

// The resume takes the to-do and the computer as read before it. The target is checked again only right before the send,
// and a task that changed hands meanwhile is left for a later pass.
func TestDeliverResumesFromTheSnapshot(t *testing.T) {
	book := linkedBook(t)
	for _, moved := range []bool{false, true} {
		task, _ := book.Now("t1")
		if task.Title = "as read"; moved {
			task.Origin = "conv2"
		}
		pending := &inboxlink.ForwardRecord{Status: statusUncertain, MachineID: "mac", SessionID: "worker", ClientMsgID: "first", WasResume: true, ForwardedAt: time.Now()}
		host := &fakeHost{
			book:   book,
			bound:  &proto.Session{MachineID: "mac", SessionID: "worker", Status: proto.StatusOffline},
			device: assistantwire.Device{ID: "mac", Name: "Studio", Reachable: true},
		}
		got := deliverTo(t, host, &record.InboxItem{ID: "i1", Source: "github", Kind: "mention", Last: "c1"}, task, pending)
		if got.clientMsgID != "first" {
			t.Fatalf("delivery = %+v, want it under the first id", got)
		}
		if moved {
			if wantCalls(t, host, "bound", "budget", "bound"); got.Status() != statusUncertain {
				t.Fatalf("delivery = %+v, want it kept for a later pass", got)
			}
			continue
		}
		wantCalls(t, host, "bound", "budget", "bound", "resume")
		if got.Status() != Resumed || host.resumed.Title != "as read" || host.resumedOn.Name != "Studio" {
			t.Fatalf("%s: resumed %+v on %+v, want the caller's snapshot", got.Status(), host.resumed, host.resumedOn)
		}
	}
}

// Another row may have taken a Lark mention to its task already. Only the receipts know, so a pass that could not read
// them offers no mention, even if a later read works.
func TestForwardPassHoldsMentionsWithoutReceipts(t *testing.T) {
	const url = "https://github.com/example/repo/pull/7"
	for _, unread := range []bool{false, true} {
		items := ledger.New(itemCore{}, nil, nil, nil, nil, nil, nil)
		items.Publish("i1", &record.InboxItem{ID: "i1", Source: "larkcli", Kind: record.KindMention, Last: "c1", UpdatedAt: time.Now(), Connector: &assistantwire.InboxConnector{URL: url}})
		host := &fakeHost{index: inboxlink.NewIndex()}
		host.index.AddTask(todobook.Todo{ID: "t1", PRURL: url}, nil, nil)
		New(nil, &settings{unread: unread}, inboxlink.NewLinker(items, ledgertest.SourceRules), &inboxlink.ForwardLedger{}, nil, host).ForwardPass(t.Context(), "")
		if offered := slices.Contains(host.calls, "allowed:i1"); offered == unread {
			t.Errorf("receipts unread=%t: mention offered=%t", unread, offered)
		}
	}
}
