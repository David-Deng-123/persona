package spacereview

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/isolatedreview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/devices"
	"github.com/nwverse/persona/server/internal/i18n"
)

type typedNilHost struct{}

type fakeFleet struct {
	summaries map[string]devices.Summary
	connected []string
	pending   []string
	calls     int
}

func (f *fakeFleet) Summary(id string) (devices.Summary, bool) {
	f.calls++
	s, ok := f.summaries[id]
	return s, ok
}
func (f *fakeFleet) ConnectedNodeIDs() []string                          { return f.connected }
func (f *fakeFleet) PendingMachineIDs(context.Context) ([]string, error) { return f.pending, nil }
func (f *fakeFleet) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errors.New("unused")
}

func TestNilCollaboratorsFailClosed(t *testing.T) {
	ctx := t.Context()
	var typedHost *typedNilHost
	var typedFleet *fakeFleet
	cases := []struct {
		name string
		r    *Reviewer
	}{
		{name: "nil reviewer", r: nil},
		{name: "zero reviewer", r: &Reviewer{}},
		{name: "nil host omitted opts", r: New(nil)},
		{name: "typed-nil host omitted opts", r: New(typedHost)},
		{name: "explicit nil opt", r: New(nil, nil)},
		{name: "explicit nil callbacks", r: New(nil, WithGates(nil, nil, nil), WithModel(nil, nil, nil), WithLang(nil))},
		{name: "typed-nil fleet callback", r: New(typedHost, nil, WithGates(nil, nil, nil), WithModel(nil, nil, func() isolatedreview.Fleet { return typedFleet }), WithLang(nil))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.r != nil && tc.r.host != nil {
				t.Fatalf("host = %#v, want nil after normalization", tc.r.host)
			}
			if tc.r.spaceReviewOn(ctx) {
				t.Fatal("spaceReviewOn must fail closed to false")
			}
			if tc.r.isolatedSpace(ctx, "m1", "s1") {
				t.Fatal("isolatedSpace must fail closed to false")
			}
			if tc.r.ownerTurn(ctx, "m1", "s1") {
				t.Fatal("ownerTurn must fail closed to false")
			}
			if b, cfg, fp, err := tc.r.resolveReviewPlan(ctx); !errors.Is(err, ErrNotConfigured) || b != (assistantwire.ModelBinding{}) || cfg.Configured() || fp != "" {
				t.Fatalf("resolveReviewPlan = (%+v, %+v, %q, %v), want zero + ErrNotConfigured", b, cfg, fp, err)
			}
			if got := tc.r.aiClient(ai.Config{}); got != nil {
				t.Fatalf("aiClient = %v, want nil", got)
			}
			if got := tc.r.fleet(); got != nil {
				t.Fatalf("fleet = %#v, want nil", got)
			}
			if got := tc.r.lang(ctx); got != i18n.En {
				t.Fatalf("lang = %q, want %q", got, i18n.En)
			}
			if tools := tc.r.Tools(ctx, "m1", "s1"); tools != nil {
				t.Fatalf("Tools = %v, want nil", tools)
			}
			if _, err := tc.r.Call(ctx, "m1", "s1", args(t, "draft", "")); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Call err = %v, want ErrUnavailable", err)
			}
		})
	}
}

func TestSingleUnwiredGateFailsClosedWithZeroModelRequests(t *testing.T) {
	ctx := t.Context()
	m := newModel(t)
	h := newHost(m.srv.URL)
	resolve := func(context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
		return h.binding, h.cfg, "fp", nil
	}
	client := func(cfg ai.Config) *ai.Client { return ai.New(cfg) }
	alwaysOn := func(context.Context) bool { return true }
	alwaysScope := func(context.Context, string, string) bool { return true }

	cases := []struct {
		name         string
		gates        Option
		wantToolsLen int
	}{
		{
			name:         "spaceReviewOn unwired",
			gates:        WithGates(nil, alwaysScope, alwaysScope),
			wantToolsLen: 0,
		},
		{
			name:         "isolatedSpace unwired",
			gates:        WithGates(alwaysOn, nil, alwaysScope),
			wantToolsLen: 0,
		},
		{
			name:         "ownerTurn unwired",
			gates:        WithGates(alwaysOn, alwaysScope, nil),
			wantToolsLen: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := New(nil, tc.gates, WithModel(resolve, client, nil))
			if got := len(r.Tools(ctx, "m1", "gate-"+tc.name)); got != tc.wantToolsLen {
				t.Fatalf("len(Tools) = %d, want %d", got, tc.wantToolsLen)
			}
			if _, err := r.Call(ctx, "m1", "gate-"+tc.name, args(t, "secret draft", "")); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Call err = %v, want ErrUnavailable", err)
			}
		})
	}
	if m.count() != 0 {
		t.Fatalf("model requests = %d, want 0", m.count())
	}
}

func TestUnwiredModelCallbacksFailClosedWithoutPanic(t *testing.T) {
	ctx := t.Context()
	m := newModel(t)
	h := newHost(m.srv.URL)
	allGates := WithGates(
		func(context.Context) bool { return true },
		func(context.Context, string, string) bool { return true },
		func(context.Context, string, string) bool { return true },
	)
	resolve := func(context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
		return h.binding, h.cfg, "fp", nil
	}

	t.Run("resolveReviewPlan unwired", func(t *testing.T) {
		r := New(nil, allGates, WithModel(nil, func(cfg ai.Config) *ai.Client { return ai.New(cfg) }, nil))
		if _, err := r.Call(ctx, "m1", "model-no-resolve", args(t, "draft", "")); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("Call err = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("aiClient unwired", func(t *testing.T) {
		r := New(nil, allGates, WithModel(resolve, nil, nil))
		if _, err := r.Call(ctx, "m1", "model-no-client", args(t, "draft", "")); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("Call err = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("aiClient returns nil", func(t *testing.T) {
		r := New(nil, allGates, WithModel(resolve, func(ai.Config) *ai.Client { return nil }, nil))
		if _, err := r.Call(ctx, "m1", "model-nil-client", args(t, "draft", "")); !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("Call err = %v, want ErrNotConfigured", err)
		}
	})

	t.Run("typed-nil fleet normalizes to nil for relay refusal", func(t *testing.T) {
		var typedFleet *fakeFleet
		relayCfg := h.cfg
		relayCfg.ViaMachine = "relay-node"
		r := New(nil, allGates, WithModel(
			func(context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
				return h.binding, relayCfg, "fp", nil
			},
			func(cfg ai.Config) *ai.Client { return ai.New(cfg) },
			func() isolatedreview.Fleet { return typedFleet },
		))
		if r.fleet() != nil {
			t.Fatal("typed-nil fleet must normalize to nil")
		}
		if _, err := r.Call(ctx, "m1", "model-typed-nil-fleet", args(t, "draft", "")); err == nil {
			t.Fatal("relay review with nil fleet must refuse without panicking")
		}
	})

	if m.count() != 0 {
		t.Fatalf("model requests = %d, want 0", m.count())
	}
}

func TestZeroReviewerWithWiredCallbacksDoesNotPanicOnNilFlight(t *testing.T) {
	m := newModel(t)
	h := newHost(m.srv.URL)
	r := &Reviewer{
		spaceReviewOnFn: func(context.Context) bool { return true },
		isolatedSpaceFn: func(context.Context, string, string) bool { return true },
		ownerTurnFn:     func(context.Context, string, string) bool { return true },
		resolveReviewPlanFn: func(context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
			return h.binding, h.cfg, "fp", nil
		},
		aiClientFn: func(cfg ai.Config) *ai.Client { return ai.New(cfg) },
	}
	if _, err := r.Call(t.Context(), "m1", "zero-flight", args(t, "draft", "")); err != nil {
		t.Fatalf("zero Reviewer with nil flight must fall back to shared inFlight: %v", err)
	}
	if m.count() != 1 {
		t.Fatalf("model requests = %d, want 1", m.count())
	}
}

func TestWiredCollaboratorsDelegateDirectly(t *testing.T) {
	ctx := t.Context()
	m := newModel(t)
	h := newHost(m.srv.URL)
	fl := &fakeFleet{
		summaries: map[string]devices.Summary{"relay-1": {ID: "relay-1"}},
		connected: []string{"relay-1"},
	}

	var (
		gotOn      int
		gotIsoM    string
		gotIsoS    string
		gotOwnerM  string
		gotOwnerS  string
		gotResolve int
		gotClient  int
		gotFleet   int
		gotLang    int
	)
	r := New(nil,
		WithGates(
			func(context.Context) bool {
				gotOn++
				return true
			},
			func(_ context.Context, machine, session string) bool {
				gotIsoM, gotIsoS = machine, session
				return true
			},
			func(_ context.Context, machine, session string) bool {
				gotOwnerM, gotOwnerS = machine, session
				return true
			},
		),
		WithModel(
			func(context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
				gotResolve++
				return h.binding, h.cfg, "fp-wired", nil
			},
			func(cfg ai.Config) *ai.Client {
				gotClient++
				return ai.New(cfg)
			},
			func() isolatedreview.Fleet {
				gotFleet++
				return fl
			},
		),
		WithLang(func(context.Context) i18n.Lang {
			gotLang++
			return i18n.Ja
		}),
	)

	if tools := r.Tools(ctx, "m-wire", "s-wire"); len(tools) != 1 || tools[0].Name != ToolName {
		t.Fatalf("Tools = %v, want %q", tools, ToolName)
	}
	if r.fleet() != fl {
		t.Fatalf("fleet() = %#v, want wired fleet", r.fleet())
	}
	if _, err := r.Call(ctx, "m-wire", "s-wire", args(t, "wired draft", "focus")); err != nil {
		t.Fatalf("Call err = %v", err)
	}
	if gotOn != 2 || gotIsoM != "m-wire" || gotIsoS != "s-wire" || gotOwnerM != "m-wire" || gotOwnerS != "s-wire" {
		t.Fatalf("gate delegation mismatch: on=%d iso=(%q,%q) owner=(%q,%q)", gotOn, gotIsoM, gotIsoS, gotOwnerM, gotOwnerS)
	}
	if gotResolve != 1 || gotClient != 1 || gotFleet != 2 || gotLang != 1 {
		t.Fatalf("model/lang delegation mismatch: resolve=%d client=%d fleet=%d lang=%d", gotResolve, gotClient, gotFleet, gotLang)
	}
	var req map[string]any
	if err := json.Unmarshal(m.body, &req); err != nil {
		t.Fatal(err)
	}
	if sys, _ := req["system"].(string); !strings.Contains(sys, i18n.Ja.Name()) {
		t.Fatalf("system prompt = %q, want wired i18n.Ja language name %q", req["system"], i18n.Ja.Name())
	}
}
