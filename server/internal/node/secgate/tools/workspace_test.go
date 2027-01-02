package tools

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node/sessionexec/assistant"
	"github.com/nwverse/persona/server/internal/node/sessionexec/record"
	"github.com/nwverse/persona/server/internal/node/sessionexec/record/recordtest"
	"github.com/nwverse/persona/server/internal/prompts"
)

func TestWorkspaceFrozenOpeningRefreshAndRevocation(t *testing.T) {
	var p Preparations
	dir := t.TempDir()
	p.Store(dir, Preparation{})
	_, frozen := record.CaptureOpening(false, record.NewOpeningInputs("Earlier opening", "", assistantwire.SupervisionRoleNone, "", ""))
	store := recordtest.New(map[string]recordtest.Row{
		"lead":    {Cwd: dir, Opening: frozen, IsLeader: true},
		"other":   {Cwd: t.TempDir(), Opening: frozen},
		"guest":   {Cwd: dir, Guest: []string{"example"}},
		"visitor": {Cwd: dir, Visitor: true},
	})
	st, _ := store.Get("lead")
	const snap = "- Example snapshot"
	p.SetWorkspace(dir, "Check coverage.", "\nRead once.")
	read := func() string { return p.WorkspaceSnapshot(st, true, snap) }
	first, seen, _ := assistant.DeliveryBlock(nil, "", read())
	if !strings.Contains(first, "Read once.") {
		t.Fatal(first)
	}
	if next, _, _ := assistant.DeliveryBlock(seen, "", read()); strings.Contains(next, "Read once.") {
		t.Fatal("unchanged update repeated")
	}
	p.SetWorkspace(dir, "Check coverage.", "")
	update, _, _ := assistant.DeliveryBlock(seen, "", read())
	if strings.Contains(update, "Read once.") || !strings.Contains(update, "Disregard removed procedures") || !strings.Contains(update, "Check coverage.") {
		t.Fatal(update)
	}
	if !st.Opening().Equal(frozen) || p.WorkspaceSnapshot(st, false, snap) != snap {
		t.Fatal("changed opening or unrequested context")
	}
	for _, id := range []string{"other", "guest", "visitor"} {
		v, _ := store.Get(id)
		if p.WorkspaceSnapshot(v, true, snap) != snap {
			t.Fatalf("leaked into %s", id)
		}
	}
}

// The workspace rules frozen into the opening's fixed instructions are not re-emitted on the first turn or after
// compaction (the opening is refreshed from the prepared file and still ends with the same rules suffix). A genuine
// rule change breaks the suffix match and the live replacement section is sent.
func TestWorkspaceSnapshotSkippedWhenFrozenInFixedInstructions(t *testing.T) {
	var p Preparations
	dir := t.TempDir()
	p.Store(dir, Preparation{})
	baseline := prompts.RenderWorkspaceRules("en", []string{"kb_search"})
	excerpts := "\n\nCheck the original before quoting."
	sections := baseline + excerpts

	openingWith := func(fixed string) *record.OpeningRecord {
		_, rec := record.CaptureOpening(false, record.NewOpeningInputs(fixed, "", assistantwire.SupervisionRoleNone, "", ""))
		return rec
	}
	frozen := openingWith("Hub instructions.\n" + sections)
	store := recordtest.New(map[string]recordtest.Row{
		"lead": {Cwd: dir, Opening: frozen},
	})
	st, _ := store.Get("lead")
	const snap = "- 现在：10:00"

	p.SetWorkspace(dir, baseline, excerpts, sections)
	if got := p.WorkspaceSnapshot(st, true, snap); got != snap {
		t.Fatalf("rules already frozen in fixed instructions were re-emitted:\n%s", got)
	}

	// Post-compaction refresh freezes the same prepared suffix: still suppressed.
	refreshed := openingWith("Hub instructions.\n" + sections)
	store2 := recordtest.New(map[string]recordtest.Row{
		"lead": {Cwd: dir, Opening: refreshed},
	})
	st2, _ := store2.Get("lead")
	if got := p.WorkspaceSnapshot(st2, true, snap); got != snap {
		t.Fatalf("post-compaction refresh re-emitted unchanged rules:\n%s", got)
	}

	// The latest prepare changed the rules; the old frozen opening no longer ends with the new suffix.
	newBaseline := prompts.RenderWorkspaceRules("en", []string{"kb_search", "mail_read"})
	newSections := newBaseline + excerpts
	p.SetWorkspace(dir, newBaseline, excerpts, newSections)
	changed := p.WorkspaceSnapshot(st, true, snap)
	if !strings.Contains(changed, "Workspace operating rules") || !strings.Contains(changed, "mail") {
		t.Fatalf("changed rules not sent as a replacement update:\n%s", changed)
	}

	// A refreshed opening carrying the new suffix suppresses it again.
	newFrozen := openingWith("Hub instructions.\n" + newSections)
	store3 := recordtest.New(map[string]recordtest.Row{
		"lead": {Cwd: dir, Opening: newFrozen},
	})
	st3, _ := store3.Get("lead")
	if got := p.WorkspaceSnapshot(st3, true, snap); got != snap {
		t.Fatalf("refreshed opening re-emitted the new rules:\n%s", got)
	}
}
