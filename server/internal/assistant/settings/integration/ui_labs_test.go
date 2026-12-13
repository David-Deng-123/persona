package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func TestTaskDetailTabsSettings(t *testing.T) {
	store := &platformtest.MemStore{}
	hub := &visualAnswersTestHub{}
	opts := assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf}
	s := assistant.New(opts)
	const manager = "assistant"
	request := func(method, target, body string, status int, want string, changed bool) {
		t.Helper()
		before := len(hub.recordedEvents())
		w := assistantHTTPRequest(t, s, method, "/api/v1/assistant", target, "full", body)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, body, w.Code, status, w.Body)
		}
		var view map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if status == http.StatusOK && string(view["task_detail_tabs"]) != want {
			t.Fatalf("%s %s returned task_detail_tabs=%q, want %q", method, body, string(view["task_detail_tabs"]), want)
		}
		if status == http.StatusConflict && string(view["code"]) != `"configuration_conflict"` {
			t.Fatalf("unexpected conflict: %s", w.Body)
		}
		events := hub.recordedEvents()[before:]
		if slices.Contains(events, string(assistantwire.SettingsChangedEventType)) != changed {
			t.Fatalf("%s %s emitted %v, want settings change=%t", method, body, events, changed)
		}
	}

	const enable = `{"task_detail_tabs":true,"expected_ui_labs":{"task_detail_tabs":null}}`
	const disable = `{"task_detail_tabs":false,"expected_ui_labs":{"task_detail_tabs":true}}`
	const stayOff = `{"task_detail_tabs":false,"expected_ui_labs":{"task_detail_tabs":false}}`
	request(http.MethodGet, manager, "", http.StatusOK, "null", false)
	request(http.MethodPut, "", enable, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, `{"task_detail_tabs":"true"}`, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, `{"task_detail_tabs":true,"expected_ui_labs":{"task_detail_tabs":0}}`, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, stayOff, http.StatusConflict, "", false)
	request(http.MethodPut, manager, enable, http.StatusOK, "true", true)
	s = assistant.New(opts)
	request(http.MethodGet, manager, "", http.StatusOK, "true", false)
	request(http.MethodPut, manager, stayOff, http.StatusConflict, "", false)
	request(http.MethodPut, manager, disable, http.StatusOK, "false", true)
	request(http.MethodPut, manager, enable, http.StatusConflict, "", false)
	request(http.MethodPut, manager, stayOff, http.StatusOK, "false", false)
	request(http.MethodPut, manager, `{"notes":"Updated notes"}`, http.StatusOK, "false", false)
	s = assistant.New(opts)
	request(http.MethodGet, manager, "", http.StatusOK, "false", false)
}

// Existing Labs accept omitted and null expectations without a comparison.
// An explicit false must still detect a concurrent change.
func TestLegacyLabExpectations(t *testing.T) {
	store := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{Hub: &visualAnswersTestHub{}, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf})
	for _, tc := range []struct {
		body string
		want int
	}{
		{`{"readable_work_rows":true}`, http.StatusOK},
		{`{"readable_work_rows":false,"expected_readable_work_rows":false}`, http.StatusConflict},
		{`{"readable_work_rows":false,"expected_readable_work_rows":null}`, http.StatusOK},
		{`{"readable_work_rows":true,"expected_readable_work_rows":true}`, http.StatusConflict},
		{`{"readable_work_rows":true,"expected_readable_work_rows":false}`, http.StatusOK},
	} {
		w := assistantHTTPRequest(t, s, http.MethodPut, "/api/v1/assistant", "assistant", "full", tc.body)
		if w.Code != tc.want {
			t.Fatalf("PUT %s returned %d, want %d: %s", tc.body, w.Code, tc.want, w.Body)
		}
	}
}
