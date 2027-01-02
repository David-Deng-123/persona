package assembly

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistant/rulebooks"
	"github.com/nwverse/persona/server/internal/assistant/tonecards"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// RulebooksPorts are the settings, supervision and node questions the managed rulebooks ask of the root beyond
// platform.Base and their construction-time collaborators. The exported alias names an unexported constructor record,
// keeping the composition API explicit without adding an exported-field record to the domain ratchet.
type RulebooksPorts = rulebooksPorts

type rulebooksPorts struct {
	NodeCall      func(ctx context.Context, machine string, method string, params any, out any) error
	Settings      func(ctx context.Context) rulebooks.SettingsSnapshot
	SaveRulebooks func(ctx context.Context, books []assistantwire.RulebookConfig) error
	SaveFactbooks func(ctx context.Context, books []assistantwire.FactbookConfig) error
	IsLeader      func(ctx context.Context, id string) bool
}

// NewRulebooks constructs the managed rulebooks component on the root's narrow ports and wired collaborators.
func NewRulebooks(base platform.Base, p RulebooksPorts, opts ...rulebooks.Option) *rulebooks.Component {
	requirePorts("NewRulebooks",
		portCheck{"Base", base != nil},
		portCheck{"NodeCall", p.NodeCall != nil},
		portCheck{"Settings", p.Settings != nil},
		portCheck{"SaveRulebooks", p.SaveRulebooks != nil},
		portCheck{"SaveFactbooks", p.SaveFactbooks != nil},
		portCheck{"IsLeader", p.IsLeader != nil},
	)
	return rulebooks.New(rulebooksHost{Base: base, rulebooksPorts: p}, opts...)
}

type rulebooksHost struct {
	platform.Base
	rulebooksPorts
}

var _ rulebooks.Host = rulebooksHost{}

func (h rulebooksHost) NodeCall(ctx context.Context, machine string, method string, params any, out any) error {
	return h.rulebooksPorts.NodeCall(ctx, machine, method, params, out)
}

func (h rulebooksHost) Settings(ctx context.Context) rulebooks.SettingsSnapshot {
	return h.rulebooksPorts.Settings(ctx)
}

func (h rulebooksHost) SaveRulebooks(ctx context.Context, books []assistantwire.RulebookConfig) error {
	return h.rulebooksPorts.SaveRulebooks(ctx, books)
}

func (h rulebooksHost) SaveFactbooks(ctx context.Context, books []assistantwire.FactbookConfig) error {
	return h.rulebooksPorts.SaveFactbooks(ctx, books)
}

func (h rulebooksHost) IsLeader(ctx context.Context, id string) bool {
	return h.rulebooksPorts.IsLeader(ctx, id)
}

// RegisterRulebooks registers the rulebook_read tool and the rulebook-view loop through the kernel.
func RegisterRulebooks(reg *seam.Registry, component *rulebooks.Component) {
	reg.Register(rulebooks.NewModule(component))
}

// TonecardsPorts are the store, owner voice and proposal questions the tone cards ask, including the chat questions
// supplied through tonecards.Chats.
type TonecardsPorts = tonecardsPorts

type tonecardsPorts struct {
	Store           func() tonecards.Sets
	Now             func() time.Time
	Owner           func(ctx context.Context) string
	AssistantName   func(ctx context.Context) string
	Lang            func(ctx context.Context) assistantwire.ToneLang
	AskOwner        func(ctx context.Context, ask tonecards.Ask) (assistantwire.ToneApprovalID, error)
	Proposal        func(ctx context.Context, id assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error)
	Changed         func(ctx context.Context, rev assistantwire.ToneRevision)
	InternalSources func(ctx context.Context) []string
	OwnerDays       func(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int
}

// NewTonecards constructs the tone cards component on the root's narrow ports, wiring its collaborators through
// construction-time options and its Chats port through a narrow adapter.
func NewTonecards(p TonecardsPorts) *tonecards.Component {
	requirePorts("NewTonecards",
		portCheck{"Store", p.Store != nil},
		portCheck{"Now", p.Now != nil},
		portCheck{"Owner", p.Owner != nil},
		portCheck{"AssistantName", p.AssistantName != nil},
		portCheck{"Lang", p.Lang != nil},
		portCheck{"AskOwner", p.AskOwner != nil},
		portCheck{"Proposal", p.Proposal != nil},
		portCheck{"Changed", p.Changed != nil},
		portCheck{"InternalSources", p.InternalSources != nil},
		portCheck{"OwnerDays", p.OwnerDays != nil},
	)
	return tonecards.New(nil,
		tonecards.WithStore(p.Store),
		tonecards.WithClock(p.Now),
		tonecards.WithVoice(p.Owner, p.AssistantName, p.Lang),
		tonecards.WithProposals(p.AskOwner, p.Proposal, p.Changed),
		tonecards.WithChats(tonecardsChats{internalSources: p.InternalSources, ownerDays: p.OwnerDays}),
	)
}

type tonecardsChats struct {
	internalSources func(ctx context.Context) []string
	ownerDays       func(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int
}

var _ tonecards.Chats = tonecardsChats{}

func (h tonecardsChats) InternalSources(ctx context.Context) []string {
	return h.internalSources(ctx)
}

func (h tonecardsChats) OwnerDays(ctx context.Context, sources []string, chat string, shape assistantwire.ToneChatShape) *int {
	return h.ownerDays(ctx, sources, chat, shape)
}
