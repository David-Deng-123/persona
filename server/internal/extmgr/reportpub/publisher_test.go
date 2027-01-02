package reportpub

import (
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extwire"
)

// Concurrent Send calls (e.g. startup/BusUp racing with extension install) must deliver snapshots in order
// so a pre-install report can never overwrite a newly installed extension's API prefix on the hub.
func TestPublisherSerializesConcurrentSendAgainstStateChange(t *testing.T) {
	var pub Publisher
	var installed atomic.Bool
	build := func() extwire.Report {
		if installed.Load() {
			return extwire.Report{APIs: []extwire.APIPrefix{{Prefix: "quicknotes"}}, Features: []string{"quicknotes"}}
		}
		return extwire.Report{}
	}

	firstInNotify := make(chan struct{})
	releaseFirst := make(chan struct{})
	var notifyCount atomic.Int32
	var mu sync.Mutex
	var delivered []extwire.Report
	notify := func(raw json.RawMessage) error {
		if notifyCount.Add(1) == 1 {
			close(firstInNotify)
			<-releaseFirst
		}
		var r extwire.Report
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		mu.Lock()
		delivered = append(delivered, r)
		mu.Unlock()
		return nil
	}

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		pub.Send(true, build, notify)
	}()
	select {
	case <-firstInNotify:
	case <-time.After(5 * time.Second):
		t.Fatal("first Send did not enter notify")
	}

	installed.Store(true)
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		pub.Send(false, build, notify)
	}()

	close(releaseFirst)
	<-firstDone
	<-secondDone

	mu.Lock()
	defer mu.Unlock()
	if len(delivered) != 2 {
		t.Fatalf("got %d delivered reports, want 2", len(delivered))
	}
	if len(delivered[0].APIs) != 0 {
		t.Fatalf("first report APIs = %+v, want empty", delivered[0].APIs)
	}
	last := delivered[len(delivered)-1]
	if !slices.ContainsFunc(last.APIs, func(a extwire.APIPrefix) bool { return a.Prefix == "quicknotes" }) {
		t.Fatalf("final delivered report missing quicknotes API prefix: %+v", last.APIs)
	}
}

// A failed notify must clear the cached payload so the next Send retries and delivers the report.
func TestPublisherRetriesAfterNotifyErrorAndForceResends(t *testing.T) {
	var pub Publisher
	report := extwire.Report{
		APIs:          []extwire.APIPrefix{{Prefix: "quicknotes"}},
		BotIdentities: []extwire.BotIdentity{{Kind: "wechat", ID: "wx-1"}},
	}
	build := func() extwire.Report { return report }

	var fail atomic.Bool
	fail.Store(true)
	var delivered []extwire.Report
	notify := func(raw json.RawMessage) error {
		if fail.Load() {
			return errors.New("bus unavailable")
		}
		var r extwire.Report
		if err := json.Unmarshal(raw, &r); err != nil {
			return err
		}
		delivered = append(delivered, r)
		return nil
	}

	pub.Send(false, build, notify)
	if len(delivered) != 0 || pub.BotID("wechat") != "" {
		t.Fatalf("failed Send updated state: delivered=%d bot=%q", len(delivered), pub.BotID("wechat"))
	}

	fail.Store(false)
	pub.Send(false, build, notify)
	if len(delivered) != 1 || pub.BotID("wechat") != "wx-1" {
		t.Fatalf("retry Send did not deliver: delivered=%d bot=%q", len(delivered), pub.BotID("wechat"))
	}

	// Duplicate non-forced Send is deduplicated; forced Send (BusUp) delivers again.
	pub.Send(false, build, notify)
	if len(delivered) != 1 {
		t.Fatalf("duplicate Send delivered again: %d", len(delivered))
	}
	pub.Send(true, build, notify)
	if len(delivered) != 2 {
		t.Fatalf("forced Send did not redeliver: %d", len(delivered))
	}
}
