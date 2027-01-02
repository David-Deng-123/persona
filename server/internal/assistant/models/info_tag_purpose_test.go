package models

import (
	"context"
	"net/http"
	"testing"
)

// info.tag can be isolated from inbox.triage when its short classification calls fail on a model that remains
// healthy for the primary sorter. With nothing saved it still follows inbox.triage, so existing installations do
// not change behavior on upgrade.
func TestInfoTagCanBeSetApartFromTriage(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	putLaunchers(t, s, apiProviderL1(t, s, "fast", "messages"), apiProviderL1(t, s, "tag", "messages"))
	if w := modelRequest(s, http.MethodPatch, "inbox.triage", `{"revision":0,"provider":"launcher.fast"}`); w.Code != http.StatusOK {
		t.Fatalf("triage provider: %d %s", w.Code, w.Body.String())
	}
	provider := func(id string) string {
		t.Helper()
		b, err := s.ResolveModel(ctx, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return b.Provider
	}
	if !OwnModelRecord(PurposeInfoTag) {
		t.Fatalf("OwnModelRecord(%q) = false, want true", PurposeInfoTag)
	}
	if got := provider(PurposeInfoTag); got != "launcher.fast" {
		t.Fatalf("with nothing saved info.tag runs on %q, want triage's launcher.fast", got)
	}
	p := purposeOf(t, s, PurposeInfoTag)
	if p.CategoryID != "inbox.triage" && p.Parent != "inbox.triage" {
		t.Fatalf("info.tag is not offered as a use of its own under triage: %+v", p)
	}
	if w := modelRequest(s, http.MethodPatch, PurposeInfoTag, `{"revision":0,"provider":"launcher.tag","model":"tag-v1"}`); w.Code != http.StatusOK {
		t.Fatalf("info.tag override: %d %s", w.Code, w.Body.String())
	}
	if b, err := s.ResolveModel(ctx, PurposeInfoTag); err != nil || b.Provider != "launcher.tag" || b.Model != "tag-v1" {
		t.Fatalf("info.tag runs on %+v, want launcher.tag / tag-v1", b)
	}
	if got := provider("inbox.triage"); got != "launcher.fast" {
		t.Fatalf("inbox.triage moved with info.tag: %q", got)
	}
	if w := modelRequest(s, http.MethodPatch, PurposeInfoTag, `{"revision":1,"provider":null}`); w.Code != http.StatusOK {
		t.Fatalf("reset info.tag: %d %s", w.Code, w.Body.String())
	}
	if got := provider(PurposeInfoTag); got != "launcher.fast" {
		t.Fatalf("after reset info.tag runs on %q, want triage's launcher.fast", got)
	}
}

func TestInfoTagPurposeHasOwnRecordKey(t *testing.T) {
	if got := ModelRecordKey(PurposeInfoTag); got == "" {
		t.Fatal("info.tag has no model record key")
	}
}
