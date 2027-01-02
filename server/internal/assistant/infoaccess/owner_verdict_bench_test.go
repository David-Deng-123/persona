package infoaccess

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extwire"
)

type benchTrustStore struct {
	platform.Store
	trust   string
	dbReads int
}

func (s *benchTrustStore) ExtensionTrustOf(context.Context, string) (string, error) {
	s.dbReads++
	return s.trust, nil
}
func (s *benchTrustStore) ExtensionTrusts(context.Context) (map[string]db.ExtensionTrust, error) {
	return nil, nil
}
func (s *benchTrustStore) ReplaceExtensionTrust(context.Context, string, string, []string, string, *string) (db.ExtensionTrust, error) {
	return db.ExtensionTrust{}, nil
}
func (s *benchTrustStore) SetExtensionGrant(context.Context, string, string, bool, string) (db.ExtensionTrust, error) {
	return db.ExtensionTrust{}, nil
}
func (s *benchTrustStore) ForgetExtensionTrust(context.Context, string) error { return nil }

type benchInfoAccessHost struct {
	Host
	store platform.Store
}

func (h *benchInfoAccessHost) Store() platform.Store { return h.store }
func (h *benchInfoAccessHost) Logf(string, ...any)   {}

// Extension owner-verdict resolution on extensions.authorize before (unconditional ExtensionIsOwner)
// vs after (OwnerVerdictForAuthorize skipping ScopeNotify):
//
//	go test ./internal/assistant/infoaccess -run '^$' -bench BenchmarkOwnerVerdictForAuthorize -benchmem
func BenchmarkOwnerVerdictForAuthorize(b *testing.B) {
	ctx := context.Background()
	notifyAuth := extwire.Authorized{OK: true, Extension: "reminders", Scope: extwire.ScopeNotify}
	readAuth := extwire.Authorized{OK: true, Extension: "reminders", Scope: extwire.ScopeAgentsRead}

	b.Run("before_notify_trust_lookup", func(b *testing.B) {
		st := &benchTrustStore{trust: assistantwire.ExtensionTrustOwner}
		c := New(&benchInfoAccessHost{store: st}, &OwnerCache{})
		b.ReportAllocs()
		for b.Loop() {
			_ = c.ExtensionIsOwner(ctx, notifyAuth.Extension)
		}
		b.ReportMetric(float64(st.dbReads)/float64(b.N), "db_reads/op")
	})

	b.Run("after_notify_skip", func(b *testing.B) {
		st := &benchTrustStore{trust: assistantwire.ExtensionTrustOwner}
		c := New(&benchInfoAccessHost{store: st}, &OwnerCache{})
		b.ReportAllocs()
		for b.Loop() {
			_ = c.OwnerVerdictForAuthorize(ctx, notifyAuth)
		}
		b.ReportMetric(float64(st.dbReads)/float64(b.N), "db_reads/op")
	})

	b.Run("after_agents_read_lookup", func(b *testing.B) {
		st := &benchTrustStore{trust: assistantwire.ExtensionTrustOwner}
		c := New(&benchInfoAccessHost{store: st}, &OwnerCache{})
		b.ReportAllocs()
		for b.Loop() {
			_ = c.OwnerVerdictForAuthorize(ctx, readAuth)
		}
		b.ReportMetric(float64(st.dbReads)/float64(b.N), "db_reads/op")
	})
}
