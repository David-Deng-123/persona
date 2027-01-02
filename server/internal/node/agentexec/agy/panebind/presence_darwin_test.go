package panebind_test

// Migrated from server/internal/node/agypresence_darwin_test.go (#41307 / #33387, W13-4D).

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/node/agentexec/agy/panebind"
	agytranscript "github.com/nwverse/persona/server/internal/node/agentexec/agy/transcript"
)

// #18988: on macOS the probe reads a terminal agy's flock through F_GETLK instead of answering unknown, so an idle
// terminal still keeps the companion off its conversation.
func TestAgyPresenceLockStateDarwin(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "presence", migPbTestID+".lock")
	if got := panebind.PresenceLockState(path); got != panebind.LockMissing {
		t.Fatalf("no file: got %d, want missing", got)
	}
	release := presenceLockFile(t, dir, migPbTestID)
	if got := panebind.PresenceLockState(path); got != panebind.LockHeld {
		t.Fatalf("flock held: got %d, want held", got)
	}
	if !panebind.HeldWith(dir, migPbTestID, agytranscript.TranscriptPath, agytranscript.FullTranscriptPath, time.Now(), panebind.PresenceLockState, nil) {
		t.Fatal("agyPresenceHeld: an idle terminal's lock must count as held")
	}
	release()
	if got := panebind.PresenceLockState(path); got != panebind.LockFree {
		t.Fatalf("flock released: got %d, want free", got)
	}
	if err := os.Mkdir(filepath.Join(dir, "presence", "d.lock"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := panebind.PresenceLockState(filepath.Join(dir, "presence", "d.lock")); got != panebind.LockMissing {
		t.Fatalf("directory: got %d, want missing", got)
	}
}

func TestAgyPresenceForPaneSharesProbeDeadlineDarwin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	wantDeadline, _ := ctx.Deadline()
	probes := 0
	runLsof := func(probeCtx context.Context, args ...string) ([]byte, int, error) {
		probes++
		if deadline, ok := probeCtx.Deadline(); !ok || !deadline.Equal(wantDeadline) || probeCtx.Err() != nil {
			t.Fatalf("lsof deadline = %v, want the active pane deadline %v", deadline, wantDeadline)
		}
		if slices.Equal(args, []string{"-n", "-P", "-p", "1233", "-Fn"}) {
			return nil, 1, nil
		}
		if !slices.Equal(args, []string{"-n", "-P", "-p", "1234", "-Fn"}) {
			t.Fatalf("unexpected lsof arguments: %q", args)
		}
		return []byte("p1234\nf3\nn/dev/null\nf4\nn/tmp/agy data/presence/" + migPbTestID + ".lock\n"), 0, nil
	}
	paneProcs := func(context.Context) ([]int, error) { return []int{1233, 1234}, nil }
	presenceOf := func(pctx context.Context, pid int) string {
		return panebind.PresenceLocksWithLsof(pctx, pid, runLsof)
	}
	if got := panebind.PresenceForPane(ctx, paneProcs, presenceOf); got != migPbTestID || probes != 2 {
		t.Errorf("got session %q after %d probes, want %s after two", got, probes, migPbTestID)
	}
}

func TestAgyPresenceScanSupportedDarwin(t *testing.T) {
	if !panebind.PresenceScanSupported() {
		t.Fatal("presence scans should be supported on macOS")
	}
}

func TestPresenceLockOwnedByPIDsDarwin(t *testing.T) {
	dir := t.TempDir()
	lockPath := filepath.Join(dir, "presence", migPbTestID+".lock")
	runLsof := func(_ context.Context, args ...string) ([]byte, int, error) {
		switch {
		case slices.Equal(args, []string{"-n", "-P", "-p", "2002", "-Ffln"}):
			return []byte("p2002\nf4\nlW\nn" + lockPath + "\n"), 0, nil
		case slices.Equal(args, []string{"-n", "-P", "-p", "1001", "-Ffln"}):
			// Stale unlocked open FD on lockPath + open brain dir must NOT claim ownership.
			return []byte("p1001\nf3\nn" + lockPath + "\nf4\nn" + filepath.Join(dir, "brain", migPbTestID) + "\n"), 0, nil
		case slices.Equal(args, []string{"-n", "-P", "-p", "1002", "-Ffln"}):
			// Read-locked FD must NOT claim exclusive write ownership.
			return []byte("p1002\nf4\nlR\nn" + lockPath + "\n"), 0, nil
		default:
			return nil, 1, nil
		}
	}

	if panebind.PresenceLockOwnedByPIDsWithLsof(t.Context(), lockPath, []int{2002}, runLsof) {
		t.Fatal("missing lock file reported as owned")
	}
	release := presenceLockFile(t, dir, migPbTestID)
	if !panebind.PresenceLockOwnedByPIDsWithLsof(t.Context(), lockPath, []int{2002}, runLsof) {
		t.Fatal("write-locked FD owned by PID 2002 reported as unowned")
	}
	if panebind.PresenceLockOwnedByPIDsWithLsof(t.Context(), lockPath, []int{1001}, runLsof) {
		t.Fatal("PID 1001 with stale unlocked FD falsely reported as lock owner")
	}
	if panebind.PresenceLockOwnedByPIDsWithLsof(t.Context(), lockPath, []int{1002}, runLsof) {
		t.Fatal("PID 1002 with shared read lock falsely reported as write lock owner")
	}

	// When F_GETLK names a positive holder PID (2002), decide strictly by PID match
	// without falling back to lsof.
	lsofCalled := false
	knownProbe := func(string) (panebind.LockState, int) { return panebind.LockHeld, 2002 }
	spyLsof := func(ctx context.Context, args ...string) ([]byte, int, error) {
		lsofCalled = true
		return runLsof(ctx, args...)
	}
	if panebind.PresenceLockOwnedByPIDsWithProbe(t.Context(), lockPath, []int{1001}, knownProbe, spyLsof) {
		t.Fatal("PID 1001 falsely claimed lock held by positive F_GETLK holder PID 2002")
	}
	if lsofCalled {
		t.Fatal("lsof fallback ran even though F_GETLK named positive holder PID 2002")
	}
	if !panebind.PresenceLockOwnedByPIDsWithProbe(t.Context(), lockPath, []int{1001, 2002}, knownProbe, spyLsof) {
		t.Fatal("positive F_GETLK holder PID 2002 not recognized in candidate PIDs")
	}

	release()
	if panebind.PresenceLockOwnedByPIDsWithLsof(t.Context(), lockPath, []int{2002}, runLsof) {
		t.Fatal("released lock file still reported as owned")
	}
}
