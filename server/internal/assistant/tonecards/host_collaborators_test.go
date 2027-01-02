package tonecards

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/tonecardstore"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

type typedNilHost struct{}

type typedNilChats struct{}

func (*typedNilChats) InternalSources(context.Context) []string {
	panic("typed-nil Chats.InternalSources must not be called")
}

func (*typedNilChats) OwnerDays(context.Context, []string, string, assistantwire.ToneChatShape) *int {
	panic("typed-nil Chats.OwnerDays must not be called")
}

type stubSets struct {
	set assistantwire.ToneSet
}

func (s *stubSets) Current(context.Context) (assistantwire.ToneSet, error) {
	return s.set, nil
}

func (s *stubSets) At(context.Context, assistantwire.ToneRevision) (assistantwire.ToneSet, error) {
	return s.set, nil
}

func (s *stubSets) Save(_ context.Context, _ assistantwire.ToneRevision, next assistantwire.ToneSet, _, _ string, _ assistantwire.ToneApprovalID) (assistantwire.ToneSet, error) {
	s.set = next
	return next, nil
}

func (s *stubSets) SavedBy(context.Context, assistantwire.ToneApprovalID) (assistantwire.ToneRevision, error) {
	return 0, nil
}

func (s *stubSets) CardVersion(context.Context, assistantwire.ToneCardID) (assistantwire.ToneCardVersion, error) {
	return 0, nil
}

type stubChats struct {
	internalSources []string
	ownerDays       *int
	askedInternal   int
	askedDays       int
}

func (s *stubChats) InternalSources(context.Context) []string {
	s.askedInternal++
	return s.internalSources
}

func (s *stubChats) OwnerDays(context.Context, []string, string, assistantwire.ToneChatShape) *int {
	s.askedDays++
	return s.ownerDays
}

func TestNilCollaboratorsFailClosed(t *testing.T) {
	ctx := assistantwire.WithToneCaller(t.Context(), "ext.example")
	place := assistantwire.TonePlace{
		Surface:  assistantwire.ToneSurfaceMainChat,
		Audience: assistantwire.ToneAudienceOwner,
	}
	outwardPlace := assistantwire.TonePlace{
		Surface:  assistantwire.ToneSurfaceChannelReply,
		Audience: assistantwire.ToneAudienceContact,
		Channel:  "lark",
		Signals:  assistantwire.ToneSignals{Chat: assistantwire.ToneChatDirect},
	}

	var nilHostPtr *typedNilHost
	var nilStorePtr *tonecardstore.Store
	var nilChatsPtr *typedNilChats

	cases := []struct {
		name string
		comp *Component
	}{
		{name: "nil component", comp: nil},
		{name: "zero component", comp: &Component{}},
		{name: "nil host omitted options", comp: New(nil)},
		{name: "typed-nil host omitted options", comp: New(nilHostPtr)},
		{name: "explicit nil option", comp: New(nil, nil)},
		{
			name: "explicit nil callbacks",
			comp: New(
				nil,
				WithStore(nil),
				WithClock(nil),
				WithVoice(nil, nil, nil),
				WithProposals(nil, nil, nil),
				WithChats(nil),
			),
		},
		{
			name: "typed-nil sets and typed-nil chats via WithChats",
			comp: New(
				nilHostPtr,
				WithStore(func() Sets { return nilStorePtr }),
				WithChats(nilChatsPtr),
			),
		},
		{
			name: "typed-nil sets and typed-nil chats via SetChats",
			comp: New(
				nilHostPtr,
				WithStore(func() Sets { return nilStorePtr }),
			).SetChats(nilChatsPtr),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.comp.store(); got != nil {
				t.Fatalf("store() = %v, want nil", got)
			}
			if got := tc.comp.chatsPort(); got != nil {
				t.Fatalf("chatsPort() = %v, want nil", got)
			}
			before := time.Now().UTC().Add(-time.Second)
			now := tc.comp.now()
			after := time.Now().UTC().Add(time.Second)
			if now.IsZero() || now.Before(before) || now.After(after) {
				t.Fatalf("now() = %v, want non-zero UTC time near now [%v, %v]", now, before, after)
			}
			if got := tc.comp.owner(ctx); got != "" {
				t.Fatalf("owner() = %q, want empty", got)
			}
			if got := tc.comp.assistantName(ctx); got != "" {
				t.Fatalf("assistantName() = %q, want empty", got)
			}
			if got := tc.comp.lang(ctx); got != assistantwire.ToneLangEN {
				t.Fatalf("lang() = %q, want %q", got, assistantwire.ToneLangEN)
			}
			if id, err := tc.comp.askOwner(ctx, Ask{}); !errors.Is(err, errAskOwnerUnavailable) || id != "" {
				t.Fatalf("askOwner() = (%q, %v), want (\"\", %v)", id, err, errAskOwnerUnavailable)
			}
			if st, err := tc.comp.proposal(ctx, "ix_tone_proposal_1"); !errors.Is(err, errProposalUnavailable) || st != (assistantwire.ToneProposalStatus{}) {
				t.Fatalf("proposal() = (%+v, %v), want (zero, %v)", st, err, errProposalUnavailable)
			}
			// Changed and Declined must be safe no-ops without panicking.
			tc.comp.changed(ctx, 1)
			tc.comp.Declined("ext.example")
			if tc.comp == nil {
				if got := tc.comp.SetChats(nilChatsPtr); got != nil {
					t.Fatalf("nil.SetChats() = %v, want nil", got)
				}
			}

			// Public methods must fail closed cleanly with no store and no panics.
			if res := tc.comp.Resolve(ctx, place); res.Level != assistantwire.ToneLevelNone || res.Card != nil || res.Block != "" {
				t.Fatalf("Resolve(owner) = %+v, want none", res)
			}
			if res := tc.comp.Resolve(ctx, outwardPlace); res.Level != assistantwire.ToneLevelNone || res.Card != nil {
				t.Fatalf("Resolve(outward) = %+v, want none", res)
			}
			if tc.comp.HasCards(ctx) {
				t.Fatal("HasCards() = true, want false")
			}
			if rev := tc.comp.Revision(ctx); rev != 0 {
				t.Fatalf("Revision() = %d, want 0", rev)
			}
			if _, err := tc.comp.Current(ctx, 0); err == nil {
				t.Fatal("Current(0) succeeded without store")
			}
			if _, err := tc.comp.Plan(ctx, "ext.example", assistantwire.ToneProposal{
				Cards: []assistantwire.ToneCardDraft{{Name: "N", Rules: "R", Source: assistantwire.ToneCardSourceHandWritten}},
			}); err == nil {
				t.Fatal("Plan() succeeded without store")
			}
			if _, err := tc.comp.Commit(ctx, Ask{}, "ix_tone_proposal_1"); err == nil {
				t.Fatal("Commit() succeeded without store")
			}
			if rev, ok := tc.comp.Applied(ctx, "ix_tone_proposal_1"); ok || rev != 0 {
				t.Fatalf("Applied() = (%d, %v), want (0, false)", rev, ok)
			}
			if block, card := tc.comp.MentionBlock(ctx, true, "lark", "direct", "oc_1", 2); block != "" || card != (proto.ToneCardRef{}) {
				t.Fatalf("MentionBlock() = (%q, %+v), want empty", block, card)
			}
			if _, _, carries := tc.comp.SessionBlock(ctx, NewSession("s1").Known(true).Main(true)); carries {
				t.Fatal("SessionBlock() carried a card without store")
			}
			// style.proposal must fail closed with non-nil error rather than forging an approved status.
			if _, ok, err := tc.comp.Request(ctx, assistantwire.MethodStyleProposal, json.RawMessage(`{"approval_id":"ix_tone_proposal_1"}`)); !ok || err == nil {
				t.Fatalf("Request(style.proposal) = (_, %v, %v), want handled non-nil error", ok, err)
			}
			// ProposalStatus must use non-zero fallback clock so an already-expired pending proposal reports expired.
			past := time.Now().UTC().Add(-time.Minute)
			if st := tc.comp.ProposalStatus(ctx, "ix_tone_proposal_1", "pending", past); st.State != assistantwire.ToneProposalExpired {
				t.Fatalf("ProposalStatus(expired) = %+v, want expired", st)
			}
		})
	}
}

func TestUnwiredProposalsFailClosedWithStore(t *testing.T) {
	ctx := assistantwire.WithToneCaller(t.Context(), "ext.example")
	store := &stubSets{}
	c := New(nil, WithStore(func() Sets { return store }))

	// style.propose reaches Plan cleanly, then must fail closed at askOwner (never silently approving).
	_, ok, err := c.Request(ctx, assistantwire.MethodStylePropose, json.RawMessage(`{"base":0,"cards":[{"name":"Short","rules":"Be brief.","source":"hand_written","default_use":"owner"}]}`))
	if !ok || !errors.Is(err, errAskOwnerUnavailable) {
		t.Fatalf("Request(style.propose) = (_, %v, %v), want (true, %v)", ok, err, errAskOwnerUnavailable)
	}
	// style.proposal must fail closed at proposal lookup.
	_, ok, err = c.Request(ctx, assistantwire.MethodStyleProposal, json.RawMessage(`{"approval_id":"ix_tone_proposal_1"}`))
	if !ok || !errors.Is(err, errProposalUnavailable) {
		t.Fatalf("Request(style.proposal) = (_, %v, %v), want (true, %v)", ok, err, errProposalUnavailable)
	}
	// Commit with unwired Changed succeeds safely as no-op.
	ask, err := c.Plan(ctx, "ext.example", assistantwire.ToneProposal{
		Cards: []assistantwire.ToneCardDraft{{Name: "Short", Rules: "Be brief.", Source: assistantwire.ToneCardSourceHandWritten, DefaultUse: assistantwire.ToneDefaultUseOwner}},
	})
	if err != nil {
		t.Fatalf("Plan: %v", err)
	}
	saved, err := c.Commit(ctx, ask, "ix_tone_proposal_1")
	if err != nil || saved.Revision != 1 {
		t.Fatalf("Commit = (%+v, %v), want revision 1", saved, err)
	}
}

func TestWiredCollaboratorsDelegateDirectly(t *testing.T) {
	ctx := assistantwire.WithToneCaller(t.Context(), "ext.example")
	fixedNow := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	store := &stubSets{
		set: assistantwire.ToneSet{
			Revision: 1,
			Cards: []assistantwire.ToneCard{
				{
					ID:      "tc_00000000000000d1",
					Version: 1,
					Name:    "Owner",
					Rules:   "Keep replies crisp.",
					Source:  assistantwire.ToneCardSourceHandWritten,
				},
				{
					ID:      "tc_00000000000000d2",
					Version: 1,
					Name:    "Casual",
					Rules:   "CASUAL-WIRED",
					Source:  assistantwire.ToneCardSourceHandWritten,
				},
			},
			Bindings: []assistantwire.ToneBinding{
				{Audience: assistantwire.ToneAudienceOwner, Card: "tc_00000000000000d1"},
				{Setting: assistantwire.ToneSettingFamiliar, Card: "tc_00000000000000d2"},
			},
		},
	}
	days := 10
	chats := &stubChats{internalSources: []string{"lark"}, ownerDays: &days}

	var asked []Ask
	var queried []assistantwire.ToneApprovalID
	var changedRevs []assistantwire.ToneRevision
	var nowCalls int

	c := New(
		nil,
		WithStore(func() Sets { return store }),
		WithClock(func() time.Time {
			nowCalls++
			return fixedNow
		}),
		WithVoice(
			func(context.Context) string { return "Morgan" },
			func(context.Context) string { return "Kestrel" },
			func(context.Context) assistantwire.ToneLang { return assistantwire.ToneLangJA },
		),
		WithProposals(
			func(_ context.Context, ask Ask) (assistantwire.ToneApprovalID, error) {
				asked = append(asked, ask)
				return "ix_tone_proposal_wired", nil
			},
			func(_ context.Context, id assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error) {
				queried = append(queried, id)
				return assistantwire.ToneProposalStatus{
					Approval: id,
					State:    assistantwire.ToneProposalApplied,
					Revision: 2,
				}, nil
			},
			func(_ context.Context, rev assistantwire.ToneRevision) {
				changedRevs = append(changedRevs, rev)
			},
		),
		WithChats(chats),
	)

	res := c.Resolve(ctx, assistantwire.TonePlace{
		Surface:  assistantwire.ToneSurfaceMainChat,
		Audience: assistantwire.ToneAudienceOwner,
	})
	if res.Card == nil || res.AssistantName != "Kestrel" || !strings.Contains(res.Block, "Morgan") || !strings.Contains(res.Block, "Keep replies crisp.") {
		t.Fatalf("Resolve(owner) = %+v, want wired owner/assistant/card", res)
	}
	if nowCalls == 0 {
		t.Fatal("wired clock was not called")
	}

	block, ref := c.MentionBlock(ctx, true, "lark", "direct", "oc_1", 2)
	if !strings.Contains(block, "CASUAL-WIRED") || ref.ID != "tc_00000000000000d2" {
		t.Fatalf("MentionBlock = (%q, %+v), want casual card via wired Chats", block, ref)
	}
	if chats.askedInternal == 0 || chats.askedDays == 0 {
		t.Fatalf("wired Chats not called: internal=%d days=%d", chats.askedInternal, chats.askedDays)
	}

	out, ok, err := c.Request(ctx, assistantwire.MethodStylePropose, json.RawMessage(`{"base":1,"cards":[{"name":"New","rules":"Direct.","source":"hand_written"}]}`))
	if !ok || err != nil {
		t.Fatalf("Request(style.propose) = (%+v, %v, %v)", out, ok, err)
	}
	if st := out.(assistantwire.ToneProposalStatus); st.Approval != "ix_tone_proposal_wired" || st.State != assistantwire.ToneProposalPending {
		t.Fatalf("style.propose status = %+v", st)
	}
	if len(asked) != 1 || asked[0].By() != "ext.example" {
		t.Fatalf("wired askOwner got %d calls", len(asked))
	}

	saved, err := c.Commit(ctx, asked[0], "ix_tone_proposal_wired")
	if err != nil || saved.Revision != 2 || !saved.At.Equal(fixedNow) {
		t.Fatalf("Commit = (%+v, %v), want rev 2 at %v", saved, err, fixedNow)
	}
	if len(changedRevs) != 1 || changedRevs[0] != 2 {
		t.Fatalf("wired changed = %v, want [2]", changedRevs)
	}

	out, ok, err = c.Request(ctx, assistantwire.MethodStyleProposal, json.RawMessage(`{"approval_id":"ix_tone_proposal_wired"}`))
	if !ok || err != nil {
		t.Fatalf("Request(style.proposal) = (%+v, %v, %v)", out, ok, err)
	}
	if st := out.(assistantwire.ToneProposalStatus); st.State != assistantwire.ToneProposalApplied || st.Revision != 2 {
		t.Fatalf("style.proposal status = %+v", st)
	}
	if len(queried) != 1 || queried[0] != "ix_tone_proposal_wired" {
		t.Fatalf("wired proposal got %v", queried)
	}

	// Invalid lang returned by callback falls back safely to ToneLangEN.
	invalidLang := New(nil, WithVoice(nil, nil, func(context.Context) assistantwire.ToneLang { return "invalid" }))
	if got := invalidLang.lang(ctx); got != assistantwire.ToneLangEN {
		t.Fatalf("invalid lang callback = %q, want %q", got, assistantwire.ToneLangEN)
	}
}
