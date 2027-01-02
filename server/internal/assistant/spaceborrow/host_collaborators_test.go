package spaceborrow

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

type panicOnNilHost struct {
	*platformtest.FakeBase
}

func (p *panicOnNilHost) Call(ctx context.Context, device, method string, params, out any) error {
	return p.FakeBase.Call(ctx, device, method, params, out)
}

func (p *panicOnNilHost) Lang(ctx context.Context) i18n.Lang {
	return p.FakeBase.Lang(ctx)
}

// TestNilCollaboratorsFailClosed verifies that zero Borrow{}, nil/typed-nil Hosts, omitted options, explicit nil
// options, and explicit nil callbacks all fail closed across privacy and confirmation boundaries without panicking.
func TestNilCollaboratorsFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var typedNil *panicOnNilHost
	tools := []proto.Tool{{Name: tool, InputSchema: json.RawMessage(`{"type":"object"}`)}}
	rawRead := args(t, map[string]any{Arg: "health"})

	cases := []struct {
		name string
		b    Borrow
	}{
		{name: "zero Borrow", b: Borrow{}},
		{name: "nil Host omitted options", b: New(nil)},
		{name: "typed-nil Host omitted options", b: New(typedNil)},
		{name: "nil Host explicit nil option", b: New(nil, nil)},
		{name: "typed-nil Host explicit nil callbacks", b: New(typedNil, nil, WithPolicy(nil, nil, nil), WithSpaceAccess(nil, nil))},
		{name: "valid Host omitted options", b: New(platformtest.NewBase(t))},
		{name: "valid Host explicit nil option", b: New(platformtest.NewBase(t), nil)},
		{name: "valid Host explicit nil callbacks", b: New(platformtest.NewBase(t), WithPolicy(nil, nil, nil), WithSpaceAccess(nil, nil))},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.b.enabled(ctx) {
				t.Fatal("enabled() = true, want false (fail closed)")
			}
			if machine, ok := tc.b.mainCaller(ctx, "main"); machine != "" || ok {
				t.Fatalf("mainCaller() = (%q, %v), want (\"\", false)", machine, ok)
			}
			if tc.b.isolated(ctx, "health") {
				t.Fatal("isolated() = true, want false (fail closed)")
			}
			if convs := tc.b.conversations(ctx, "health"); convs != nil {
				t.Fatalf("conversations() = %v, want nil", convs)
			}
			if res, err := tc.b.ask(ctx, proto.Interaction{ID: "ix_1"}); err == nil || (res.Allow != nil && *res.Allow) {
				t.Fatalf("ask() = (%+v, %v), want non-nil error and no approval", res, err)
			}
			if tc.b.currentTime().IsZero() {
				t.Fatal("currentTime() returned zero time")
			}

			gotTools := tc.b.Args(ctx, tools)
			if string(gotTools[0].InputSchema) != `{"type":"object"}` {
				t.Fatalf("Args() exposed borrow_space when unwired: %s", gotTools[0].InputSchema)
			}

			text, handled, err := tc.b.Read(ctx, "main-unwired", rawRead)
			if handled || text != "" || err != nil {
				t.Fatalf("Read() = (%q, %v, %v), want (\"\", false, nil)", text, handled, err)
			}
		})
	}

	t.Run("nil and typed-nil Host base guards", func(t *testing.T) {
		t.Parallel()
		for _, b := range []Borrow{
			{},
			New(nil),
			New(typedNil),
		} {
			if b.host != nil {
				t.Fatalf("expected host to be normalized to nil, got %T", b.host)
			}
			if err := b.call(ctx, "mac", assistantwire.DeviceSessionItems, nil, nil); !errors.Is(err, errHostCallUnavailable) {
				t.Fatalf("call() err = %v, want errHostCallUnavailable", err)
			}
			if got := b.lang(ctx); got != i18n.Default {
				t.Fatalf("lang() = %q, want %q", got, i18n.Default)
			}
		}
	})

	t.Run("zero Borrow with open ledger refuses KBWrite safely", func(t *testing.T) {
		t.Parallel()
		const session = "main-kb-zero-borrow"
		book.add(record{id: "z1", session: session, machine: "mac", space: "health", start: 10, at: time.Now()})
		if err := (Borrow{}).KBWrite(ctx, session); !errors.Is(err, ErrKBBorrow) {
			t.Fatalf("KBWrite() = %v, want ErrKBBorrow", err)
		}
	})
}

// TestPartialUnwiredBoundariesFailClosed verifies each individual unwired privacy or confirmation boundary fails closed
// end-to-end through Read.
func TestPartialUnwiredBoundariesFailClosed(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	rawRead := args(t, map[string]any{Arg: "health"})

	newBaseWithOwnerTurn := func(t *testing.T, self string, readCount *int) *platformtest.FakeBase {
		t.Helper()
		base := platformtest.NewBase(t)
		base.SetHello(assistantwire.Hello{Locale: string(i18n.En)})
		base.HandleCalls(func(_ context.Context, _, method string, params any) (any, error) {
			if method != assistantwire.DeviceSessionItems {
				return nil, errors.New("unexpected method " + method)
			}
			*readCount++
			p := params.(map[string]any)
			id := p["session_id"].(string)
			if id == self {
				return map[string]any{"items": []proto.Item{{Seq: 40, Role: "user", Kind: proto.KindText, Text: "check health"}}}, nil
			}
			return map[string]any{"items": []proto.Item{{Seq: 1, Role: "user", Kind: proto.KindText, Text: secretWord}}}, nil
		})
		return base
	}

	t.Run("unwired MainCaller refuses silently", func(t *testing.T) {
		t.Parallel()
		var calls, asks int
		base := newBaseWithOwnerTurn(t, "main-no-caller", &calls)
		b := New(base,
			WithPolicy(
				func(context.Context) bool { return true },
				nil,
				func(context.Context, string) bool { return true },
			),
			WithSpaceAccess(
				func(context.Context, string) []proto.Session {
					return []proto.Session{{MachineID: "mac", SessionID: "health-1", Assistant: true, Space: "health"}}
				},
				func(context.Context, proto.Interaction) (proto.Resolution, error) {
					asks++
					return proto.Resolution{Allow: new(true)}, nil
				},
			),
		)
		text, handled, err := b.Read(ctx, "main-no-caller", rawRead)
		if handled || text != "" || err != nil || calls != 0 || asks != 0 {
			t.Fatalf("Read() = (%q, %v, %v) calls=%d asks=%d, want silent refusal", text, handled, err, calls, asks)
		}
	})

	t.Run("unwired Isolated refuses silently", func(t *testing.T) {
		t.Parallel()
		var calls, asks int
		base := newBaseWithOwnerTurn(t, "main-no-isolated", &calls)
		b := New(base,
			WithPolicy(
				func(context.Context) bool { return true },
				func(context.Context, string) (string, bool) { return "mac", true },
				nil,
			),
			WithSpaceAccess(
				func(context.Context, string) []proto.Session {
					return []proto.Session{{MachineID: "mac", SessionID: "health-1", Assistant: true, Space: "health"}}
				},
				func(context.Context, proto.Interaction) (proto.Resolution, error) {
					asks++
					return proto.Resolution{Allow: new(true)}, nil
				},
			),
		)
		text, handled, err := b.Read(ctx, "main-no-isolated", rawRead)
		if handled || text != "" || err != nil || calls != 0 || asks != 0 {
			t.Fatalf("Read() = (%q, %v, %v) calls=%d asks=%d, want silent refusal", text, handled, err, calls, asks)
		}
	})

	t.Run("unwired Ask returns ErrDeclined and never lists or reads private space", func(t *testing.T) {
		t.Parallel()
		var calls, listCalls int
		base := newBaseWithOwnerTurn(t, "main-no-ask", &calls)
		b := New(base,
			WithPolicy(
				func(context.Context) bool { return true },
				func(context.Context, string) (string, bool) { return "mac", true },
				func(context.Context, string) bool { return true },
			),
			WithSpaceAccess(
				func(context.Context, string) []proto.Session {
					listCalls++
					return []proto.Session{{MachineID: "mac", SessionID: "health-1", Assistant: true, Space: "health"}}
				},
				nil,
			),
		)
		text, handled, err := b.Read(ctx, "main-no-ask", rawRead)
		if !handled || !errors.Is(err, ErrDeclined) || text != "" {
			t.Fatalf("Read() = (%q, %v, %v), want handled=true ErrDeclined", text, handled, err)
		}
		if listCalls != 0 || calls != 1 {
			t.Fatalf("listCalls=%d calls=%d, want 0 lists and only the main turn read", listCalls, calls)
		}
	})

	t.Run("unwired Conversations returns ErrNotFound after approval", func(t *testing.T) {
		t.Parallel()
		var calls, asks int
		base := newBaseWithOwnerTurn(t, "main-no-convs", &calls)
		b := New(base,
			WithPolicy(
				func(context.Context) bool { return true },
				func(context.Context, string) (string, bool) { return "mac", true },
				func(context.Context, string) bool { return true },
			),
			WithSpaceAccess(
				nil,
				func(context.Context, proto.Interaction) (proto.Resolution, error) {
					asks++
					return proto.Resolution{Allow: new(true)}, nil
				},
			),
		)
		text, handled, err := b.Read(ctx, "main-no-convs", rawRead)
		if !handled || !errors.Is(err, ErrNotFound) || text != "" {
			t.Fatalf("Read() = (%q, %v, %v), want handled=true ErrNotFound", text, handled, err)
		}
		if asks != 1 || calls != 1 {
			t.Fatalf("asks=%d calls=%d, want 1 ask and only the main turn read", asks, calls)
		}
	})

	t.Run("nil Host with wired collaborators refuses silently because ownerTurn cannot read", func(t *testing.T) {
		t.Parallel()
		var asks, listCalls int
		b := New(nil,
			WithPolicy(
				func(context.Context) bool { return true },
				func(context.Context, string) (string, bool) { return "mac", true },
				func(context.Context, string) bool { return true },
			),
			WithSpaceAccess(
				func(context.Context, string) []proto.Session {
					listCalls++
					return []proto.Session{{MachineID: "mac", SessionID: "health-1", Assistant: true, Space: "health"}}
				},
				func(context.Context, proto.Interaction) (proto.Resolution, error) {
					asks++
					return proto.Resolution{Allow: new(true)}, nil
				},
			),
		)
		text, handled, err := b.Read(ctx, "main-nil-host", rawRead)
		if handled || text != "" || err != nil || asks != 0 || listCalls != 0 {
			t.Fatalf("Read() = (%q, %v, %v) asks=%d listCalls=%d, want silent refusal", text, handled, err, asks, listCalls)
		}
	})
}

// TestWiredCollaboratorsDelegateDirectly verifies that all 5 option collaborators and platform.Base Call/Lang delegate
// directly with exact arguments and results.
func TestWiredCollaboratorsDelegateDirectly(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const mainSession = "main-delegate"

	var (
		enabledCalls   int
		mainCallerSelf string
		isolatedSpace  string
		convsSpace     string
		askedCard      proto.Interaction
		calledDevices  []string
		calledSessions []string
		nowCalled      bool
		fixedTime      = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	)

	base := platformtest.NewBase(t)
	base.SetHello(assistantwire.Hello{Locale: string(i18n.Ja)})
	base.HandleCalls(func(_ context.Context, device, method string, params any) (any, error) {
		if method != assistantwire.DeviceSessionItems {
			return nil, errors.New("unexpected method " + method)
		}
		p := params.(map[string]any)
		sid := p["session_id"].(string)
		calledDevices = append(calledDevices, device)
		calledSessions = append(calledSessions, sid)
		if sid == mainSession {
			return map[string]any{"items": []proto.Item{{Seq: 7, Role: "user", Kind: proto.KindText, Text: "read health"}}}, nil
		}
		return map[string]any{"items": []proto.Item{{Seq: 1, Role: "assistant", Kind: proto.KindText, Text: secretWord}}}, nil
	})

	b := New(base,
		WithPolicy(
			func(context.Context) bool {
				enabledCalls++
				return true
			},
			func(_ context.Context, self string) (string, bool) {
				mainCallerSelf = self
				return "mac-main", true
			},
			func(_ context.Context, space string) bool {
				isolatedSpace = space
				return space == "health"
			},
		),
		WithSpaceAccess(
			func(_ context.Context, space string) []proto.Session {
				convsSpace = space
				return []proto.Session{{
					MachineID: "mac-health",
					SessionID: "health-42",
					Title:     secretTitle,
					Assistant: true,
					Space:     "health",
					UpdatedAt: fixedTime,
				}}
			},
			func(_ context.Context, ix proto.Interaction) (proto.Resolution, error) {
				askedCard = ix
				return proto.Resolution{Allow: new(true)}, nil
			},
		),
	)
	b.now = func() time.Time {
		nowCalled = true
		return fixedTime
	}

	tools := b.Args(ctx, []proto.Tool{{Name: tool, InputSchema: json.RawMessage(`{"type":"object"}`)}})
	if !strings.Contains(string(tools[0].InputSchema), `"`+Arg+`"`) {
		t.Fatalf("Args() did not expose borrow_space when enabled: %s", tools[0].InputSchema)
	}

	text, handled, err := b.Read(ctx, mainSession, args(t, map[string]any{Arg: "health", "turns": 3}))
	if !handled || err != nil {
		t.Fatalf("Read() = (%q, %v, %v), want handled=true err=nil", text, handled, err)
	}
	if !strings.Contains(text, secretWord) || !strings.Contains(text, `space="health"`) {
		t.Fatalf("Read() output missing borrowed content:\n%s", text)
	}
	if enabledCalls != 3 { // Args + initial Read check + re-check after Ask
		t.Fatalf("enabledCalls = %d, want 3", enabledCalls)
	}
	if mainCallerSelf != mainSession {
		t.Fatalf("mainCaller got self=%q, want %q", mainCallerSelf, mainSession)
	}
	if isolatedSpace != "health" {
		t.Fatalf("isolated got space=%q, want %q", isolatedSpace, "health")
	}
	if convsSpace != "health" {
		t.Fatalf("conversations got space=%q, want %q", convsSpace, "health")
	}
	if askedCard.SessionID != mainSession || askedCard.MachineID != "mac-main" || askedCard.CreatedAt != fixedTime {
		t.Fatalf("askedCard = %+v, unexpected delegation fields", askedCard)
	}
	wantSummary := i18n.T(i18n.Ja, "assistant-health.borrow_card", i18n.Args{
		"space": "health",
		"scope": i18n.T(i18n.Ja, "assistant-health.borrow_scope_recent", i18n.Args{"turns": 3}),
	})
	if askedCard.Summary != wantSummary {
		t.Fatalf("askedCard.Summary = %q, want Japanese summary %q", askedCard.Summary, wantSummary)
	}
	if !nowCalled {
		t.Fatal("custom clock was not called")
	}
	if len(calledDevices) != 2 || calledDevices[0] != "mac-main" || calledDevices[1] != "mac-health" {
		t.Fatalf("calledDevices = %v, want [mac-main mac-health]", calledDevices)
	}
	if len(calledSessions) != 2 || calledSessions[0] != mainSession || calledSessions[1] != "health-42" {
		t.Fatalf("calledSessions = %v, want [%s health-42]", calledSessions, mainSession)
	}
}
