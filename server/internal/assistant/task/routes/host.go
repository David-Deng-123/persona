package routes

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

var errTodosUnavailableDefault = errors.New("todos unavailable")

// Host is what the write routes take from the rest of the assistant beyond their construction-time collaborators:
// the platform's base and its routes (docs/server/architecture.md "The assistant root package"). Any type that
// implements platform.Base and platform.Routes (such as the root Service) satisfies it directly.
type Host interface {
	platform.Base
	platform.Routes
}

// Option configures construction-time collaborators on a Component.
type Option func(*Component)

// Component is the Core Task's write routes on a Host. It holds no state of its own: the tasks are the to-do book's,
// read and written through the wired collaborators at each call. managerID is this Service's own manager identity (the
// default assistant id for the default manager), used by the Wave 0 module-alias target gate.
type Component struct {
	host      Host
	managerID string

	tasksKernelEnabledFn     func(context.Context) bool
	scopeTodoFn              func(http.HandlerFunc, func(http.ResponseWriter, *http.Request, string, bool) bool) http.HandlerFunc
	extensionSeesTaskFn      func(context.Context, http.ResponseWriter, string) bool
	ensureTodosLoadedFn      func(context.Context) error
	editTaskFn               func(context.Context, string, db.TodoEdit) (assistantwire.TaskWritten, error)
	taskFoundFn              func(context.Context, string) (bool, error)
	todosUnavailableFn       func() error
	writeRepositoriesErrorFn func(http.ResponseWriter, error)
}

// New is the write routes on h for the Service whose manager id is managerID, configured with optional
// construction-time collaborators. An empty id is the built-in default manager, matching Service.managerIdentity's
// fallback to the assistant id. A typed-nil Host is normalized to nil, and any omitted or nil collaborator fails closed.
func New(h Host, managerID string, opts ...Option) *Component {
	if isNilValue(h) {
		h = nil
	}
	if managerID == "" {
		managerID = assistantwire.AssistantID
	}
	c := &Component{host: h, managerID: managerID}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// WithAccessGates wires the Task Kernel and extension-visibility gates:
//   - kernelEnabled: reports the manager's Task Kernel setting (nil fails closed to false);
//   - scopeTodo: wraps fn with extension to-do scoping (nil fails closed with 503 Service Unavailable without running fn);
//   - extensionSeesTask: reports whether an extension may see task id and writes its refusal when it may not
//     (nil fails closed with 503 Service Unavailable and returns false).
func WithAccessGates(
	kernelEnabled func(context.Context) bool,
	scopeTodo func(http.HandlerFunc, func(http.ResponseWriter, *http.Request, string, bool) bool) http.HandlerFunc,
	extensionSeesTask func(context.Context, http.ResponseWriter, string) bool,
) Option {
	return func(c *Component) {
		c.tasksKernelEnabledFn = kernelEnabled
		c.scopeTodoFn = scopeTodo
		c.extensionSeesTaskFn = extensionSeesTask
	}
}

// WithTaskBook wires the to-do book load, edit, and lookup collaborators:
//   - ensureLoaded: loads the to-do book if not yet loaded (nil fails closed with a non-nil error);
//   - editTask: applies e to task id and returns the task as written (nil fails closed with a non-nil error);
//   - taskFound: reports whether task id is in the to-do book (nil fails closed with false and a non-nil error).
func WithTaskBook(
	ensureLoaded func(context.Context) error,
	editTask func(context.Context, string, db.TodoEdit) (assistantwire.TaskWritten, error),
	taskFound func(context.Context, string) (bool, error),
) Option {
	return func(c *Component) {
		c.ensureTodosLoadedFn = ensureLoaded
		c.editTaskFn = editTask
		c.taskFoundFn = taskFound
	}
}

// WithErrorHandlers wires the to-do unavailability sentinel and repository error writer:
//   - todosUnavailable: returns the root's error for an unavailable to-do book (nil or returning nil falls back
//     to a non-nil default sentinel error);
//   - writeRepositoriesError: writes an HTTP error response for a task repository problem (nil writes 503 Service Unavailable).
func WithErrorHandlers(
	todosUnavailable func() error,
	writeRepositoriesError func(http.ResponseWriter, error),
) Option {
	return func(c *Component) {
		c.todosUnavailableFn = todosUnavailable
		c.writeRepositoriesErrorFn = writeRepositoriesError
	}
}

func (c *Component) hostBase() Host {
	if c == nil || isNilValue(c.host) {
		return nil
	}
	return c.host
}

func (c *Component) hostHandle(pattern string, fn http.HandlerFunc) {
	if h := c.hostBase(); h != nil {
		h.Handle(pattern, fn)
	}
}

func (c *Component) hostLogf(format string, args ...any) {
	if h := c.hostBase(); h != nil {
		h.Logf(format, args...)
	}
}

func (c *Component) effectiveManagerID() string {
	if c == nil || c.managerID == "" {
		return assistantwire.AssistantID
	}
	return c.managerID
}

func (c *Component) tasksKernelEnabled(ctx context.Context) bool {
	if c == nil || c.tasksKernelEnabledFn == nil {
		return false
	}
	return c.tasksKernelEnabledFn(ctx)
}

func (c *Component) scopeTodo(
	fn http.HandlerFunc,
	allowed func(http.ResponseWriter, *http.Request, string, bool) bool,
) http.HandlerFunc {
	if c == nil || c.scopeTodoFn == nil {
		return func(w http.ResponseWriter, _ *http.Request) {
			if w != nil {
				apierr.Write(w, http.StatusServiceUnavailable, c.todosUnavailable())
			}
		}
	}
	return c.scopeTodoFn(fn, allowed)
}

func (c *Component) extensionSeesTask(ctx context.Context, w http.ResponseWriter, id string) bool {
	if c == nil || c.extensionSeesTaskFn == nil {
		if w != nil {
			apierr.Write(w, http.StatusServiceUnavailable, c.todosUnavailable())
		}
		return false
	}
	return c.extensionSeesTaskFn(ctx, w, id)
}

func (c *Component) ensureTodosLoaded(ctx context.Context) error {
	if c == nil || c.ensureTodosLoadedFn == nil {
		return c.todosUnavailable()
	}
	return c.ensureTodosLoadedFn(ctx)
}

func (c *Component) editTask(ctx context.Context, id string, e db.TodoEdit) (assistantwire.TaskWritten, error) {
	if c == nil || c.editTaskFn == nil {
		return assistantwire.TaskWritten{}, c.todosUnavailable()
	}
	return c.editTaskFn(ctx, id, e)
}

func (c *Component) taskFound(ctx context.Context, id string) (bool, error) {
	if c == nil || c.taskFoundFn == nil {
		return false, c.todosUnavailable()
	}
	return c.taskFoundFn(ctx, id)
}

func (c *Component) todosUnavailable() error {
	if c != nil && c.todosUnavailableFn != nil {
		if err := c.todosUnavailableFn(); err != nil {
			return err
		}
	}
	return errTodosUnavailableDefault
}

func (c *Component) writeRepositoriesError(w http.ResponseWriter, err error) {
	if c == nil || c.writeRepositoriesErrorFn == nil {
		if w != nil {
			if err == nil {
				err = c.todosUnavailable()
			}
			apierr.Write(w, http.StatusServiceUnavailable, err)
		}
		return
	}
	c.writeRepositoriesErrorFn(w, err)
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
