package spacereview

import (
	"context"
	"reflect"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/isolatedreview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Host is the minimal marker retained for New's signature; every assistant collaborator is wired through explicit
// construction-time options so nothing hidden can ride along.
type Host interface{}

// Option configures explicit construction-time collaborators on a Reviewer.
type Option func(*Reviewer)

// WithGates wires the privacy and access gates for space-local draft review:
//   - spaceReviewOn: whether SettingKey is on (omitted or nil fails closed to false);
//   - isolatedSpace: whether (machine, session) is one of the assistant's conversations inside an isolated space
//     (omitted or nil fails closed to false);
//   - ownerTurn: whether the current turn of (machine, session) was sent by the owner themselves (omitted or nil fails
//     closed to false).
func WithGates(
	spaceReviewOn func(ctx context.Context) bool,
	isolatedSpace func(ctx context.Context, machine, session string) bool,
	ownerTurn func(ctx context.Context, machine, session string) bool,
) Option {
	return func(r *Reviewer) {
		r.spaceReviewOnFn = spaceReviewOn
		r.isolatedSpaceFn = isolatedSpace
		r.ownerTurnFn = ownerTurn
	}
}

// WithModel wires the plan-review model and relay collaborators:
//   - resolveReviewPlan: resolves the plan-review model binding and direct HTTP API config (omitted or nil fails closed
//     with ErrNotConfigured);
//   - aiClient: builds the direct HTTP API client for cfg (omitted or nil, or returning nil, fails closed with
//     ErrNotConfigured before any request);
//   - fleet: supplies the manager's fleet for trusted relay verification (omitted, nil, or returning a typed-nil Fleet
//     normalizes to nil).
func WithModel(
	resolveReviewPlan func(ctx context.Context) (assistantwire.ModelBinding, ai.Config, string, error),
	aiClient func(cfg ai.Config) *ai.Client,
	fleet func() isolatedreview.Fleet,
) Option {
	return func(r *Reviewer) {
		r.resolveReviewPlanFn = resolveReviewPlan
		r.aiClientFn = aiClient
		r.fleetFn = fleet
	}
}

// WithLang wires the assistant language reader for rendering the review system prompt (omitted or nil defaults to
// i18n.En).
func WithLang(lang func(ctx context.Context) i18n.Lang) Option {
	return func(r *Reviewer) {
		r.langFn = lang
	}
}

// New returns a Reviewer for host with optional construction-time collaborators.
// Omitted or nil collaborators fail closed without panicking.
func New(host Host, opts ...Option) *Reviewer {
	if isNilValue(host) {
		host = nil
	}
	r := &Reviewer{host: host, timeout: DefaultTimeout, flight: shared}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r
}

func (r *Reviewer) spaceReviewOn(ctx context.Context) bool {
	if r == nil || r.spaceReviewOnFn == nil {
		return false
	}
	return r.spaceReviewOnFn(ctx)
}

func (r *Reviewer) isolatedSpace(ctx context.Context, machine, session string) bool {
	if r == nil || r.isolatedSpaceFn == nil {
		return false
	}
	return r.isolatedSpaceFn(ctx, machine, session)
}

func (r *Reviewer) ownerTurn(ctx context.Context, machine, session string) bool {
	if r == nil || r.ownerTurnFn == nil {
		return false
	}
	return r.ownerTurnFn(ctx, machine, session)
}

func (r *Reviewer) resolveReviewPlan(ctx context.Context) (assistantwire.ModelBinding, ai.Config, string, error) {
	if r == nil || r.resolveReviewPlanFn == nil {
		return assistantwire.ModelBinding{}, ai.Config{}, "", ErrNotConfigured
	}
	return r.resolveReviewPlanFn(ctx)
}

func (r *Reviewer) aiClient(cfg ai.Config) *ai.Client {
	if r == nil || r.aiClientFn == nil {
		return nil
	}
	return r.aiClientFn(cfg)
}

func (r *Reviewer) fleet() isolatedreview.Fleet {
	if r == nil || r.fleetFn == nil {
		return nil
	}
	f := r.fleetFn()
	if isNilValue(f) {
		return nil
	}
	return f
}

func (r *Reviewer) lang(ctx context.Context) i18n.Lang {
	if r == nil || r.langFn == nil {
		return i18n.En
	}
	return r.langFn(ctx)
}

func (r *Reviewer) inFlight() *inFlight {
	if r == nil || r.flight == nil {
		return shared
	}
	return r.flight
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
