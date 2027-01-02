package assistant

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/apierr"
	todobook "github.com/nwverse/persona/server/internal/assistant/task/book"
	taskview "github.com/nwverse/persona/server/internal/assistant/task/projection"
	"github.com/nwverse/persona/server/internal/assistant/task/routes"
	"github.com/nwverse/persona/server/internal/assistant/task/taskapp"
	todoview "github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/stoploss"
)

// The Core Task write routes' side of the root package (internal/assistant/task/routes): the component wired on *Service
// directly as its Host plus construction-time collaborator options; the root's names for the routes that service.go,
// bus.go and the to-do and task files of #19908's lane call; and the root's own part of the Core Task's writes and
// links, which reads and writes the to-do book under its locks: the task as written, the link routes and inbox commands
// it installs through assistant/task/taskapp, and the root's side of taskapp's Host.

var _ routes.Host = (*Service)(nil)

// taskRoutesOf is the Service's Core Task write routes (internal/assistant/task/routes). They hold no state, so each
// use makes them on the Service, a Service a test builds as a literal too, and the move adds no field; it is no
// Service method, so the move adds none either.
func taskRoutesOf(s *Service) *routes.Component {
	return routes.New(s, s.id,
		routes.WithAccessGates(
			s.tasksKernelEnabled,
			s.todoScopedWith,
			func(ctx context.Context, w http.ResponseWriter, id string) bool {
				verdict, decided, err := s.extensionTodoVerdict(ctx, id, nil, nil)
				return !taskRefusal().Refuse(w, !decided || verdict == todoHidden, verdict == todoUntold, err)
			},
		),
		routes.WithTaskBook(
			s.ensureTodosLoaded,
			func(ctx context.Context, id string, e db.TodoEdit) (assistantwire.TaskWritten, error) {
				t, err := s.editTodo(ctx, id, e)
				if err != nil {
					return assistantwire.TaskWritten{}, err
				}
				return s.taskWritten(t), nil
			},
			func(ctx context.Context, id string) (bool, error) {
				if err := s.ensureTodosLoaded(ctx); err != nil {
					return false, err
				}
				_, found, err := s.book().Detail(ctx, id)
				return found, err
			},
		),
		routes.WithErrorHandlers(
			func() error { return errTodosUnavailable },
			taskRepositoriesError,
		),
	)
}

func (s *Service) handleTodoAndTask(todo, task string, fn http.HandlerFunc) {
	taskRoutesOf(s).HandleTodoAndTask(todo, task, fn)
}

func (s *Service) handleTask(pattern string, fn http.HandlerFunc) {
	taskRoutesOf(s).HandleTask(pattern, fn)
}

func (s *Service) putTaskQuiet(w http.ResponseWriter, r *http.Request) {
	taskRoutesOf(s).PutTaskQuiet(w, r)
}

func (s *Service) ownerTaskID(w http.ResponseWriter, r *http.Request) (string, bool) {
	return taskRoutesOf(s).OwnerTaskID(w, r)
}

func taskItemRequest(r *http.Request) bool { return routes.TaskItemRequest(r) }

func writeTaskItemNotFound(w http.ResponseWriter, r *http.Request) {
	routes.WriteTaskItemNotFound(w, r)
}

func taskCapabilities() []string { return routes.Capabilities() }

func (s *Service) taskWritten(t todobook.Todo) assistantwire.TaskWritten {
	return taskview.Written(s.taskManagerID(), (&todoview.Facts{
		ID: t.ID, Title: t.Title, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt, StartError: t.StartError,
		DoneAt: t.DoneAt, ReopenedAt: t.ReopenedAt, SeenAt: t.SeenAt, CancelledAt: t.CancelledAt, Agents: projectionAgents(t.Agents),
		DueAt: t.DueAt, Priority: t.Priority, Project: t.Project, Quiet: t.Quiet, StateRevision: t.StateRevision, ExternalRun: t.ExternalRun,
	}).WithSessions(true, s.nodeSession), t.Cancelled(), t.Notes)
}

func (s *Service) writeTaskReply(w http.ResponseWriter, t todobook.Todo) {
	apierr.WriteJSON(w, assistantwire.TaskWriteReply{Task: s.taskWritten(t)})
}

// CommitInboxTask uses the same request topology lock and book publication as other task creation.
func (s *Service) CommitInboxTask(ctx context.Context, row db.TodoRow, commit func(context.Context, db.TodoRow) error) (assistantwire.TaskWritten, error) {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return assistantwire.TaskWritten{}, taskapp.ErrInboxUnavailable
	}
	if row.DirectionID != "" {
		exists, err := s.externalDirectionExists(ctx, assistantwire.ExternalTargetID(row.DirectionID))
		if err != nil {
			return assistantwire.TaskWritten{}, taskapp.ErrInboxUnavailable
		}
		if !exists {
			return assistantwire.TaskWritten{}, taskapp.ErrInvalidPlacement
		}
	}
	// Direction is resolved inside the write boundary, ahead of the single-use store transaction. The closure is not
	// retained by Book and runs the caller's transaction exactly once.
	txCommit := func(ctx context.Context, row *db.TodoRow) error {
		s.setCreatedDirection(ctx, row)
		return commit(ctx, *row)
	}
	out, err := s.book().CreateInboxTask(ctx, row, txCommit)
	if _, ok := s.book().Now(row.ID); ok {
		s.categoryAfterTodoWrite(ctx, row.ID)
	}
	if err != nil {
		return assistantwire.TaskWritten{}, err
	}
	return s.taskWritten(out), nil
}

// TaskInboxChanged invalidates the Task views and gives the durable delivery worker a turn.
func (s *Service) TaskInboxChanged(ctx context.Context, forward bool) {
	s.todosChanged(ctx)
	if forward {
		s.wakeExternalInbox()
	}
}

func (s *Service) taskLinkRoutes() {
	c := taskRoutesOf(s)
	taskapp.NewLinks(s).Register(c.HandleTask, c.OwnerTaskID, c.WriteLinkError)
	taskapp.RegisterInbox(c.HandleTask, fullRole, s)
	taskapp.RegisterStopLoss(s.handle, fullRole, func() *stoploss.Controller { return stopLossCtrl(s) }, s.observeStoreWriteErr, func(ctx context.Context, d proto.StopLossDirective, snap proto.StopLossSnapshot) (int, int) {
		return applyStopLossChange(s, ctx, d, snap)
	})
}

func (s *Service) RepositoryTaskLinks(ctx context.Context, id string) ([]assistantwire.TaskLinkRecord, error) {
	st, ok := s.store().(todoRepositoryStore)
	if !ok {
		return nil, nil
	}
	set, err := st.TodoRepositories(ctx, id)
	if err != nil {
		return nil, err
	}
	todo, _ := s.book().Now(id)
	var out []assistantwire.TaskLinkRecord
	for _, row := range set.Repositories {
		for _, link := range row.Links {
			out = append(out, repositoryTaskLinkRecord(row, link, todo))
		}
	}
	return out, nil
}

func (s *Service) listTaskLinks(ctx context.Context, id string) ([]assistantwire.TaskLinkRecord, error) {
	return taskapp.NewLinks(s).List(ctx, id)
}

func (s *Service) saveTaskLink(ctx context.Context, id string, in assistantwire.TaskLinkInput, create bool) (assistantwire.TaskLinkRecord, error) {
	return taskapp.NewLinks(s).Save(ctx, id, in, create)
}

func (s *Service) deleteTaskLink(ctx context.Context, taskID, linkID string) error {
	return taskapp.NewLinks(s).Delete(ctx, taskID, linkID)
}
