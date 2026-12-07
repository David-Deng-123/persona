package taskapp

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestAfterAttentionAndSnapshot(t *testing.T) {
	ids := []string{"merged", "pending", "failed", "cancelled"}
	states := map[string]string{"failed": "start_failed", "cancelled": "cancelled"}
	satisfied := []prompts.SupervisePrerequisite{{ID: "merged", Reason: "pr_merged"}}
	outcomes := func() []prompts.SupervisePrerequisite {
		return AfterOutcomes(ids, satisfied, func(id string) prompts.SupervisePrerequisite {
			return prompts.SupervisePrerequisite{ID: id, Reason: states[id]}
		})
	}
	if got := AfterAttentionKey(outcomes()); got != "" {
		t.Fatalf("open prerequisite produced an attention key %q", got)
	}
	states["pending"] = "done"
	if got := AfterAttentionKey(outcomes()); got != "@attention:cancelled:cancelled,failed:start_failed" {
		t.Fatalf("attention key = %q", got)
	}
	after := SnapshotAfter(outcomes(), false)
	if after.Ready || after.Cancelled != 1 || after.StartFailed != 1 {
		t.Fatalf("unexpected blocked summary: %+v", after)
	}
	entries := []prompts.SuperviseEntry{{Kind: "todo_ready", TodoReady: &prompts.SuperviseTodoReady{
		Satisfied: outcomes(), NeedsAttention: true,
	}}}
	for _, want := range []string{"failed to start", "cancelled", "decide whether to proceed"} {
		if got := prompts.RenderWorkerSupervise(entries); !strings.Contains(got, want) {
			t.Errorf("worker message does not contain %q:\n%s", want, got)
		}
	}
}

func TestSnapshotChildrenAndAfterRendering(t *testing.T) {
	children := SnapshotChildren{}.Count(true).Count(true).Count(false).RollState("waiting").RollState("working")
	if children.ParentState("not_started") != "working" {
		t.Fatalf("unexpected child rollup: %+v", children)
	}
	parent := prompts.SnapshotTask{ID: "parent"}
	children.SetSnapshotProgress(&parent)
	got := prompts.RenderSnapshot(prompts.Snapshot{Tasks: []prompts.SnapshotTask{
		parent,
		{ID: "ready", After: SnapshotAfter(nil, true)},
		{ID: "blocked", After: SnapshotAfter([]prompts.SupervisePrerequisite{{Reason: "cancelled"}, {Reason: "start_failed"}}, false)},
		{ID: "pending", After: SnapshotAfter(nil, false)},
	}})
	for _, want := range []string{"子项 2/3 已完成", "前置已就绪，待执行或收口", "前置阻塞，待处置（1 项已取消）（1 项启动失败）", "等待前置就绪"} {
		if !strings.Contains(got, want) {
			t.Errorf("snapshot does not contain %q:\n%s", want, got)
		}
	}
}

func TestTodoAfterReadyPromptRendering(t *testing.T) {
	entry := prompts.SuperviseEntry{
		ID:    "todo_dep1",
		Title: "Batch 2 task",
		Kind:  "todo_ready",
		Link:  "https://persona.example/todos/todo_dep1",
		TodoReady: &prompts.SuperviseTodoReady{
			PartOf: "todo_root1",
			Notes:  "Run migration script on box",
			Satisfied: []prompts.SupervisePrerequisite{
				{ID: "todo_pre1", Title: "Schema PR", Reason: "pr_merged", MergedPRs: []string{"https://github.com/example/app/pull/42"}},
			},
		},
	}
	got := prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{entry}})
	for _, want := range []string{
		"signal=todo_ready",
		"todo_dep1",
		"Batch 2 task",
		"https://persona.example/todos/todo_dep1",
		"todo_root1",
		"todo_pre1",
		"Schema PR",
		"PR 已合并",
		"https://github.com/example/app/pull/42",
		"Run migration script on box",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("RenderSupervise missing %q:\n%s", want, got)
		}
	}
	worker := prompts.RenderWorkerSupervise([]prompts.SuperviseEntry{entry})
	for _, want := range []string{"todo_dep1", "Batch 2 task", "todo_pre1", "https://github.com/example/app/pull/42", "Run migration script on box"} {
		if !strings.Contains(worker, want) {
			t.Errorf("RenderWorkerSupervise missing %q:\n%s", want, worker)
		}
	}
}
