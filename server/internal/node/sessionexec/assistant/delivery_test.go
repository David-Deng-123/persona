package assistant

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestDeliveryLifecycle(t *testing.T) {
	const id = "conv"
	var seen map[string]map[string]string
	var openIndex map[string]string

	first := "- 现在：10:00\n- 在线的电脑：服务器\n"
	block, next, full := DeliveryBlock(seen[id], openIndex[id], first)
	if !full || !strings.Contains(block, "实时快照（") {
		t.Fatalf("first block must be full: full=%v block=%s", full, block)
	}
	seen, openIndex = CommitDelivery(seen, openIndex, id, next)

	second := strings.Replace(first, "10:00", "10:05", 1)
	block2, next2, full2 := DeliveryBlock(seen[id], openIndex[id], second)
	if full2 {
		t.Fatal("second block must be a delta")
	}
	if strings.Contains(block2, "在线的电脑") {
		t.Fatalf("unchanged section repeated:\n%s", block2)
	}
	seen, openIndex = CommitDelivery(seen, openIndex, id, next2)

	// Compaction forgets the section baseline but keeps the open-to-do index.
	delete(seen, id)
	block3, next3, full3 := DeliveryBlock(seen[id], openIndex[id], second)
	if !full3 {
		t.Fatal("after compaction the block is full again")
	}
	if !strings.Contains(block3, "实时快照（") {
		t.Fatalf("post-compaction block not full:\n%s", block3)
	}
	seen, openIndex = CommitDelivery(seen, openIndex, id, next3)

	var restartedSeen map[string]map[string]string
	var restartedOpenIndex map[string]string
	block4, _, full4 := DeliveryBlock(restartedSeen[id], restartedOpenIndex[id], second)
	if !full4 || !strings.Contains(block4, "实时快照（") {
		t.Fatal("a restart has no baseline and sends the full snapshot")
	}
}

func TestDeliveryOpenIndexBaselineSurvivesCompaction(t *testing.T) {
	const id = "conv"
	var seen map[string]map[string]string
	var openIndex map[string]string
	index := "- 开放待办索引（仅列 ID）：todo_1；todo_2"
	snap := "- 现在：10:00\n" + index
	_, next, _ := DeliveryBlock(seen[id], openIndex[id], snap)
	seen, openIndex = CommitDelivery(seen, openIndex, id, next)
	if openIndex[id] != index {
		t.Fatal("open index baseline not retained")
	}
	delete(seen, id)
	if _, ok := seen[id]; ok {
		t.Fatal("compaction must drop the section baseline")
	}
	if openIndex[id] == "" {
		t.Fatal("the open index comparison baseline must survive compaction")
	}

	// A later block without an index retires the retained baseline.
	_, nextWithoutIndex, _ := DeliveryBlock(nil, openIndex[id], "- 现在：10:05\n")
	_, openIndex = CommitDelivery(seen, openIndex, id, nextWithoutIndex)
	if _, ok := openIndex[id]; ok {
		t.Fatal("a committed block without an index must forget the old baseline")
	}
}

func TestDeliveryFrozenDirectionNotesNotRepeated(t *testing.T) {
	notes := prompts.DirectionNotes{Lang: "en", Name: "Weather", Notes: "Always run full CI before merge."}
	block := prompts.RenderDirectionNotes(notes)
	supervision := prompts.RenderSupervisionInstructions() + "\n\n" + block
	snapshot := "- 现在：10:00\n- Direction notes:\n" + indentForTest("  ", block) + "- Agents：需要你 1 个\n"

	// Turn 1 (full delivery): the notes are already in the frozen supervision policy.
	first, next, full := DeliveryBlockOpening(nil, "", snapshot, supervision)
	if !full || strings.Contains(first, "Always run full CI") {
		t.Fatalf("turn 1 repeated frozen direction notes:\n%s", first)
	}
	seenMap, _ := CommitDelivery(map[string]map[string]string{}, nil, "c", next)

	// Unchanged incremental turn stays deduplicated.
	second, next2, _ := DeliveryBlockOpening(seenMap["c"], "", snapshot, supervision)
	if strings.Contains(second, "Always run full CI") {
		t.Fatalf("unchanged notes repeated:\n%s", second)
	}
	seenMap, _ = CommitDelivery(seenMap, nil, "c", next2)

	// Post-compaction (seen reset) with the same frozen policy still omits them.
	afterCompact, _, full2 := DeliveryBlockOpening(nil, "", snapshot, supervision)
	if !full2 || strings.Contains(afterCompact, "Always run full CI") {
		t.Fatalf("post-compaction repeated frozen direction notes:\n%s", afterCompact)
	}

	// A genuine live edit differs from the frozen block and is delivered.
	edited := prompts.RenderDirectionNotes(prompts.DirectionNotes{Lang: "en", Name: "Weather", Notes: "Only ship after smoke test."})
	editedSnapshot := "- 现在：10:00\n- Direction notes:\n" + indentForTest("  ", edited) + "- Agents：需要你 1 个\n"
	changed, _, _ := DeliveryBlockOpening(nil, "", editedSnapshot, supervision)
	if !strings.Contains(changed, "Only ship after smoke test.") {
		t.Fatalf("edited direction notes not delivered:\n%s", changed)
	}

	// Without a frozen policy (legacy/unfrozen opening) the full snapshot carries the section as before.
	legacy, _, _ := DeliveryBlockOpening(nil, "", snapshot, "")
	if !strings.Contains(legacy, "Always run full CI") {
		t.Fatalf("legacy opening without supervision baseline lost notes:\n%s", legacy)
	}
}

func indentForTest(by, s string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		b.WriteString(by + line + "\n")
	}
	return b.String()
}

func TestSupervisionDeliveryRequiresBothReceipts(t *testing.T) {
	text := prompts.RenderSupervise(prompts.Supervise{Entries: []prompts.SuperviseEntry{{
		ID: "task", Kind: "ask", Decisions: prompts.RenderTodoDecisions(prompts.TodoDecisions{
			Language: "English", Decisions: []prompts.TodoDecision{{N: 1, Question: "Ship?", Choice: "Wait"}},
		}),
	}}})
	var empty prompts.SupervisionDecisions
	_, prefix := prompts.SupervisionDecisionDelta(text, empty)
	if prefix == empty {
		t.Fatal("missing initial decision prefix")
	}
	for _, test := range []string{"no write", "no result", "failed result", "late write", "confirmed"} {
		t.Run(test, func(t *testing.T) {
			var d SupervisionDelivery
			_, written := d.Begin(true)
			switch test {
			case "no write":
				d.Finish(true)
			case "no result":
				written(prefix)
			case "failed result":
				written(prefix)
				d.Finish(false)
			case "late write":
				d.Reset()
				d.Begin(true)
				written(prefix)
				d.Finish(true)
			case "confirmed":
				d.Finish(true)
				written(prefix)
			}
			got, _ := d.Begin(true)
			if (got == prefix) != (test == "confirmed") {
				t.Fatalf("unexpected reuse for %s", test)
			}
		})
	}
}
