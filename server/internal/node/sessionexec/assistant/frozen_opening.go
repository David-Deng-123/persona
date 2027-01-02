// Frozen-opening section deduplication for the live snapshot. The opening
// system layer (fixed instructions and supervision policy) is frozen for a
// conversation and survives compaction: a full snapshot delivery (turn 1,
// post-compaction, node restart) must not repeat a section whose exact body
// the frozen layer already carries. The node root extracts the frozen opening
// from the record; this leaf only compares strings.
//
//persona:layer application
package assistant

import "strings"

// directionNotesKeyPrefixes match the live override heading in the three
// languages rendered by prompts/assistant/context.md (and context_direct.md).
var directionNotesKeyPrefixes = []string{
	"- 方向说明",
	"- Direction notes",
	"- 方向のメモ",
}

func isDirectionNotesKey(key string) bool {
	for _, prefix := range directionNotesKeyPrefixes {
		if strings.HasPrefix(key, prefix) {
			return true
		}
	}
	return false
}

// rawSectionBody returns the continuation lines of the section headed by the
// given key, with the two-space indent the context template adds removed and
// surrounding blank lines trimmed. Lines are preserved verbatim otherwise so
// the body can be compared byte-for-byte with the frozen policy block.
func rawSectionBody(snapshot, key string) string {
	lines := strings.Split(snapshot, "\n")
	var body []string
	in := false
	for _, line := range lines {
		if !in {
			if sectionKey(line) == key {
				in = true
			}
			continue
		}
		if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
			break
		}
		trimmed := strings.TrimRight(line, " \t")
		if strings.HasPrefix(trimmed, "  ") {
			trimmed = trimmed[2:]
		}
		body = append(body, trimmed)
	}
	if !in {
		return ""
	}
	return strings.TrimSpace(strings.Join(body, "\n"))
}

// frozenDirectionNotesKeys reports snapshot section keys whose rendered body
// is already the trailing block of the conversation's frozen supervision
// policy (the direction notes appended by the role policy). A changed block
// does not match and is delivered as a live override.
func frozenDirectionNotesKeys(snapshot, supervision string) map[string]bool {
	if supervision == "" {
		return nil
	}
	policy := strings.TrimRight(supervision, "\r\n")
	var covered map[string]bool
	for _, s := range snapshotSections(snapshot) {
		if !isDirectionNotesKey(s.Key) {
			continue
		}
		body := rawSectionBody(snapshot, s.Key)
		if body == "" || !strings.HasSuffix(policy, body) {
			continue
		}
		if covered == nil {
			covered = map[string]bool{}
		}
		covered[s.Key] = true
	}
	return covered
}
