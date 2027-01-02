package devices

import (
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

// A node that drops and comes straight back (a resident node restarting on a new binary) is not news: the machine
// shows online meanwhile and nothing goes to the apps; one that stays away shows offline once the grace is over.
func TestNodeReconnectGrace(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestDevices(t)
		m := newMachine(h, MachineConfig{ID: "box", Name: "box"})
		m.reconnectGrace = 150 * time.Millisecond // this machine's own: no package var for another test's run to read
		h.addEntry(m)
		go h.reportLoop(h.ctx)
		m.online = true
		m.sessions = []proto.Session{{SessionID: "s1", Status: proto.StatusWorking}}
		h.report(false)
		seen := 0
		// machinesSent is how many reports since the last look said the machine is offline, and whether the last is online.
		machinesSent := func() (n int, online bool) {
			f := h.host()
			f.mu.Lock()
			defer f.mu.Unlock()
			online = true
			for _, st := range f.states[seen:] {
				if len(st.Machines) == 1 {
					online = st.Machines[0].Machine.Online
					if !online {
						n++
					}
				}
			}
			seen = len(f.states)
			return n, online
		}

		machinesSent()
		m.detach(errors.New("node exited"), false)
		if !m.snapshot().Online || m.sessionList()[0].Status != proto.StatusWorking {
			t.Fatal("a node that just disconnected shows offline at once")
		}
		time.Sleep(100 * time.Millisecond)
		synctest.Wait()
		if n, _ := machinesSent(); n != 0 {
			t.Fatalf("the apps were told about a disconnect within the grace (%d)", n)
		}
		time.Sleep(3 * m.reconnectGrace)
		if m.snapshot().Online || m.sessionList()[0].Status != proto.StatusUnknown {
			t.Fatal("still online after the grace")
		}
		if n, online := machinesSent(); n != 1 || online {
			t.Fatalf("offline after the grace: %d broadcasts, online %v", n, online)
		}
	})
}

// Shown says whether a machine's list is its node's, and until when it is shown as before while its node is away
// (the assistant's direction sessions read it, #11458): no list yet on a connection is not an empty list, and the
// reconnect grace says when it ends.
func TestShownListedAndUntil(t *testing.T) {
	h := newTestDevices(t)
	m := newMachine(h, MachineConfig{ID: "box", Name: "box"})
	m.reconnectGrace = time.Hour // this machine's own; the test ends long before it
	h.addEntry(m)
	m.mu.Lock()
	m.online = true
	m.mu.Unlock()
	if s, ok := h.Shown("box"); !ok || s.Listed || !s.Until.IsZero() {
		t.Fatalf("connected with no list yet: %+v, %v", s, ok)
	}
	m.mu.Lock()
	m.sessions, m.sessionsListed = []proto.Session{}, true
	m.mu.Unlock()
	if s, _ := h.Shown("box"); !s.Listed || !s.Until.IsZero() {
		t.Fatalf("an empty list given: %+v", s)
	}
	m.detach(errors.New("connection timed out"), false)
	if s, _ := h.Shown("box"); !s.Listed || !s.Until.After(time.Now()) || !m.snapshot().Online || h.summaryOf(m).StatusTimedOut {
		t.Fatalf("within the reconnect grace: %+v", s)
	}
	if _, ok := h.Shown("nobody"); ok {
		t.Fatal("a machine there is none of")
	}
}

// defaultReconnectGrace gives service connectors a longer window than resident-node machines; every other kind keeps
// the 5 s default (issue #53601).
func TestDefaultReconnectGrace(t *testing.T) {
	if got := defaultReconnectGrace(kindService); got != serviceReconnectGrace {
		t.Fatalf("default grace for kind %q = %v, want %v", kindService, got, serviceReconnectGrace)
	}
	if serviceReconnectGrace <= reconnectGrace {
		t.Fatalf("service grace %v must exceed the resident-node grace %v", serviceReconnectGrace, reconnectGrace)
	}
	for _, kind := range []string{"local", "ssh", "tailcat", kindLink, kindHub, ""} {
		if got := defaultReconnectGrace(kind); got != reconnectGrace {
			t.Fatalf("default grace for kind %q = %v, want %v", kind, got, reconnectGrace)
		}
	}
}

// newMachine copies the grace its kind defaults to.
func TestNewMachineReconnectGrace(t *testing.T) {
	h := newTestDevices(t)
	cases := []struct {
		kind string
		want time.Duration
	}{
		{kindService, serviceReconnectGrace},
		{"local", reconnectGrace},
		{"ssh", reconnectGrace},
		{"tailcat", reconnectGrace},
		{kindLink, reconnectGrace},
	}
	for _, tc := range cases {
		m := newMachine(h, MachineConfig{ID: "m-" + tc.kind, Kind: tc.kind})
		if m.reconnectGrace != tc.want {
			t.Fatalf("newMachine kind %q: reconnectGrace = %v, want %v", tc.kind, m.reconnectGrace, tc.want)
		}
	}
}

// A service machine whose connector drops stays shown as before past the old 5 s resident grace, up to its own 12 s
// window. synctest advances virtual time, so the >5 s window is simulated instantly.
func TestServiceMachineWarmAcrossReconnectWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestDevices(t)
		m := newMachine(h, MachineConfig{ID: "svc", Name: "svc", Kind: kindService})
		if m.reconnectGrace != serviceReconnectGrace {
			t.Fatalf("service machine grace = %v, want %v", m.reconnectGrace, serviceReconnectGrace)
		}
		h.addEntry(m)
		m.mu.Lock()
		m.online = true
		m.sessions = []proto.Session{{SessionID: "s1", Status: proto.StatusWorking}}
		m.mu.Unlock()
		m.detach(errors.New("connector closed"), false)
		if !m.snapshot().Online {
			t.Fatal("a service node that just disconnected shows offline at once")
		}
		// 7 s: past the old 5 s resident grace, inside the 12 s service grace.
		<-time.After(7 * time.Second)
		synctest.Wait()
		m.mu.Lock()
		warm := m.warmLocked(time.Now())
		m.mu.Unlock()
		if !warm || !m.snapshot().Online {
			t.Fatalf("service machine left the warm window after 7 s (grace %v): warm=%v online=%v",
				serviceReconnectGrace, warm, m.snapshot().Online)
		}
		// Past 12 s the grace ends and the machine reports offline.
		<-time.After(6 * time.Second)
		synctest.Wait()
		if m.snapshot().Online {
			t.Fatal("service machine still online after its 12 s grace")
		}
	})
}

// A local machine keeps the 5 s default and goes offline on the same schedule as before the service change.
func TestLocalMachineGraceUnchanged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newTestDevices(t)
		m := newMachine(h, MachineConfig{ID: "local", Name: "local", Kind: "local"})
		if m.reconnectGrace != reconnectGrace {
			t.Fatalf("local machine grace = %v, want %v", m.reconnectGrace, reconnectGrace)
		}
		h.addEntry(m)
		m.mu.Lock()
		m.online = true
		m.mu.Unlock()
		m.detach(errors.New("node exited"), false)
		<-time.After(6 * time.Second)
		synctest.Wait()
		if m.snapshot().Online {
			t.Fatal("a local machine with the default 5 s grace stayed online past 6 s")
		}
	})
}
