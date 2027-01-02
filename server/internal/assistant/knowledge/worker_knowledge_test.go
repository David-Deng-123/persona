package knowledge

import (
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/prompts"
)

const workerKnowledgeMarker = "KB instructions below are for the supervisor."

// A project block that renders no background (for example one that only gets
// lessons appended by the caller) must not mark its lookup, so the next block
// still emits the shared guidance.
func TestWorkerKnowledgeSeenEmptyBackgroundDoesNotMark(t *testing.T) {
	c := newKBService(t, newFakeHub())
	st, err := kb.NewStore(c.Dir())
	if err != nil {
		t.Fatal(err)
	}
	e := &kb.Engine{Store: st, Owner: "Owner", Logf: func(string, ...any) {}}
	proj := &kb.Project{Slug: "atlas", Name: "Atlas", Kind: "long", Status: "active", OneLine: "Routing core."}
	if err := st.PutProject(proj); err != nil {
		t.Fatal(err)
	}
	seen := NewWorkerKnowledgeSeen()

	if got := c.RenderProjectBackground(nil, proj, "English", nil, true, true, false, seen); got != "" {
		t.Fatalf("nil engine must render no background:\n%s", got)
	}
	lookup := c.WorkerLookup(proj.Slug, true, true)
	if seen.Omit(lookup) {
		t.Fatal("an empty background block must not mark the worker_knowledge lookup")
	}

	rendered := c.RenderProjectBackground(e, proj, "English", nil, true, true, false, seen)
	if strings.Count(rendered, workerKnowledgeMarker) != 1 {
		t.Fatalf("the next real background block must still render worker_knowledge:\n%s", rendered)
	}
}

// A direction block suppresses the paragraph only when its lookup is
// equivalent to one a rendered project block already carried; a project with
// its own agent-notes path keeps it.
func TestDirectionKnowledgeDedupUsesEquivalentLookup(t *testing.T) {
	c := newKBService(t, newFakeHub())
	st, err := kb.NewStore(c.Dir())
	if err != nil {
		t.Fatal(err)
	}
	e := &kb.Engine{Store: st, Owner: "Owner", Logf: func(string, ...any) {}}
	atlas := &kb.Project{Slug: "atlas", Name: "Atlas", Kind: "long", Status: "active", OneLine: "Routing core."}
	beacon := &kb.Project{Slug: "beacon", Name: "Beacon", Kind: "short", Status: "active", OneLine: "Separate project."}
	if err := st.PutProject(atlas); err != nil {
		t.Fatal(err)
	}
	if err := st.PutProject(beacon); err != nil {
		t.Fatal(err)
	}
	platformtest.ArchiveWriter(c.Dir())(t, "projects/beacon/agent-notes.md", "Beacon notes")

	seen := NewWorkerKnowledgeSeen()
	project := c.RenderProjectBackground(e, atlas, "English", nil, true, true, false, seen)
	if strings.Count(project, workerKnowledgeMarker) != 1 {
		t.Fatalf("project block must carry worker_knowledge:\n%s", project)
	}

	same := prompts.DirectionNotes{Lang: "en", Name: "Atlas", Notes: "Direction note.", Lookup: c.WorkerLookup(atlas.Slug, true, true)}
	direction := RenderDirectionWithKnowledgeSeen(same, seen)
	if strings.Contains(direction, workerKnowledgeMarker) {
		t.Fatalf("equivalent project and direction lookup must render the paragraph once:\n%s", direction)
	}
	if !strings.Contains(direction, "Direction note.") {
		t.Fatalf("direction body must still render:\n%s", direction)
	}

	other := prompts.DirectionNotes{Lang: "en", Name: "Beacon", Notes: "Beacon note.", Lookup: c.WorkerLookup(beacon.Slug, true, true)}
	different := RenderDirectionWithKnowledgeSeen(other, seen)
	if n := strings.Count(different, workerKnowledgeMarker); n != 1 {
		t.Fatalf("different NotePath direction must keep its own paragraph (%d):\n%s", n, different)
	}
}
