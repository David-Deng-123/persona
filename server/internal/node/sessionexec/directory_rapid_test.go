package sessionexec

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"pgregory.net/rapid"
)

// Property checks for Directory:
//   - Directory.Begin never leaks the input / order / writes placeholders when
//     the ready hook or the admission check fails.
//
// The per-key queue property checks live in the keyqueue package.

// TestRapidBeginFailureReleasesAllPlaceholders draws the failure point
// (ready hook vs admission check vs stale connection) and proves no input,
// order or writes reservation survives, so a later Begin can proceed.
func TestRapidBeginFailureReleasesAllPlaceholders(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		for attempt := 0; attempt < rapid.IntRange(1, 12).Draw(t, "attempts"); attempt++ {
			var d Directory
			id := rapid.SampledFrom([]string{"s", "other"}).Draw(t, "id")
			failure := rapid.IntRange(0, 2).Draw(t, "failure")

			// Publish a route fence so an epoch admission can go stale.
			route := proto.SessionRouteRef{Kind: proto.SessionRouteTerminal, ID: "pane"}
			d.Routes().Advance(id, route, "p:5")

			var adm Admission
			var ready func() error
			switch failure {
			case 0: // ready hook fails.
				adm = Admission{routes: d.Routes(), session: id, route: route, epoch: "p:5"}
				ready = func() error { return errors.New("startup failed") }
			case 1: // admission epoch is behind the fence.
				adm = Admission{routes: d.Routes(), session: id, route: route, epoch: "p:2"}
				ready = nil
			case 2: // connection generation was replaced.
				old := d.Connect(context.Background())
				d.Connect(context.Background())
				adm = Admission{connection: old, routes: d.Routes(), session: id}
				ready = nil
			}

			release, err := d.Begin(context.Background(), id, adm, ready)
			if err == nil {
				if release != nil {
					release()
				}
				t.Fatalf("attempt %d failure=%d: Begin unexpectedly succeeded", attempt, failure)
			}
			if release != nil {
				t.Fatal("Begin returned a release alongside an error")
			}

			if pending := d.Input().Pending(id); pending != 0 {
				t.Fatalf("input placeholder leaked: pending=%d", pending)
			}
			if ch := d.order.Tail(id); ch != nil {
				t.Fatal("order tail placeholder leaked after failed Begin")
			}
			if ch := d.writes.Tail(id); ch != nil {
				t.Fatal("writes tail placeholder leaked after failed Begin")
			}

			// The same session must be usable again immediately.
			okAdm := Admission{routes: d.Routes(), session: id, route: route, epoch: "p:6"}
			finish, err := d.Begin(context.Background(), id, okAdm, nil)
			if err != nil {
				t.Fatalf("recovery Begin after failure=%d: %v", failure, err)
			}
			if d.Input().Pending(id) != 1 {
				t.Fatal("successful Begin did not register the input arrival")
			}
			finish()
			if d.Input().Pending(id) != 0 {
				t.Fatal("successful Begin release did not clear input")
			}
			if ch := d.order.Tail(id); ch != nil {
				t.Fatal("order tail leaked after successful Begin")
			}
			if ch := d.writes.Tail(id); ch != nil {
				t.Fatal("writes tail leaked after successful Begin")
			}
		}
	})
}
func TestDirectoryCompactHeldIsolated(t *testing.T) {
	d := NewDirectory()
	relWrite, ok := d.Writes().TryTake("s1")
	if !ok {
		t.Fatal("Writes TryTake failed")
	}
	defer relWrite()
	relHeld, ok := d.Held().TryTake("s1")
	if !ok {
		t.Fatal("Held TryTake failed")
	}
	defer relHeld()

	wait, release := d.CompactHeld().Reserve("s1")
	if !d.CompactHeld().Pending("s1") {
		t.Fatal("CompactHeld should report pending while reserved")
	}
	if err := wait(context.Background()); err != nil {
		t.Fatalf("CompactHeld wait blocked on Writes/Held: %v", err)
	}
	release()
	if d.CompactHeld().Pending("s1") {
		t.Fatal("CompactHeld should clear pending after release")
	}
}

// TestRapidHubOrderingWatermarks checks monotonic hub_input_at accepted/stopped/in-flight ordering invariants
// across arbitrary interleaved starts, accepts, failures, stops, and redelivery checks on multiple sessions.
func TestRapidHubOrderingWatermarks(t *testing.T) {
	base := time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		var d Directory
		type inFlightEntry struct {
			id   string
			at   time.Time
			done func()
		}
		maxAccepted := map[string]time.Time{}
		maxStopped := map[string]time.Time{}
		var active []inFlightEntry

		sessions := []string{"agy-1", "agy-2"}
		drawAt := func(label string) time.Time {
			sec := rapid.IntRange(0, 20).Draw(t, label)
			if sec == 0 {
				return time.Time{}
			}
			return base.Add(time.Duration(sec) * time.Second)
		}

		steps := rapid.IntRange(1, 40).Draw(t, "steps")
		for step := 0; step < steps; step++ {
			id := rapid.SampledFrom(sessions).Draw(t, "session")
			switch rapid.IntRange(0, 3).Draw(t, "op") {
			case 0: // Begin in-flight hub-timed input.
				at := drawAt("begin_at")
				done := d.Input().BeginHubInput(id, at)
				if !at.IsZero() {
					active = append(active, inFlightEntry{id: id, at: at, done: done})
				} else {
					done()
				}
			case 1: // Finish an in-flight input (either accepted or failed/refused).
				if len(active) == 0 {
					continue
				}
				idx := rapid.IntRange(0, len(active)-1).Draw(t, "finish_idx")
				entry := active[idx]
				active = append(active[:idx], active[idx+1:]...)
				if rapid.Bool().Draw(t, "accepted") {
					d.Input().AcceptHubInput(entry.id, entry.at)
					if entry.at.After(maxAccepted[entry.id]) {
						maxAccepted[entry.id] = entry.at
					}
				}
				entry.done()
			case 2: // Record a hub stop cutoff.
				at := drawAt("stop_at")
				d.Input().RecordHubStop(id, at)
				if !at.IsZero() && at.After(maxStopped[id]) {
					maxStopped[id] = at
				}
			case 3: // Direct accept without Begin (e.g., startedNew).
				at := drawAt("accept_at")
				d.Input().AcceptHubInput(id, at)
				if !at.IsZero() && at.After(maxAccepted[id]) {
					maxAccepted[id] = at
				}
			}

			// Assert all three watermark invariants against the model oracle on every step.
			probe := drawAt("probe_at")
			wantStopped := !probe.IsZero() && !maxStopped[id].IsZero() && !probe.After(maxStopped[id])
			if got := d.Input().HubInputStopped(id, probe); got != wantStopped {
				t.Fatalf("step %d: HubInputStopped(%s, %v) = %v, want %v (maxStopped=%v)", step, id, probe, got, wantStopped, maxStopped[id])
			}
			wantSuperseded := !probe.IsZero() && !maxAccepted[id].IsZero() && probe.Before(maxAccepted[id])
			if gotAt, gotStale := d.Input().StopSuperseded(id, probe); gotStale != wantSuperseded || (wantSuperseded && !gotAt.Equal(maxAccepted[id])) {
				t.Fatalf("step %d: StopSuperseded(%s, %v) = (%v, %v), want (%v, %v)", step, id, probe, gotAt, gotStale, maxAccepted[id], wantSuperseded)
			}
			wantNewerInFlight := false
			if !probe.IsZero() {
				for _, e := range active {
					if e.id == id && probe.Before(e.at) {
						wantNewerInFlight = true
						break
					}
				}
			}
			if got := d.Input().HasNewerInFlightHubInput(id, probe); got != wantNewerInFlight {
				t.Fatalf("step %d: HasNewerInFlightHubInput(%s, %v) = %v, want %v", step, id, probe, got, wantNewerInFlight)
			}
		}

		// Clean up remaining in-flight entries and prove no stale in-flight state leaks.
		for _, e := range active {
			e.done()
		}
		for _, id := range sessions {
			if d.Input().HasNewerInFlightHubInput(id, base) {
				t.Fatalf("in-flight hub input leaked for %s after cleanup", id)
			}
		}
	})
}
