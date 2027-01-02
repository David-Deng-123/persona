// Package reportpub serializes building and publishing extension manager reports to the hub.
//
//persona:layer library
package reportpub

import (
	"encoding/json"
	"slices"
	"sync"

	"github.com/nwverse/persona/server/internal/extwire"
)

// Publisher serializes report snapshots and hub delivery so concurrent callers (startup, BusUp, Hello,
// extension install/enable, sandbox retry) cannot let an older snapshot overtake a newer one or cache a
// report the hub never received.
type Publisher struct {
	sendMu        sync.Mutex
	mu            sync.Mutex
	sent          []byte
	botIdentities []extwire.BotIdentity
}

// Send snapshots the current report via build and delivers it through notify when it changed (or when force is true).
// A nil notify updates the local cache without sending. A notify error clears the cached payload so the next Send retries.
func (p *Publisher) Send(force bool, build func() extwire.Report, notify func(json.RawMessage) error) {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	if force {
		p.mu.Lock()
		p.sent = nil
		p.mu.Unlock()
	}
	r := build()
	raw, err := json.Marshal(r)
	if err != nil {
		return
	}
	p.mu.Lock()
	same := string(raw) == string(p.sent)
	p.mu.Unlock()
	if same {
		return
	}
	if notify != nil {
		if err := notify(json.RawMessage(raw)); err != nil {
			p.mu.Lock()
			p.sent = nil
			p.mu.Unlock()
			return
		}
	}
	p.mu.Lock()
	p.sent = raw
	p.botIdentities = slices.Clone(r.BotIdentities)
	p.mu.Unlock()
}

// BotID returns the last delivered bot identity ID for kind, or "" when absent.
func (p *Publisher) BotID(kind string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, bot := range p.botIdentities {
		if bot.Kind == kind {
			return bot.ID
		}
	}
	return ""
}
