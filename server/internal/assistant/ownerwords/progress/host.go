package progress

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// errCollaboratorUnavailable is returned when a required progress host or collaborator callback is not wired.
var errCollaboratorUnavailable = errors.New("owner words progress collaborator unavailable")

// Option configures explicit construction-time collaborators on a Progress instance.
type Option func(*Progress)

// WithConversations wires conversation lifecycle and main-chat hand-off collaborators:
//   - mainConversation: the main chat's computer and id ("" for none); omitted or nil returns ("", "");
//   - startConversation: starts a run's conversation under Purpose; omitted or nil fails closed with an error;
//   - archiveConversation: archives a run's conversation when the run ends; omitted or nil fails closed with an error;
//   - handToMain: sends a sort batch to the main chat once per key; omitted or nil fails closed with an error.
func WithConversations(
	mainConversation func(ctx context.Context) (machine, conversation string),
	startConversation func(ctx context.Context, text string, source *proto.MessageSource, title string) (machine, conversation string, err error),
	archiveConversation func(ctx context.Context, machine, conversation string) (bool, error),
	handToMain func(ctx context.Context, text, key string) (machine, conversation string, err error),
) Option {
	return func(p *Progress) {
		p.mainConversationFn = mainConversation
		p.starter = conversationStarter{fn: startConversation}
		p.archiveConversationFn = archiveConversation
		p.handToMainFn = handToMain
	}
}

// conversationStarter wraps the startConversation callback so the start-path supervision guard sees begin's start call.
type conversationStarter struct {
	fn func(ctx context.Context, text string, source *proto.MessageSource, title string) (machine, conversation string, err error)
}

func (s conversationStarter) StartConversation(ctx context.Context, text string, source *proto.MessageSource, title string) (string, string, error) {
	if s.fn == nil {
		return "", "", errCollaboratorUnavailable
	}
	return s.fn(ctx, text, source, title)
}

// WithCards wires card drawing and away-threshold setting collaborators:
//   - drawCard: draws or shows card id of conversation as v; omitted or nil fails closed with an error;
//   - awaySetting: the module's stored JSON setting for the away threshold; omitted or nil returns nil.
func WithCards(
	drawCard func(ctx context.Context, machine, conversation, id string, v wire.View, show bool) error,
	awaySetting func(ctx context.Context) []byte,
) Option {
	return func(p *Progress) {
		p.drawCardFn = drawCard
		p.awaySettingFn = awaySetting
	}
}

// WithTasks wires Task Kernel completion and to-do view projection collaborators:
//   - setTaskDone: closes or reopens a task through the Task Kernel; omitted or nil fails closed with an error;
//   - taskViews: reads to-do views for ids and the main chat tray's In progress entry; omitted or nil fails closed with an error.
func WithTasks(
	setTaskDone func(ctx context.Context, id string, done bool) error,
	taskViews func(ctx context.Context, ids map[string]bool) (map[string]assistantwire.TodoSummary, *assistantwire.ConversationTrayEntry, error),
) Option {
	return func(p *Progress) {
		p.setTaskDoneFn = setTaskDone
		p.taskViewsFn = taskViews
	}
}

// isNilValue reports whether v is nil or a typed nil interface value.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

// store is the manager's database as the progress reads it; nil without one.
func (p *Progress) store() Store {
	if p == nil || isNilValue(p.host) {
		return nil
	}
	st, _ := p.host.Store().(Store)
	return st
}

func (p *Progress) hostLogf(format string, args ...any) {
	if p == nil || isNilValue(p.host) {
		return
	}
	p.host.Logf(format, args...)
}

func (p *Progress) hostRunCtx() context.Context {
	if p == nil || isNilValue(p.host) {
		return context.Background()
	}
	if ctx := p.host.RunCtx(); ctx != nil {
		return ctx
	}
	return context.Background()
}

func (p *Progress) hostLang(ctx context.Context) i18n.Lang {
	if p == nil || isNilValue(p.host) {
		return i18n.En
	}
	return p.host.Lang(ctx)
}

func (p *Progress) hostLocation(ctx context.Context) *time.Location {
	if p == nil || isNilValue(p.host) {
		return time.UTC
	}
	if loc := p.host.Location(ctx); loc != nil {
		return loc
	}
	return time.UTC
}

func (p *Progress) hostCall(ctx context.Context, device, method string, params, out any) error {
	if p == nil || isNilValue(p.host) {
		return errCollaboratorUnavailable
	}
	return p.host.Call(ctx, device, method, params, out)
}

func (p *Progress) hostSessions(ctx context.Context, machine string) ([]proto.Session, error) {
	if p == nil || isNilValue(p.host) {
		return nil, errCollaboratorUnavailable
	}
	return p.host.Sessions(ctx, machine)
}

func (p *Progress) hostPurposeModel(id string) *ai.Client {
	if p == nil || isNilValue(p.host) {
		return nil
	}
	return p.host.PurposeModel(id)
}

func (p *Progress) hostCreateTask(ctx context.Context, id, title, notes, project, origin, directionID string) error {
	if p == nil || isNilValue(p.host) {
		return errCollaboratorUnavailable
	}
	return p.host.CreateTask(ctx, id, title, notes, project, origin, directionID)
}

func (p *Progress) mainConversation(ctx context.Context) (string, string) {
	if p == nil || p.mainConversationFn == nil {
		return "", ""
	}
	return p.mainConversationFn(ctx)
}

func (p *Progress) startConversation(ctx context.Context, text string, source *proto.MessageSource, title string) (string, string, error) {
	if p == nil {
		return "", "", errCollaboratorUnavailable
	}
	return p.starter.StartConversation(ctx, text, source, title)
}

func (p *Progress) archiveConversation(ctx context.Context, machine, conversation string) (bool, error) {
	if p == nil || p.archiveConversationFn == nil {
		return false, errCollaboratorUnavailable
	}
	return p.archiveConversationFn(ctx, machine, conversation)
}

func (p *Progress) drawCardView(ctx context.Context, machine, conversation, id string, v wire.View, show bool) error {
	if p == nil || p.drawCardFn == nil {
		return errCollaboratorUnavailable
	}
	return p.drawCardFn(ctx, machine, conversation, id, v, show)
}

func (p *Progress) setTaskDone(ctx context.Context, id string, done bool) error {
	if p == nil || p.setTaskDoneFn == nil {
		return errCollaboratorUnavailable
	}
	return p.setTaskDoneFn(ctx, id, done)
}

func (p *Progress) taskViews(ctx context.Context, ids map[string]bool) (map[string]assistantwire.TodoSummary, *assistantwire.ConversationTrayEntry, error) {
	if p == nil || p.taskViewsFn == nil {
		return nil, nil, errCollaboratorUnavailable
	}
	return p.taskViewsFn(ctx, ids)
}

func (p *Progress) awaySetting(ctx context.Context) []byte {
	if p == nil || p.awaySettingFn == nil {
		return nil
	}
	return p.awaySettingFn(ctx)
}

func (p *Progress) handToMain(ctx context.Context, text, key string) (string, string, error) {
	if p == nil || p.handToMainFn == nil {
		return "", "", errCollaboratorUnavailable
	}
	return p.handToMainFn(ctx, text, key)
}
