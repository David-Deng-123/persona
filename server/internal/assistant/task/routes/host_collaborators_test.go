package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// TestNilCollaboratorsFailClosed verifies that nil/zero Component, nil/typed-nil Host, omitted options,
// explicit nil options, and explicit nil callbacks never panic and strictly fail closed across every
// security, scope, task-book, and error-handling boundary.
func TestNilCollaboratorsFailClosed(t *testing.T) {
	ctx := t.Context()

	var typedNilHost *platformtest.FakeBase
	if got := New(typedNilHost, ""); got.host != nil {
		t.Fatal("New(typedNilHost) did not normalize typed-nil Host to nil")
	}

	variants := []struct {
		name  string
		build func(t *testing.T) *Component
	}{
		{
			name:  "nil_component",
			build: func(*testing.T) *Component { return nil },
		},
		{
			name:  "zero_component",
			build: func(*testing.T) *Component { return &Component{} },
		},
		{
			name:  "nil_host_no_options",
			build: func(*testing.T) *Component { return New(nil, "") },
		},
		{
			name: "typed_nil_host_no_options",
			build: func(*testing.T) *Component {
				var h *platformtest.FakeBase
				return New(h, "")
			},
		},
		{
			name:  "real_host_omitted_options",
			build: func(t *testing.T) *Component { return New(platformtest.NewBase(t), assistantwire.AssistantID) },
		},
		{
			name: "real_host_explicit_nil_options",
			build: func(t *testing.T) *Component {
				return New(platformtest.NewBase(t), assistantwire.AssistantID, nil, nil)
			},
		},
		{
			name: "real_host_explicit_nil_callbacks",
			build: func(t *testing.T) *Component {
				return New(platformtest.NewBase(t), assistantwire.AssistantID,
					WithAccessGates(nil, nil, nil),
					WithTaskBook(nil, nil, nil),
					WithErrorHandlers(nil, nil),
				)
			},
		},
		{
			name: "real_host_nil_returning_todos_unavailable",
			build: func(t *testing.T) *Component {
				return New(platformtest.NewBase(t), assistantwire.AssistantID,
					WithErrorHandlers(func() error { return nil }, nil),
				)
			},
		},
	}

	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			c := tc.build(t)

			// 1. TasksKernelEnabled must fail closed to false.
			if c.tasksKernelEnabled(ctx) {
				t.Fatal("tasksKernelEnabled() = true, want false")
			}

			// 2. ScopeTodo must refuse to execute fn and write 503 Service Unavailable.
			ran := false
			scoped := c.scopeTodo(func(http.ResponseWriter, *http.Request) { ran = true }, func(http.ResponseWriter, *http.Request, string, bool) bool { return true })
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1/quiet", nil)
			scoped(rec, req)
			if ran {
				t.Fatal("unwired scopeTodo executed wrapped handler")
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("unwired scopeTodo status = %d, want 503", rec.Code)
			}

			// 3. ExtensionSeesTask must write 503 Service Unavailable and return false.
			rec = httptest.NewRecorder()
			if c.extensionSeesTask(ctx, rec, "task-1") {
				t.Fatal("unwired extensionSeesTask returned true, want false")
			}
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("unwired extensionSeesTask status = %d, want 503", rec.Code)
			}

			// 4. TodosUnavailable must always return a non-nil sentinel error.
			unavail := c.todosUnavailable()
			if unavail == nil {
				t.Fatal("todosUnavailable() = nil, want non-nil sentinel")
			}

			// 5. EnsureTodosLoaded, EditTask, and TaskFound must fail closed with non-nil errors.
			if err := c.ensureTodosLoaded(ctx); err == nil {
				t.Fatal("ensureTodosLoaded() = nil, want non-nil error")
			}
			quiet := true
			if _, err := c.editTask(ctx, "task-1", db.TodoEdit{Quiet: &quiet}); err == nil {
				t.Fatal("editTask() err = nil, want non-nil error")
			}
			if found, err := c.taskFound(ctx, "task-1"); found || err == nil {
				t.Fatalf("taskFound() = (%t, %v), want (false, non-nil)", found, err)
			}

			// 6. WriteRepositoriesError must write an error response (never silent 200).
			rec = httptest.NewRecorder()
			c.writeRepositoriesError(rec, repository.Problem("unknown_repository"))
			if rec.Code < 400 {
				t.Fatalf("unwired writeRepositoriesError status = %d, want >= 400", rec.Code)
			}

			// 7. Route registration helpers must never panic even on nil/typed-nil Host.
			noop := func(http.ResponseWriter, *http.Request) {}
			c.HandleTodoAndTask("PUT /api/v1/todos/{id}/quiet", assistantwire.RouteTaskQuiet, noop)
			c.HandleTask("GET /api/v1/tasks/sample", noop)
			c.HandleWave0S1("POST /api/v1/todos/accept-verifications", noop)
			c.HandleWave0Thread(assistantwire.RouteTodoThreadPut, noop)
			c.HandleWorkspaceWave0("GET /api/v1/todos/places", noop)

			// 8. Exported HTTP handlers fail closed cleanly without panicking.
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1/quiet", strings.NewReader(`{"quiet":true}`))
			req.Header.Set(assistantwire.RoleHeader, "full")
			req.SetPathValue("id", "task-1")
			c.PutTaskQuiet(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("PutTaskQuiet unwired status = %d, want 503", rec.Code)
			}

			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks/task-1/links", nil)
			req.Header.Set(assistantwire.RoleHeader, "full")
			req.SetPathValue("id", "task-1")
			if id, ok := c.OwnerTaskID(rec, req); ok || id != "" || rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("OwnerTaskID unwired = (%q, %t, %d), want (\"\", false, 503)", id, ok, rec.Code)
			}

			rec = httptest.NewRecorder()
			c.WriteLinkError(rec, repository.Problem("unknown_repository"))
			if rec.Code < 400 {
				t.Fatalf("WriteLinkError(repository.Problem) unwired status = %d, want >= 400", rec.Code)
			}

			rec = httptest.NewRecorder()
			c.WriteLinkError(rec, taskapp.ErrInboxUnavailable)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("WriteLinkError(ErrInboxUnavailable) unwired status = %d, want 503", rec.Code)
			}

			// 9. ResultHandler fails closed and tolerates nil Host.Logf and nil callbacks.
			rec = httptest.NewRecorder()
			req = httptest.NewRequest(http.MethodPost, "/api/v1/tasks/task-1/send-result", strings.NewReader(`{"result_id":"r1"}`))
			req.Header.Set(assistantwire.RoleHeader, "full")
			req.SetPathValue("id", "task-1")
			c.ResultHandler(
				func(ctx context.Context, _ string) (context.Context, func(), bool) { return ctx, func() {}, true },
				func(context.Context, string, assistantwire.TaskResultID) (*assistantwire.TaskResultReport, error) {
					return nil, errors.New("boom")
				},
			)(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("ResultHandler unwired status = %d, want 503", rec.Code)
			}

			// 10. hostLogf on nil/typed-nil Host must not panic.
			c.hostLogf("probe %s", "safe")
		})
	}
}

// TestUnwiredHandleTaskGatesFailClosedEndToEnd verifies that HandleTask installed with omitted options
// refuses requests at the kernel gate (409) and, when only kernelEnabled is true, refuses item routes
// at the unwired ScopeTodo gate (503) and ExtensionSeesTask gate (503) without ever running the handler.
func TestUnwiredHandleTaskGatesFailClosedEndToEnd(t *testing.T) {
	t.Run("unwired_kernel_blocks_with_409", func(t *testing.T) {
		base := platformtest.NewBase(t)
		c := New(base, assistantwire.AssistantID)
		ran := false
		c.HandleTask(assistantwire.RouteTaskQuiet, func(http.ResponseWriter, *http.Request) { ran = true })

		fn := base.Route(assistantwire.RouteTaskQuiet)
		if fn == nil {
			t.Fatal("route not registered")
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1/quiet", nil)
		fn(rec, req)
		if ran {
			t.Fatal("handler executed when kernelEnabled was unwired")
		}
		if rec.Code != http.StatusConflict || codeOf(t, rec) != assistantwire.CodeTaskContractsUnavailable {
			t.Fatalf("got %d %s, want 409 %s", rec.Code, rec.Body, assistantwire.CodeTaskContractsUnavailable)
		}
	})

	t.Run("unwired_scope_todo_blocks_with_503", func(t *testing.T) {
		base := platformtest.NewBase(t)
		c := New(base, assistantwire.AssistantID,
			WithAccessGates(func(context.Context) bool { return true }, nil, nil),
		)
		ran := false
		c.HandleTask(assistantwire.RouteTaskQuiet, func(http.ResponseWriter, *http.Request) { ran = true })

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1/quiet", nil)
		req.Header.Set(assistantwire.RoleHeader, "extension")
		base.Route(assistantwire.RouteTaskQuiet)(rec, req)
		if ran {
			t.Fatal("handler executed when scopeTodo was unwired")
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want 503", rec.Code, rec.Body)
		}
	})

	t.Run("unwired_extension_sees_task_blocks_with_503", func(t *testing.T) {
		base := platformtest.NewBase(t)
		scopeCalled := false
		c := New(base, assistantwire.AssistantID,
			WithAccessGates(
				func(context.Context) bool { return true },
				func(fn http.HandlerFunc, allowed func(http.ResponseWriter, *http.Request, string, bool) bool) http.HandlerFunc {
					return func(w http.ResponseWriter, r *http.Request) {
						scopeCalled = true
						if !allowed(w, r, "task-1", true) {
							return
						}
						fn(w, r)
					}
				},
				nil,
			),
		)
		ran := false
		c.HandleTask(assistantwire.RouteTaskQuiet, func(http.ResponseWriter, *http.Request) { ran = true })

		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-1/quiet", nil)
		req.Header.Set(assistantwire.RoleHeader, "extension")
		base.Route(assistantwire.RouteTaskQuiet)(rec, req)
		if !scopeCalled {
			t.Fatal("expected wired scopeTodo to run")
		}
		if ran {
			t.Fatal("handler executed when extensionSeesTask was unwired")
		}
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("got %d %s, want 503", rec.Code, rec.Body)
		}
	})
}

// TestTypedNilHostSafeEvenWithWiredCollaborators verifies that ResultHandler logging and route registration
// do not panic when Host is a typed-nil pointer while collaborators are wired.
func TestTypedNilHostSafeEvenWithWiredCollaborators(t *testing.T) {
	var typedNilHost *platformtest.FakeBase
	c := New(typedNilHost, assistantwire.AssistantID,
		WithTaskBook(func(context.Context) error { return nil }, nil, nil),
		WithErrorHandlers(func() error { return errors.New("custom unavailable") }, nil),
	)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/task-1/send-result", strings.NewReader(`{"result_id":"r1"}`))
	req.Header.Set(assistantwire.RoleHeader, "full")
	req.SetPathValue("id", "task-1")
	c.ResultHandler(
		func(ctx context.Context, _ string) (context.Context, func(), bool) { return ctx, func() {}, true },
		func(context.Context, string, assistantwire.TaskResultID) (*assistantwire.TaskResultReport, error) {
			return nil, errors.New("transient release failure")
		},
	)(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("ResultHandler status = %d, want 503", rec.Code)
	}
}

// TestWiredCollaboratorsDelegateDirectly verifies that all 8 collaborators wired via options receive the
// exact arguments and return their exact values across access gates, task-book writes/lookups, and error handlers.
func TestWiredCollaboratorsDelegateDirectly(t *testing.T) {
	base := platformtest.NewBase(t)
	customUnavail := errors.New("custom todos unavailable")

	var (
		gotKernelCalls int
		gotScopeCalls  int
		gotSeesID      string
		gotLoadCalls   int
		gotEditID      string
		gotEditQuiet   bool
		gotFoundID     string
		gotRepoErr     error
	)

	c := New(base, assistantwire.AssistantID,
		WithAccessGates(
			func(context.Context) bool {
				gotKernelCalls++
				return true
			},
			func(fn http.HandlerFunc, allowed func(http.ResponseWriter, *http.Request, string, bool) bool) http.HandlerFunc {
				return func(w http.ResponseWriter, r *http.Request) {
					gotScopeCalls++
					if !allowed(w, r, r.PathValue("id"), true) {
						return
					}
					fn(w, r)
				}
			},
			func(_ context.Context, _ http.ResponseWriter, id string) bool {
				gotSeesID = id
				return true
			},
		),
		WithTaskBook(
			func(context.Context) error {
				gotLoadCalls++
				return nil
			},
			func(_ context.Context, id string, e db.TodoEdit) (assistantwire.TaskWritten, error) {
				gotEditID = id
				gotEditQuiet = e.Quiet != nil && *e.Quiet
				return assistantwire.TaskWritten{ID: assistantwire.TaskID(id), Title: "Wired Task", Quiet: gotEditQuiet}, nil
			},
			func(_ context.Context, id string) (bool, error) {
				gotFoundID = id
				return id == "task-42", nil
			},
		),
		WithErrorHandlers(
			func() error { return customUnavail },
			func(w http.ResponseWriter, err error) {
				gotRepoErr = err
				w.WriteHeader(http.StatusFailedDependency)
			},
		),
	)

	// 1. Access gates + PutTaskQuiet (EnsureTodosLoaded + EditTask).
	c.HandleTask(assistantwire.RouteTaskQuiet, c.PutTaskQuiet)
	mux := http.NewServeMux()
	mux.HandleFunc(assistantwire.RouteTaskQuiet, base.Route(assistantwire.RouteTaskQuiet))
	req := httptest.NewRequest(http.MethodPut, "/api/v1/tasks/task-42/quiet", strings.NewReader(`{"quiet":true}`))
	req.Header.Set(assistantwire.RoleHeader, "full")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PutTaskQuiet status = %d %s, want 200", rec.Code, rec.Body)
	}
	var reply assistantwire.TaskWriteReply
	if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply.Task.ID != "task-42" || !reply.Task.Quiet {
		t.Fatalf("PutTaskQuiet reply = %s (%v)", rec.Body, err)
	}
	if gotKernelCalls != 1 || gotScopeCalls != 1 || gotSeesID != "task-42" || gotLoadCalls != 1 || gotEditID != "task-42" || !gotEditQuiet {
		t.Fatalf("unexpected delegations: kernel=%d scope=%d sees=%q load=%d edit=(%q,%t)",
			gotKernelCalls, gotScopeCalls, gotSeesID, gotLoadCalls, gotEditID, gotEditQuiet)
	}

	// 2. TaskFound via OwnerTaskID.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/tasks/task-42/links", nil)
	req.Header.Set(assistantwire.RoleHeader, "full")
	req.SetPathValue("id", "task-42")
	rec = httptest.NewRecorder()
	if id, ok := c.OwnerTaskID(rec, req); !ok || id != "task-42" || gotFoundID != "task-42" {
		t.Fatalf("OwnerTaskID = (%q, %t), gotFoundID=%q", id, ok, gotFoundID)
	}

	// 3. TodosUnavailable via WriteLinkError.
	rec = httptest.NewRecorder()
	c.WriteLinkError(rec, customUnavail)
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), customUnavail.Error()) {
		t.Fatalf("WriteLinkError(customUnavail) = %d %s", rec.Code, rec.Body)
	}

	// 4. WriteRepositoriesError via WriteLinkError.
	repoProblem := repository.Problem("bad_repo")
	rec = httptest.NewRecorder()
	c.WriteLinkError(rec, repoProblem)
	if rec.Code != http.StatusFailedDependency || !errors.Is(gotRepoErr, repoProblem) {
		t.Fatalf("WriteLinkError(repoProblem) = %d, gotRepoErr=%v", rec.Code, gotRepoErr)
	}
}
