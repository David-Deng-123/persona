//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestAgentToolsRespectConversationSpace(t *testing.T) {
	s, f := newQuietService(t)
	f.setSessions("server",
		proto.Session{SessionID: "conv1", Assistant: true},
		proto.Session{SessionID: "health-chat", Cwd: "/home/me/.persona/health", Assistant: true, Space: SpaceHealth},
	)
	healthChild := proto.Session{SessionID: "folded-private", Space: SpaceHealth}
	healthChild.SetFold("agent-project", "", "", nil)
	f.setSessions("box",
		proto.Session{SessionID: "agent-project", Cwd: "/work/project", Title: "Project", Status: proto.StatusIdle},
		proto.Session{SessionID: "agent-private", Cwd: "/work/other", Space: SpaceHealth, Title: "Private", Status: proto.StatusIdle},
		proto.Session{SessionID: "agent-notes", Cwd: "/home/me/.persona/health-m-0b0b0b/notes", Title: "Notes"},
		healthChild,
	)
	f.hubCards = []proto.Interaction{{ID: "folded-card", MachineID: "box", SessionID: healthChild.SessionID,
		FoldedUnder: "agent-project", Kind: proto.IxPermission, Summary: "Private card"}}

	for _, tc := range []struct {
		caller, allowed, denied, title string
	}{
		{"conv1", "agent-project", "agent-private", "Project"},
		{"health-chat", "agent-private", "agent-project", "Private"},
	} {
		t.Run(tc.caller, func(t *testing.T) {
			tool := func(name string, args map[string]string) (string, bool) {
				t.Helper()
				raw, err := json.Marshal(args)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
				defer cancel()
				res := s.Tool(ctx, ToolCall{MachineID: "server", SessionID: tc.caller, Name: name, Arguments: raw})
				if len(res.Content) != 1 {
					t.Fatalf("%s: unexpected result %+v", name, res)
				}
				return res.Content[0].Text, res.IsError
			}
			list, failed := tool("agents_list", map[string]string{"state": "all"})
			if failed || !strings.Contains(list, tc.allowed) || strings.Contains(list, tc.denied) ||
				strings.Contains(list, "folded-card") || strings.Contains(list, "agent-notes") != (tc.caller == "health-chat") {
				t.Fatalf("unexpected agent list: %s", list)
			}

			reads, sends := itemReads(f), len(sentToAgent(f))
			for _, name := range []string{"agent_read", "agent_send"} {
				args := map[string]string{"machine": "box", "session_id": tc.denied}
				if name == "agent_send" {
					args["text"] = "Check the fixtures"
				}
				if text, failed := tool(name, args); !failed || !strings.HasPrefix(text, "no agent ") {
					t.Errorf("%s cross-space result: %q (error=%v)", name, text, failed)
				}
			}
			if itemReads(f) != reads || len(sentToAgent(f)) != sends {
				t.Fatal("a cross-space call reached the fake node")
			}

			// Both spaces have a matching Agent. Only the in-space match can resolve the prefix.
			if text, failed := tool("agent_read", map[string]string{"machine": "box", "session_id": "agent-pr"}); failed || !strings.Contains(text, tc.title) || itemReads(f) != reads+1 {
				t.Fatalf("same-space read: %q (error=%v)", text, failed)
			}
			const message = "Check the fixtures"
			if tc.caller == "health-chat" {
				answerOutbound(t, s, tc.caller, "agent_send", message, true)
			}
			if text, failed := tool("agent_send", map[string]string{"machine": "box", "session_id": tc.allowed, "text": message}); failed || !strings.HasPrefix(text, "Sent to "+tc.title) {
				t.Fatalf("same-space send: %q (error=%v)", text, failed)
			}
			if got := sentToAgent(f); len(got) != sends+1 || got[sends] != message {
				t.Fatalf("same-space send was not delivered once: %v", got)
			}
		})
	}
}

func TestExtensionConversationStartSpace(t *testing.T) {
	s, _ := newQuietService(t)
	for _, tc := range []struct {
		space string
		code  int
	}{
		{"", http.StatusOK},
		{SpaceHealth, http.StatusForbidden},
	} {
		body, err := json.Marshal(map[string]string{"space": tc.space, "prompt": "Check the fixtures"})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations", strings.NewReader(string(body)))
		r.Header.Set(RoleHeader, roleExtension)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("start in space %q: status %d, want %d: %s", tc.space, w.Code, tc.code, w.Body.String())
		}
	}
}

func TestConversationReadRuntimePrefix(t *testing.T) {
	s, f := newQuietService(t)
	const id = "agy-abcdef12-1111-2222-3333-444444444444"
	chat := proto.Session{SessionID: id, Assistant: true}
	f.setSessions("server", proto.Session{SessionID: "conv1", Assistant: true}, chat,
		proto.Session{SessionID: "agy-abcdef12-private", Assistant: true, Space: SpaceHealth})
	for _, prefix := range []string{"abcdef12", "agy-abcdef12", id} {
		got, err := runJSON(t, s, "conv1", "conversation_read", map[string]any{"id": prefix})
		if err != nil || !strings.Contains(got, id) {
			t.Fatalf("read %q: %q %v", prefix, got, err)
		}
	}
	f.setSessions("server", chat, proto.Session{SessionID: "abcdef12-another", Assistant: true})
	if _, err := runJSON(t, s, "conv1", "conversation_read", map[string]any{"id": "abcdef12"}); err == nil || !strings.Contains(err.Error(), "give more") {
		t.Fatalf("ambiguous prefix: %v", err)
	}
	if _, err := runJSON(t, s, "conv1", "conversation_read", map[string]any{"id": "abcdef1"}); err == nil {
		t.Fatal("accepted a short prefix")
	}
}

func TestAgentReadAliases(t *testing.T) {
	s, f := newQuietService(t)
	f.setSessions("box", proto.Session{SessionID: "agent-project", Title: "Project", Status: proto.StatusIdle})
	turns := 0
	f.answerNode(DeviceSessionItems, func(_ string, raw json.RawMessage) (any, error) {
		var a struct {
			Turns int `json:"turns"`
		}
		if err := json.Unmarshal(raw, &a); err != nil {
			return nil, err
		}
		turns = a.Turns
		return map[string]any{"items": []proto.Item{}}, nil
	})
	if _, err := runJSON(t, s, "conv1", "agent_read", map[string]any{"machine": "box", "id": "agent-project", "tail": 4}); err != nil || turns != 4 {
		t.Fatalf("agent_read turns=%d: %v", turns, err)
	}
	for k, v := range map[string]any{"session_id": "other", "turns": 2, "typo": true} {
		if _, err := runJSON(t, s, "conv1", "agent_read", map[string]any{"machine": "box", "id": "agent-project", "tail": 4, k: v}); err == nil || !strings.Contains(err.Error(), k) || !strings.Contains(err.Error(), "session_id*") {
			t.Fatalf("%s: %v", k, err)
		}
	}
}
