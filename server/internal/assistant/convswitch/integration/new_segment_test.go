package integration_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestNewSegment(t *testing.T) {
	const request = `{"operation_id":"rotate","expected_epoch":1,"machine_id":"server","carry":"summary"}`
	for _, tc := range []struct {
		name, id, body, role string
		change               func(*proto.Session)
	}{
		{"summary", "lead-multi", request, "", nil},
		{"none", "lead-multi", strings.Replace(request, "summary", "none", 1), "", nil},
		{"working", "lead-multi", request, "", func(s *proto.Session) { s.Status = proto.StatusWorking }},
		{"compacting", "lead-multi", request, "", func(s *proto.Session) { s.Compaction = &proto.Compaction{State: proto.CompactionRunning} }},
		{"archived", "lead-multi", request, "", func(s *proto.Session) { s.Archived = true }},
		{"agent", "lead-multi", request, "", func(s *proto.Session) { s.Assistant = false }},
		{"main", "main-chat", request, "", nil},
		{"limited", "lead-multi", request, "answer", nil},
		{"invalid", "lead-multi", strings.Replace(request, "summary", "other", 1), "", nil},
		{"missing", "lead-multi", strings.Replace(request, `,"carry":"summary"`, "", 1), "", nil},
		{"retarget", "lead-multi", strings.Replace(request, `}`, `,"launcher":"claude"}`, 1), "", nil},
		{"stale", "lead-multi", strings.Replace(request, `epoch":1`, `epoch":2`, 1), "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, hub, store := newHandoffFixture(t, false, assistantwire.ModelBinding{})
			row := proto.Session{MachineID: "server", SessionID: tc.id, Assistant: true, Agent: "codex", Launcher: "codex", Status: proto.StatusIdle, Model: "example-model", Effort: "high"}
			if tc.change != nil {
				tc.change(&row)
			}
			hub.sessions[[2]string{"server", tc.id}] = row
			post := func(body string) *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/"+tc.id+"/new-segment", strings.NewReader(body))
				r.Header.Set(assistantwire.RoleHeader, tc.role)
				w := httptest.NewRecorder()
				s.ServeHTTP(w, r)
				return w
			}
			w := post(tc.body)
			ops := store.startedSwitches()
			if tc.name != "summary" && tc.name != "none" {
				if w.Code < 400 || len(ops) != 0 {
					t.Fatalf("unexpected rotation: %d %s %+v", w.Code, w.Body, ops)
				}
				if (tc.name == "working" || tc.name == "compacting") && !strings.Contains(w.Body.String(), assistantwire.CodeConversationBusy) {
					t.Fatalf("expected busy: %s", w.Body)
				}
				return
			}
			if w.Code != http.StatusOK || len(ops) != 1 {
				t.Fatalf("start: %d %s %+v", w.Code, w.Body, ops)
			}
			req := decodeSwitchReq(t, ops[0])
			if !req.FreshSegment || req.Carry != tc.name || req.Launcher != row.Launcher || req.Model != row.Model || req.Effort != row.Effort || req.MachineID != row.MachineID {
				t.Fatalf("lost current execution: %+v", req)
			}
			if retry := post(tc.body); retry.Code != http.StatusOK || len(store.startedSwitches()) != 1 {
				t.Fatalf("replay: %d %s", retry.Code, retry.Body)
			}
			if tc.name == "none" && post(request).Code < 400 {
				t.Fatal("operation reused with a different carry mode")
			}
		})
	}
}
