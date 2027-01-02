package inboxforward

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inbox/record"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	todobook "github.com/nwverse/persona/server/internal/assistant/task/book"
	"github.com/nwverse/persona/server/internal/assistant/task/inboxlink"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Host is what a forward needs of the other parts of the assistant: the facts it checks and the sends it asks for. The
// order of the steps, and what each outcome means for the receipt, stay with the Forwarder.
type Host interface {
	ForwardEnabled(ctx context.Context) bool
	IDAllowed(ctx context.Context, itemID string) (bool, error)
	// LoadIndex reads the open tasks an item can match, nil when there are none or their links cannot be read.
	LoadIndex(ctx context.Context) *inboxlink.Index
	StalePR(ctx context.Context, it record.InboxItem, todo todobook.Todo, url string, mode StalePRMode) (blocked bool, waiting *Delivery)
	ObserveCI(ctx context.Context, it record.InboxItem, candidate inboxlink.Candidate) bool
	// BoundAgent finds the to-do's latest bound session. With a target it first requires the target's computer to be
	// reachable, and returns that computer as read then, for ResumeAgent.
	BoundAgent(ctx context.Context, todo todobook.Todo, targetMachineID, targetSessionID string) (found bool, session proto.Session, target assistantwire.Device, reason string, unreachable bool)
	Supervisor(ctx context.Context, todo todobook.Todo) (machineID, conversationID string, reporterStopped bool)
	BudgetForward(ctx context.Context, machineID, sessionID, key string, it record.InboxItem, canonicalURL, envelope string) (string, error)
	SendAgent(ctx context.Context, machineID, sessionID, text, clientMsgID string) (unknown bool, err error)
	// ResumeAgent resumes the stopped session on the caller's to-do snapshot. It calls check after the resume policy and
	// right before the send.
	ResumeAgent(ctx context.Context, todo todobook.Todo, device assistantwire.Device, session proto.Session, url, text, clientMsgID string, check func() bool) error
	RelayNotice(ctx context.Context, phase RelayPhase, task todobook.Todo, machineID, conversationID, onceID, url, reason, body string, check func() bool) (accepted bool, failReason string, ambiguous, coalesced bool)
	QueueWake(ctx context.Context, kind WakeKind, todo todobook.Todo, signal supervisequeue.Signal) (queued bool, err error)
	AppendAudit(ctx context.Context, kind AuditKind, conversation, ref, id string, body map[string]string, at time.Time) error
	Logf(format string, args ...any)
}

// Reserver reserves an external source's receipt before its event is forwarded the legacy way.
type Reserver interface {
	ReserveLegacyExternalInbox(ctx context.Context, it record.InboxItem, todoID string) (func(context.Context) error, bool, error)
}

// Forwarder delivers Inbox items to their tasks.
type Forwarder struct {
	book     *todobook.Book
	store    platform.Store
	links    *inboxlink.Linker
	receipts *inboxlink.ForwardLedger
	sources  Reserver
	host     Host
}

// New is a forwarder over the task book, the items' links, the forward receipts and the external sources.
func New(book *todobook.Book, store platform.Store, links *inboxlink.Linker, receipts *inboxlink.ForwardLedger, sources Reserver, host Host) *Forwarder {
	return &Forwarder{book: book, store: store, links: links, receipts: receipts, sources: sources, host: host}
}

// Delivery is the outcome of one forward attempt. An empty status means it was abandoned before sending.
type Delivery struct {
	status       string
	machineID    string
	sessionID    string
	clientMsgID  string
	wasResume    bool
	reason       string
	commitLedger bool
	uncertain    bool
	// coalesced means the PR-status route already announced this same head within the window: the receipt is committed
	// but no relay, audit row or wake is emitted (#34981).
	coalesced bool
}

// QueuedDelivery is an event that waits with the named worker under clientMsgID.
func QueuedDelivery(machineID, sessionID, clientMsgID string) Delivery {
	return delivered(Queued, proto.Session{MachineID: machineID, SessionID: sessionID}, clientMsgID)
}

// FailedDelivery is an event that reached nobody.
func FailedDelivery(reason string) Delivery { return Delivery{status: Failed, reason: reason} }

// sent is a send the session c took: a working one reads it after its turn.
func sent(c proto.Session, clientMsgID string) Delivery {
	if c.Status == proto.StatusWorking || c.State == proto.StateWorking {
		return delivered(Queued, c, clientMsgID)
	}
	return delivered(Forwarded, c, clientMsgID)
}

func delivered(status string, to proto.Session, clientMsgID string) Delivery {
	return Delivery{status: status, machineID: to.MachineID, sessionID: to.SessionID, clientMsgID: clientMsgID, commitLedger: true}
}

func (d Delivery) Status() string     { return d.status }
func (d Delivery) SessionID() string  { return d.sessionID }
func (d Delivery) WasResume() bool    { return d.wasResume }
func (d Delivery) Reason() string     { return d.reason }
func (d Delivery) CommitLedger() bool { return d.commitLedger }
func (d Delivery) Coalesced() bool    { return d.coalesced }

// StalePRMode says what Host.StalePR may do with the observation it checks. The zero value only reads.
type StalePRMode struct{ mode uint8 }

// StalePRModeRead only checks whether the PR observation is stale.
func StalePRModeRead() StalePRMode { return StalePRMode{} }

// StalePRModeDeployment first hands the skip to the deployment wait the task is parked on, then checks staleness.
func StalePRModeDeployment() StalePRMode { return StalePRMode{mode: 1} }

// WakeKind says what Host.QueueWake tells the supervisor of a task.
type WakeKind struct{ kind uint8 }

// WakeForwardFailed persists the wake for an event that reached nobody, when supervision of the task allows it.
func WakeForwardFailed() WakeKind { return WakeKind{} }

// WakeNeedsUser tells the supervisor of a task waiting for the user what reached its Agent, unless the PR is another
// task's.
func WakeNeedsUser() WakeKind { return WakeKind{kind: 1} }

// AuditKind says which conversation entry Host.AppendAudit writes. The zero value is a routed event.
type AuditKind struct{ kind uint8 }

// AuditRouted records where the event went.
func AuditRouted() AuditKind { return AuditKind{} }

// AuditVerifyDelivery asks once per id for an unconfirmed delivery to be verified.
func AuditVerifyDelivery() AuditKind { return AuditKind{kind: 1} }

// RelayPhase says how Host.RelayNotice treats the window in which a PR change is announced once. The zero value is a
// direct send.
type RelayPhase struct{ phase uint8 }

// RelayPhaseDirect sends outside the window: a retry of a notice must reach the supervisor under its first id.
func RelayPhaseDirect() RelayPhase { return RelayPhase{} }

// RelayPhasePeek sends nothing and only reports whether the window already holds the change.
func RelayPhasePeek() RelayPhase { return RelayPhase{phase: 1} }

// RelayPhaseAnnounce sends unless the window already holds the change, and records it there once accepted.
func RelayPhaseAnnounce() RelayPhase { return RelayPhase{phase: 2} }
