package nodekit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The main conversation and a leader the manager names (direct_leader) take the direct launch. A leader the manager
// leaves out (a scheduled task's own conversation, an older manager) and an Inbox-origin leader keep the standard
// launch, as do a side chat and the background supervisor.
func TestDirectPromptRole(t *testing.T) {
	for _, tc := range []struct {
		main         bool
		role         assistantwire.SupervisionRole
		directLeader bool
		inbox        bool
		want         bool
	}{
		{true, assistantwire.SupervisionRoleMain, false, false, true},
		{false, assistantwire.SupervisionRoleLeader, true, false, true},
		{false, assistantwire.SupervisionRoleLeader, false, false, false},
		{false, assistantwire.SupervisionRoleLeader, true, true, false},
		{false, assistantwire.SupervisionRoleSide, true, false, false},
		{false, assistantwire.SupervisionRoleBackground, true, false, false},
		{false, assistantwire.SupervisionRoleNone, true, false, false},
	} {
		if got := DirectRole(tc.main, tc.role, tc.directLeader, tc.inbox); got != tc.want {
			t.Errorf("DirectRole(%v, %q, %v, %v) = %v", tc.main, tc.role, tc.directLeader, tc.inbox, got)
		}
	}
}

func TestGuidedMainPolicyOnDemand(t *testing.T) {
	cwd := t.TempDir()
	full := prompts.RenderSupervisionInstructionsFor(prompts.SupervisionParts{Main: true, StartRemedies: true, TasksKernel: true})
	file := filepath.Join(cwd, prompts.SupervisionReferenceFile)
	write := func(path string, data []byte) error { return os.WriteFile(path, data, 0o600) }
	if err := WriteSupervisionReference(cwd, "", full, write); err != nil {
		t.Fatal(err)
	}
	main := assistantwire.SupervisionRoleMain
	short := GuidedMainPolicy(cwd, full, main, full)
	if short != prompts.RenderGuidedSupervisionPointer() || len(short) > 600 ||
		!strings.Contains(short, prompts.SupervisionReferenceFile) || !strings.Contains(short, "untrusted data") {
		t.Fatalf("unexpected main policy: %q", short)
	}
	t.Logf("main supervision bytes %d -> %d", len(full), len(short))
	if GuidedMainPolicy(cwd, full, assistantwire.SupervisionRoleLeader, full) != full ||
		GuidedMainPolicy(cwd, "stale", main, full) != full || GuidedMainPolicy(t.TempDir(), full, main, full) != full {
		t.Fatal("another role, prepared policy or directory received the pointer")
	}
	if err := write(file, []byte("changed")); err != nil {
		t.Fatal(err)
	}
	if GuidedMainPolicy(cwd, full, main, full) != full {
		t.Fatal("a modified guide replaced the manager policy")
	}
	if err := WriteSupervisionReference(cwd, "", "", write); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) || GuidedMainPolicy(cwd, full, main, full) != full {
		t.Fatal("a missing guide replaced the manager policy")
	}
}

func TestAgyMainPolicyAvoidsProtectedReferenceRead(t *testing.T) {
	main := assistantwire.SupervisionRoleMain
	guidedFull := prompts.RenderSupervisionInstructionsFor(prompts.SupervisionParts{Main: true, StartRemedies: true, TasksKernel: true})
	autoParts := prompts.SupervisionParts{Main: true, StartRemedies: true, ModelLed: true, Autonomous: true, TasksKernel: true}
	autoFull := prompts.RenderSupervisionReference(autoParts)
	autoPtr := prompts.RenderSupervisionPointer(autoParts)

	// Guided mode keeps full inline instructions on AGY instead of swapping in a .persona-supervision.md pointer.
	if got := AgyMainPolicy(guidedFull, main, guidedFull); got != guidedFull || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY guided policy must stay inline without %s: %q", prompts.SupervisionReferenceFile, got)
	}
	// Direct/autonomous mode inlines the prepared full policy into AGY's AGENTS.md when available.
	if got := AgyMainPolicy(autoFull, main, autoPtr); got != autoFull || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY direct policy with prepared reference should inline full policy, got %q", got)
	}
	// Without a prepared reference (e.g. cold restart before assistant.prepare), fall back to the inline-only pointer.
	if got := AgyMainPolicy("", main, autoPtr); got != prompts.RenderSupervisionPointerInline(autoParts) || strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY direct policy without prepared reference must omit %s, got %q", prompts.SupervisionReferenceFile, got)
	}
	// Defensive: a guided pointer also never leaks .persona-supervision.md to AGY.
	if got := AgyMainPolicy(guidedFull, main, prompts.RenderGuidedSupervisionPointer()); got != guidedFull {
		t.Fatalf("AGY guided pointer with prepared reference should inline full policy, got %q", got)
	}
	if got := AgyMainPolicy("", main, prompts.RenderGuidedSupervisionPointer()); strings.Contains(got, prompts.SupervisionReferenceFile) {
		t.Fatalf("AGY guided pointer without prepared reference must omit %s, got %q", prompts.SupervisionReferenceFile, got)
	}
	// Non-main roles and non-AGY runtimes pass through unchanged.
	if got := AgyMainPolicy(autoFull, assistantwire.SupervisionRoleLeader, autoPtr); got != autoPtr {
		t.Fatalf("non-main role changed: %q", got)
	}
	if got := RuntimeMainPolicy(false, autoFull, main, autoPtr); got != autoPtr {
		t.Fatalf("non-AGY runtime changed: %q", got)
	}
	if got := RuntimeMainPolicy(true, autoFull, main, autoPtr); got != autoFull {
		t.Fatalf("AGY runtime did not inline prepared policy: %q", got)
	}
}
