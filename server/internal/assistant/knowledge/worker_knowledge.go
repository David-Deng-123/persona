package knowledge

import "github.com/nwverse/persona/server/internal/prompts"

// WorkerKnowledgeSeen tracks the todo/worker_knowledge paragraphs already
// emitted in one worker prompt. The paragraph is identical only when its
// WorkerLookup is identical: the shared search guidance is the same, but the
// advertised kb_agent_read path is project-specific (projects/<slug>/
// agent-notes.md). A block that renders no background does not mark anything.
type WorkerKnowledgeSeen struct {
	seen map[prompts.WorkerLookup]bool
}

// NewWorkerKnowledgeSeen starts an empty tracker.
func NewWorkerKnowledgeSeen() *WorkerKnowledgeSeen {
	return &WorkerKnowledgeSeen{seen: map[prompts.WorkerLookup]bool{}}
}

// Omit reports whether lookup's paragraph was already rendered. It does not
// mark lookup; call Mark after a block that carries the paragraph is emitted.
func (s *WorkerKnowledgeSeen) Omit(lookup prompts.WorkerLookup) bool {
	return s != nil && s.seen[lookup]
}

// Mark records that a block carrying lookup's paragraph was rendered.
func (s *WorkerKnowledgeSeen) Mark(lookup prompts.WorkerLookup) {
	if s == nil {
		return
	}
	if s.seen == nil {
		s.seen = map[prompts.WorkerLookup]bool{}
	}
	s.seen[lookup] = true
}

// RenderDirectionWithKnowledgeSeen renders a todo direction block, omitting
// its worker_knowledge paragraph when an equivalent lookup was already
// rendered, and records the lookup once the block is non-empty.
func RenderDirectionWithKnowledgeSeen(d prompts.DirectionNotes, seen *WorkerKnowledgeSeen) string {
	d.OmitWorkerKnowledge = seen.Omit(d.Lookup)
	block := prompts.RenderTodoDirection(d)
	if block != "" {
		seen.Mark(d.Lookup)
	}
	return block
}
