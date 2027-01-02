package progress

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
)

type stubStore struct {
	*platformtest.MemStore
}

func (*stubStore) RetainedOwnerUtterances(context.Context, []int64, string) (map[int64]bool, error) {
	return nil, nil
}
func (*stubStore) ProgressTasks(context.Context, int) ([]db.ProgressTask, error) { return nil, nil }
func (*stubStore) ProgressLines(context.Context, []string, time.Time, int) ([]db.ProgressLine, error) {
	return nil, nil
}
func (*stubStore) UnsureOwnerUtterances(context.Context, time.Time, int) ([]db.OwnerUtteranceRow, error) {
	return nil, nil
}
func (*stubStore) SuggestedOwnerUtterances(context.Context, time.Time, int) ([]db.OwnerUtteranceRow, error) {
	return nil, nil
}
func (*stubStore) WriteProgress(context.Context, db.ProgressWrite) error { return nil }
func (*stubStore) CorrectOwnerUtterance(context.Context, db.OwnerUtteranceCorrection) error {
	return nil
}
func (*stubStore) SeeTaskWordsTask(context.Context, string, time.Time) error { return nil }
func (*stubStore) TaskOwnerUtterances(context.Context, string) ([]db.OwnerUtteranceRow, error) {
	return nil, nil
}
func (*stubStore) SortOwnerUtteranceInto(context.Context, db.OwnerUtteranceSorting) error { return nil }
func (*stubStore) RestoreOwnerUtterance(context.Context, int64, *db.TaskWordsLink) error  { return nil }
func (*stubStore) UnseeTaskWordsTask(context.Context, string) error                       { return nil }
func (*stubStore) Interactions(context.Context, string, string, int) ([]db.InteractionRecord, error) {
	return nil, nil
}
func (*stubStore) AcquireManagerBackgroundLease(context.Context, string, string, time.Duration) (*db.ManagerBackgroundLease, error) {
	return nil, nil
}
func (*stubStore) RenewManagerBackgroundLease(context.Context, *db.ManagerBackgroundLease, time.Duration) error {
	return nil
}
func (*stubStore) ReleaseManagerBackgroundLease(context.Context, *db.ManagerBackgroundLease) error {
	return nil
}

type stubHost struct {
	*platformtest.FakeBase
	st       *stubStore
	model    *ai.Client
	created  []string
	createFn func(ctx context.Context, id, title, notes, project, origin, directionID string) error
}

func newStubHost(t *testing.T) *stubHost {
	t.Helper()
	return &stubHost{
		FakeBase: platformtest.NewBase(t),
		st:       &stubStore{MemStore: &platformtest.MemStore{}},
	}
}

func (h *stubHost) Store() platform.Store { return h.st }
func (h *stubHost) PurposeModel(string) *ai.Client {
	return h.model
}
func (h *stubHost) CreateTask(ctx context.Context, id, title, notes, project, origin, directionID string) error {
	h.created = append(h.created, id)
	if h.createFn != nil {
		return h.createFn(ctx, id, title, notes, project, origin, directionID)
	}
	return nil
}
func (*stubHost) TasksKernelOn(context.Context) bool           { return true }
func (*stubHost) TriageSetting(context.Context, string) []byte { return nil }

type panicOnNilHost struct {
	*stubHost
}

func (p *panicOnNilHost) Store() platform.Store           { return p.stubHost.Store() }
func (p *panicOnNilHost) Logf(format string, args ...any) { p.stubHost.Logf(format, args...) }
func (p *panicOnNilHost) RunCtx() context.Context         { return p.stubHost.RunCtx() }
func (p *panicOnNilHost) Lang(ctx context.Context) i18n.Lang {
	return p.stubHost.Lang(ctx)
}
func (p *panicOnNilHost) Location(ctx context.Context) *time.Location {
	return p.stubHost.Location(ctx)
}
func (p *panicOnNilHost) Call(ctx context.Context, device, method string, params, out any) error {
	return p.stubHost.Call(ctx, device, method, params, out)
}
func (p *panicOnNilHost) Sessions(ctx context.Context, machine string) ([]proto.Session, error) {
	return p.stubHost.Sessions(ctx, machine)
}
func (p *panicOnNilHost) PurposeModel(id string) *ai.Client { return p.stubHost.PurposeModel(id) }
func (p *panicOnNilHost) CreateTask(ctx context.Context, id, title, notes, project, origin, directionID string) error {
	return p.stubHost.CreateTask(ctx, id, title, notes, project, origin, directionID)
}

// TestNilCollaboratorsFailClosed verifies that nil/zero *Progress, nil/typed-nil Host, omitted options,
// explicit nil option, and explicit nil callbacks never panic and fail closed across every collaborator
// accessor and public entry point.
func TestNilCollaboratorsFailClosed(t *testing.T) {
	ctx := t.Context()
	var typedNilHost *panicOnNilHost

	variants := []struct {
		name    string
		hasHost bool
		build   func(t *testing.T) *Progress
	}{
		{
			name:  "nil_progress",
			build: func(*testing.T) *Progress { return nil },
		},
		{
			name:  "zero_progress",
			build: func(*testing.T) *Progress { return &Progress{} },
		},
		{
			name:  "nil_host",
			build: func(*testing.T) *Progress { return New(nil, nil) },
		},
		{
			name:  "typed_nil_host",
			build: func(*testing.T) *Progress { return New(typedNilHost, nil) },
		},
		{
			name:    "omitted_options",
			hasHost: true,
			build:   func(t *testing.T) *Progress { return New(newStubHost(t), nil) },
		},
		{
			name:    "explicit_nil_option",
			hasHost: true,
			build:   func(t *testing.T) *Progress { return New(newStubHost(t), nil, nil) },
		},
		{
			name:    "explicit_nil_callbacks",
			hasHost: true,
			build: func(t *testing.T) *Progress {
				return New(
					newStubHost(t),
					nil,
					WithConversations(nil, nil, nil, nil),
					WithCards(nil, nil),
					WithTasks(nil, nil),
				)
			},
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			p := tc.build(t)

			// Moved collaborator accessors must strictly fail closed.
			if m, conv := p.mainConversation(ctx); m != "" || conv != "" {
				t.Fatalf("mainConversation() = (%q, %q), want (\"\", \"\")", m, conv)
			}
			if m, conv, err := p.startConversation(ctx, "brief", nil, "Title"); !errors.Is(err, errCollaboratorUnavailable) || m != "" || conv != "" {
				t.Fatalf("startConversation() = (%q, %q, %v), want empty + errCollaboratorUnavailable", m, conv, err)
			}
			if changed, err := p.archiveConversation(ctx, "mac-1", "conv-1"); !errors.Is(err, errCollaboratorUnavailable) || changed {
				t.Fatalf("archiveConversation() = (%v, %v), want (false, errCollaboratorUnavailable)", changed, err)
			}
			if err := p.drawCardView(ctx, "mac-1", "conv-1", "view_progress_1", wire.View{}, true); !errors.Is(err, errCollaboratorUnavailable) {
				t.Fatalf("drawCardView() = %v, want errCollaboratorUnavailable", err)
			}
			if err := p.setTaskDone(ctx, "todo_1", true); !errors.Is(err, errCollaboratorUnavailable) {
				t.Fatalf("setTaskDone(true) = %v, want errCollaboratorUnavailable", err)
			}
			if err := p.setTaskDone(ctx, "todo_1", false); !errors.Is(err, errCollaboratorUnavailable) {
				t.Fatalf("setTaskDone(false) = %v, want errCollaboratorUnavailable", err)
			}
			if views, running, err := p.taskViews(ctx, map[string]bool{"todo_1": true}); !errors.Is(err, errCollaboratorUnavailable) || views != nil || running != nil {
				t.Fatalf("taskViews() = (%v, %v, %v), want (nil, nil, errCollaboratorUnavailable)", views, running, err)
			}
			if raw := p.awaySetting(ctx); raw != nil {
				t.Fatalf("awaySetting() = %q, want nil", string(raw))
			}
			if m, conv, err := p.handToMain(ctx, "sort", "k1"); !errors.Is(err, errCollaboratorUnavailable) || m != "" || conv != "" {
				t.Fatalf("handToMain() = (%q, %q, %v), want empty + errCollaboratorUnavailable", m, conv, err)
			}

			// Host accessors must never panic on nil/typed-nil Host or nil *Progress.
			p.hostLogf("probe %s", tc.name)
			if p.hostRunCtx() == nil {
				t.Fatal("hostRunCtx() = nil, want non-nil context")
			}
			if p.hostLocation(ctx) == nil {
				t.Fatal("hostLocation() = nil, want non-nil location")
			}
			_ = p.hostLang(ctx)
			if !tc.hasHost {
				if p.store() != nil {
					t.Fatal("store() != nil without host")
				}
				if p.hostPurposeModel(ReadPurpose) != nil {
					t.Fatal("hostPurposeModel() != nil without host")
				}
				if err := p.hostCall(ctx, "mac-1", "session.items", nil, nil); !errors.Is(err, errCollaboratorUnavailable) {
					t.Fatalf("hostCall() = %v, want errCollaboratorUnavailable", err)
				}
				if list, err := p.hostSessions(ctx, "mac-1"); !errors.Is(err, errCollaboratorUnavailable) || list != nil {
					t.Fatalf("hostSessions() = (%v, %v), want (nil, errCollaboratorUnavailable)", list, err)
				}
				if err := p.hostCreateTask(ctx, "todo_1", "Title", "Notes", "", "", ""); !errors.Is(err, errCollaboratorUnavailable) {
					t.Fatalf("hostCreateTask() = %v, want errCollaboratorUnavailable", err)
				}
			}

			// Public entry points fail closed cleanly without panicking.
			call := modapi.ToolCall{Machine: "mac-1", Session: "main-1"}
			if _, err := p.Start(ctx, &call); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
				t.Fatalf("Start() = %v, want ErrOwnerWordsProgressUnavailable", err)
			}
			p.Presence(time.Now().UTC(), modapi.OwnerPresenceOnline)
			if _, err := p.Read(ctx, call, modapi.OwnerWordsProgressRead{Task: "todo_1"}); !errors.Is(err, modapi.ErrOwnerWordsProgressNotRun) {
				t.Fatalf("Read() = %v, want ErrOwnerWordsProgressNotRun", err)
			}
			if _, err := p.Write(ctx, call, modapi.OwnerWordsProgressWrite{Task: "todo_1"}); !errors.Is(err, modapi.ErrOwnerWordsProgressNotRun) {
				t.Fatalf("Write() = %v, want ErrOwnerWordsProgressNotRun", err)
			}
			if _, err := p.Finish(ctx, call, "note"); !errors.Is(err, modapi.ErrOwnerWordsProgressNotRun) {
				t.Fatalf("Finish() = %v, want ErrOwnerWordsProgressNotRun", err)
			}
			if _, err := p.SortItems(ctx, call); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
				t.Fatalf("SortItems() = %v, want ErrOwnerWordsProgressUnavailable", err)
			}
			if _, err := p.SortApply(ctx, call, modapi.OwnerWordsSortApply{}); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
				t.Fatalf("SortApply() = %v, want ErrOwnerWordsProgressUnavailable", err)
			}
			if _, err := p.SortDone(ctx, call); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
				t.Fatalf("SortDone() = %v, want ErrOwnerWordsProgressUnavailable", err)
			}
			handler, ok := p.Apply("main-1", CardPrefix+"run1", wire.ViewActionInput{Action: applyAction, Page: confirmPage})
			if !ok || handler == nil {
				t.Fatalf("Apply() = (%v, %v), want claimed handler", handler != nil, ok)
			}
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodPost, "/", nil))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("Apply HTTP status = %d, want %d", rec.Code, http.StatusServiceUnavailable)
			}
			if p == nil {
				if err := p.Run(ctx, nil); !errors.Is(err, modapi.ErrOwnerWordsProgressUnavailable) {
					t.Fatalf("nil.Run() = %v, want ErrOwnerWordsProgressUnavailable", err)
				}
			}
		})
	}
}

// TestUnwiredSetTaskDoneNeverSilentlyClosesOrReopens verifies that applyOne and putBack fail closed
// with a non-nil error when SetTaskDone is unwired.
func TestUnwiredSetTaskDoneNeverSilentlyClosesOrReopens(t *testing.T) {
	ctx := t.Context()
	host := newStubHost(t)
	now := time.Now().UTC()
	p := New(host, nil)

	if _, err := p.applyOne(ctx, host.st, fieldTask+"todo_1", valueNotTask, now); !errors.Is(err, errCollaboratorUnavailable) {
		t.Fatalf("applyOne(not_task) = %v, want errCollaboratorUnavailable", err)
	}
	if err := p.putBack(ctx, host.st, sortEntry{Do: string(modapi.OwnerWordsSortClose), Task: "todo_1"}); !errors.Is(err, errCollaboratorUnavailable) {
		t.Fatalf("putBack(close) = %v, want errCollaboratorUnavailable", err)
	}
}

// TestWiredCollaboratorsDelegateDirectly verifies that all 8 construction-time collaborators
// and embedded Host accessors delegate directly with exact arguments and return values.
func TestWiredCollaboratorsDelegateDirectly(t *testing.T) {
	ctx := t.Context()
	host := newStubHost(t)
	host.FakeBase.SetHello(assistantwire.Hello{Locale: "en"})
	host.FakeBase.SetSessions("mac-1", proto.Session{MachineID: "mac-1", SessionID: "s-1"})

	var (
		gotStartText, gotStartTitle string
		gotStartSource              *proto.MessageSource
		gotArchMachine, gotArchConv string
		gotDrawMachine, gotDrawConv string
		gotDrawID                   string
		gotDrawShow                 bool
		gotDoneID                   string
		gotDoneFlag                 bool
		gotViewIDs                  map[string]bool
		gotHandText, gotHandKey     string
		wantTray                    = &assistantwire.ConversationTrayEntry{N: 2}
		wantViews                   = map[string]assistantwire.TodoSummary{"todo_1": {Phase: assistantwire.TodoPhaseNeedsYou}}
		wantAway                    = json.RawMessage(`{"hours":3}`)
	)

	p := New(
		host,
		nil,
		WithConversations(
			func(context.Context) (string, string) { return "mac-hub", "main-1" },
			func(_ context.Context, text string, source *proto.MessageSource, title string) (string, string, error) {
				gotStartText, gotStartSource, gotStartTitle = text, source, title
				return "mac-hub", "prog-1", nil
			},
			func(_ context.Context, machine, conversation string) (bool, error) {
				gotArchMachine, gotArchConv = machine, conversation
				return true, nil
			},
			func(_ context.Context, text, key string) (string, string, error) {
				gotHandText, gotHandKey = text, key
				return "mac-hub", "main-1", nil
			},
		),
		WithCards(
			func(_ context.Context, machine, conversation, id string, _ wire.View, show bool) error {
				gotDrawMachine, gotDrawConv, gotDrawID, gotDrawShow = machine, conversation, id, show
				return nil
			},
			func(context.Context) []byte { return wantAway },
		),
		WithTasks(
			func(_ context.Context, id string, done bool) error {
				gotDoneID, gotDoneFlag = id, done
				return nil
			},
			func(_ context.Context, ids map[string]bool) (map[string]assistantwire.TodoSummary, *assistantwire.ConversationTrayEntry, error) {
				gotViewIDs = ids
				return wantViews, wantTray, nil
			},
		),
	)

	if m, conv := p.mainConversation(ctx); m != "mac-hub" || conv != "main-1" {
		t.Fatalf("mainConversation() = (%q, %q), want (mac-hub, main-1)", m, conv)
	}
	src := &proto.MessageSource{Kind: proto.SourceOwnerWordsProgress, Title: "Progress"}
	if m, conv, err := p.startConversation(ctx, "hello", src, "Progress"); err != nil || m != "mac-hub" || conv != "prog-1" {
		t.Fatalf("startConversation() = (%q, %q, %v), want (mac-hub, prog-1, nil)", m, conv, err)
	}
	if gotStartText != "hello" || gotStartSource != src || gotStartTitle != "Progress" {
		t.Fatalf("startConversation args = (%q, %v, %q)", gotStartText, gotStartSource, gotStartTitle)
	}
	if changed, err := p.archiveConversation(ctx, "mac-hub", "prog-1"); err != nil || !changed {
		t.Fatalf("archiveConversation() = (%v, %v), want (true, nil)", changed, err)
	}
	if gotArchMachine != "mac-hub" || gotArchConv != "prog-1" {
		t.Fatalf("archiveConversation args = (%q, %q)", gotArchMachine, gotArchConv)
	}
	if err := p.drawCardView(ctx, "mac-hub", "main-1", "view_progress_1", wire.View{Title: "Card"}, true); err != nil {
		t.Fatalf("drawCardView() = %v", err)
	}
	if gotDrawMachine != "mac-hub" || gotDrawConv != "main-1" || gotDrawID != "view_progress_1" || !gotDrawShow {
		t.Fatalf("drawCardView args = (%q, %q, %q, %v)", gotDrawMachine, gotDrawConv, gotDrawID, gotDrawShow)
	}
	if err := p.setTaskDone(ctx, "todo_1", true); err != nil || gotDoneID != "todo_1" || !gotDoneFlag {
		t.Fatalf("setTaskDone() = %v, args = (%q, %v)", err, gotDoneID, gotDoneFlag)
	}
	ids := map[string]bool{"todo_1": true}
	views, running, err := p.taskViews(ctx, ids)
	if err != nil || views["todo_1"].Phase != assistantwire.TodoPhaseNeedsYou || running != wantTray || !gotViewIDs["todo_1"] {
		t.Fatalf("taskViews() = (%v, %v, %v)", views, running, err)
	}
	if raw := p.awaySetting(ctx); string(raw) != string(wantAway) {
		t.Fatalf("awaySetting() = %q, want %q", string(raw), string(wantAway))
	}
	if m, conv, err := p.handToMain(ctx, "sort text", "sort-1"); err != nil || m != "mac-hub" || conv != "main-1" {
		t.Fatalf("handToMain() = (%q, %q, %v), want (mac-hub, main-1, nil)", m, conv, err)
	}
	if gotHandText != "sort text" || gotHandKey != "sort-1" {
		t.Fatalf("handToMain args = (%q, %q)", gotHandText, gotHandKey)
	}
	if list, err := p.hostSessions(ctx, "mac-1"); err != nil || len(list) != 1 || list[0].SessionID != "s-1" {
		t.Fatalf("hostSessions() = (%v, %v)", list, err)
	}
	if err := p.hostCreateTask(ctx, "todo_new", "New", "Notes", "", "", ""); err != nil || len(host.created) != 1 || host.created[0] != "todo_new" {
		t.Fatalf("hostCreateTask() = %v, created=%v", err, host.created)
	}
}
