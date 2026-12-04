package hub

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestSessionClearRoute(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		row        proto.Session
		rpcErr     error
		status     int
		code       string
		called     bool
	}{
		{"empty", "", proto.Session{}, nil, http.StatusOK, "", true},
		{"object", "{}", proto.Session{Title: "My agent", TitleManual: true}, nil, http.StatusOK, "", true},
		{"unexpected field", `{"title":"not allowed"}`, proto.Session{}, nil, http.StatusBadRequest, "bad_request", false},
		{"busy", "{}", proto.Session{}, &rpc.Error{Code: proto.CodeClearBusy, Message: "busy"}, http.StatusConflict, proto.CodeClearBusy, true},
		{"old node", "", proto.Session{}, &rpc.Error{Message: "unknown method session.clear"}, http.StatusConflict, proto.CodeNodeOutdated, true},
		{"read only", "", proto.Session{ReadOnlyReason: "external"}, nil, http.StatusConflict, proto.CodeClearUnsupported, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHub(t)
			calls := make(chan map[string]any, 1)
			want := nodeproto.SessionClearResult{OK: true, SessionID: "fresh", PreviousSessionID: "original"}
			modelsNode(t, h, MachineConfig{ID: "box"}, func(method string, p map[string]any) (any, error) {
				if method == nodeproto.MethodSessionClear {
					calls <- p
					return want, tc.rpcErr
				}
				return nil, nil
			})
			row := tc.row
			row.SessionID = "original"
			m := h.machineByID("box")
			m.mu.Lock()
			m.sessions = []proto.Session{row}
			m.mu.Unlock()
			w := modelsRequest(h, http.MethodPost, "/api/v1/sessions/box/original/clear", tc.body)
			if w.Code != tc.status || (tc.code != "" && !strings.Contains(w.Body.String(), `"code":"`+tc.code+`"`)) {
				t.Fatalf("clear response = %d %s", w.Code, w.Body)
			}
			select {
			case got := <-calls:
				if !tc.called || got["session_id"] != "original" || (row.Title != "" && got["title"] != row.Title) {
					t.Fatalf("forwarded %v", got)
				}
			default:
				if tc.called {
					t.Fatal("session.clear was not forwarded")
				}
			}
			if w.Code == http.StatusOK {
				var got nodeproto.SessionClearResult
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got != want {
					t.Fatalf("got %+v, want %+v (decode: %v)", got, want, err)
				}
			}
		})
	}
}

func TestSessionClearFeature(t *testing.T) {
	h := newTestHub(t)
	if !slices.Contains(h.features(), "session_clear") || !slices.Contains(nodeproto.Announced, nodeproto.SessionClear) {
		t.Fatal("session_clear is missing from the Hub or Node capabilities")
	}
}
