package convpins

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

func TestDirectionGetLimits(t *testing.T) {
	out := NewDirectionOverview("a", "Release", "project", "", "", nil)
	out.ProjectDirs([]string{"mac:/work/project", "mac:/home/u/.persona/health/notes"}, func(space string) bool { return space != "" })
	if len(out.Workspaces) != 1 || out.Workspaces[0] != "mac:/work/project" {
		t.Fatal(out.Workspaces)
	}
	for i := range maxDirectionTasks + 1 {
		id := fmt.Sprint(i)
		out.AddTask(id, strings.Repeat("x", 500), "working", "", "")
		out.AddSession("mac", id, "chat", "", true, "idle", "leader")
	}
	if !out.MoreTasks || len(out.Tasks) != maxDirectionTasks || len(out.Sessions) != maxDirectionTasks+1 || len(out.Tasks[0].Title) > 170 {
		t.Fatal("task cap must keep all sessions and clip titles")
	}
	calls := 0
	repos := func(_ context.Context, ids []string) (map[string][]repositorywire.TaskRepository, error) {
		if len(ids) != maxDirectionTasks {
			t.Fatal(ids)
		}
		return nil, nil
	}
	links := func(context.Context, string) ([]assistantwire.TaskLinkRecord, error) {
		calls++
		return make([]assistantwire.TaskLinkRecord, maxDirectionLinks+1), nil
	}
	if err := out.Deliveries(t.Context(), repos, links); err != nil {
		t.Fatal(err)
	}
	if calls != maxDirectionTasks || len(out.Tasks[0].Links) != maxDirectionLinks || !out.Tasks[0].MoreLinks {
		t.Fatal("delivery reads and results must be bounded")
	}
}
