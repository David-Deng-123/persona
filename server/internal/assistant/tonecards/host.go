package tonecards

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

var (
	errAskOwnerUnavailable = errors.New("tonecards ask-owner collaborator unavailable")
	errProposalUnavailable = errors.New("tonecards proposal collaborator unavailable")
)

// Host is what the component takes from the rest of the assistant beyond its construction-time collaborator options.
type Host interface{}

// Option configures construction-time collaborators on a Component.
type Option func(*Component)

// WithStore wires the revision store lookup (a tonecardstore.Store); nil or returning nil/typed-nil means the assistant
// has no database yet, when every place resolves to no card and nothing can be saved.
func WithStore(fn func() Sets) Option {
	return func(c *Component) { c.storeFn = fn }
}

// WithClock wires the clock callback used for cache freshness, decline backoff, and proposal expiry.
// When omitted or nil, the component falls back to time.Now().UTC().
func WithClock(now func() time.Time) Option {
	return func(c *Component) { c.nowFn = now }
}

// WithVoice wires owner/assistant naming and language callbacks used when rendering resolved tone cards:
//   - owner: the owner's name as prompts call them (nil returns "");
//   - assistantName: the name the owner gave the assistant (nil returns "");
//   - lang: the owner's language (nil or invalid falls back to assistantwire.ToneLangEN).
func WithVoice(
	owner func(context.Context) string,
	assistantName func(context.Context) string,
	lang func(context.Context) assistantwire.ToneLang,
) Option {
	return func(c *Component) {
		c.ownerFn = owner
		c.assistantNameFn = assistantName
		c.langFn = lang
	}
}

// WithProposals wires owner confirmation card and revision-change callbacks:
//   - askOwner: puts an Ask on the owner's phone as a confirmation card (omitted or nil fails closed with an error);
//   - proposal: reads where a confirmation card stands (omitted or nil fails closed with an error);
//   - changed: told the revision a commit made after the cache holds it (omitted or nil is a safe no-op).
func WithProposals(
	askOwner func(context.Context, Ask) (assistantwire.ToneApprovalID, error),
	proposal func(context.Context, assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error),
	changed func(context.Context, assistantwire.ToneRevision),
) Option {
	return func(c *Component) {
		c.askOwnerFn = askOwner
		c.proposalFn = proposal
		c.changedFn = changed
	}
}

// WithChats wires what the component reads of a place's chat (Chats). A typed-nil Chats is normalized to nil.
func WithChats(chats Chats) Option {
	return func(c *Component) {
		if isNilValue(chats) {
			chats = nil
		}
		c.chats = chats
	}
}

// SetChats gives the component what it reads of a place's chat (Chats). It returns c, so the root sets it where it
// makes the component. A nil receiver is a no-op; a typed-nil chats is normalized to nil.
func (c *Component) SetChats(chats Chats) *Component {
	if c == nil {
		return nil
	}
	if isNilValue(chats) {
		chats = nil
	}
	c.chats = chats
	return c
}

func (c *Component) store() Sets {
	if c == nil || c.storeFn == nil {
		return nil
	}
	s := c.storeFn()
	if isNilValue(s) {
		return nil
	}
	return s
}

func (c *Component) now() time.Time {
	if c == nil || c.nowFn == nil {
		return time.Now().UTC()
	}
	return c.nowFn()
}

func (c *Component) owner(ctx context.Context) string {
	if c == nil || c.ownerFn == nil {
		return ""
	}
	return c.ownerFn(ctx)
}

func (c *Component) assistantName(ctx context.Context) string {
	if c == nil || c.assistantNameFn == nil {
		return ""
	}
	return c.assistantNameFn(ctx)
}

func (c *Component) lang(ctx context.Context) assistantwire.ToneLang {
	if c == nil || c.langFn == nil {
		return assistantwire.ToneLangEN
	}
	if l := c.langFn(ctx); l.Valid() {
		return l
	}
	return assistantwire.ToneLangEN
}

func (c *Component) askOwner(ctx context.Context, ask Ask) (assistantwire.ToneApprovalID, error) {
	if c == nil || c.askOwnerFn == nil {
		return "", errAskOwnerUnavailable
	}
	return c.askOwnerFn(ctx, ask)
}

func (c *Component) proposal(ctx context.Context, id assistantwire.ToneApprovalID) (assistantwire.ToneProposalStatus, error) {
	if c == nil || c.proposalFn == nil {
		return assistantwire.ToneProposalStatus{}, errProposalUnavailable
	}
	return c.proposalFn(ctx, id)
}

func (c *Component) changed(ctx context.Context, rev assistantwire.ToneRevision) {
	if c == nil || c.changedFn == nil {
		return
	}
	c.changedFn(ctx, rev)
}

func (c *Component) chatsPort() Chats {
	if c == nil || isNilValue(c.chats) {
		return nil
	}
	return c.chats
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return rv.IsNil()
	}
	return false
}
