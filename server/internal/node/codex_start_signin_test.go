//go:build !node_shard || node_codex

package node

import (
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/node/codexapptest"
)

func codexStartScreenHarness() codexapptest.StartScreenHarness {
	return codexapptest.StartScreenHarness{
		Unprepared: func(t *testing.T, wait, delay time.Duration, screen, prompt string, tall, closeFail bool) codexapptest.StartRun {
			withCodexWaits(t)
			n, f := (*Node)(nil), (*fakeHerdr)(nil)
			if delay > 0 {
				withCodexLaunchers(t, map[string][]string{"codex": {"codex"}})
				n, f, _, _ = codexStartHerdr(t, delay)
			} else {
				n, f = stalledCodexNode(t)
			}
			old := codexStartWait
			codexStartWait = wait
			t.Cleanup(func() { codexStartWait = old })
			if tall {
				tallPane(f, 51)
			}
			f.setScreen("w1:p2", screen)
			if closeFail {
				f.reply("tab.close", herdrFail{Code: "unavailable", Message: "terminal unavailable"})
			}
			began := time.Now()
			res, err := request(t, n, "session.start", map[string]any{"cwd": "~/proj", "launcher": "codex", "prompt": prompt})
			return codexapptest.StartRun{Session: res["session"], Err: err, Took: time.Since(began), Keys: f.trace("pane.send_keys"), Closed: f.trace("tab.close", "pane.close"), Pending: len(n.codexAbandoned)}
		},
		Prepared: func(t *testing.T, wait time.Duration, screen string, footerOnlyUnwrap, closeFail, recoverToComposer bool) codexapptest.StartRun {
			withCodexWaits(t)
			n, f, cwd, rf, _ := codexStartSettingsFixture(t)
			old := codexStartWait
			codexStartWait = wait
			t.Cleanup(func() { codexStartWait = old })
			if footerOnlyUnwrap {
				f.handle("pane.read", func(p map[string]any) any {
					return codexapptest.FooterOnlyUnwrapRead(str(p["pane_id"]), str(p["source"]), func() string { f.mu.Lock(); defer f.mu.Unlock(); return f.screen[str(p["pane_id"])] })
				})
			}
			drive := codexapptest.NewPreparedScreenDriver(screen, cxReady, recoverToComposer)
			f.after(func(c herdrCall) {
				if next := drive(c.Method, str(c.Params["pane_id"]), str(c.Params["source"]), str(c.Params["text"])); next != "" {
					f.setScreen("w1:p2", next)
				}
			})
			if closeFail {
				f.reply("tab.close", herdrFail{Code: "unavailable", Message: "terminal unavailable"})
			}
			began := time.Now()
			s, err := n.startCodex(i18n.With(t.Context(), i18n.En), n.defaultHost().(host.Launcher), cwd, "codex", []string{"codex"}, modelExecution{Model: "example", Effort: "low"}, "Review the change.", "w1", "", "")
			return codexapptest.StartRun{Session: s, Err: err, Took: time.Since(began), Keys: f.trace("pane.send_keys"), Closed: f.trace("tab.close", "pane.close"), Turns: len(rf.sent("turn/start")), Unsubscribed: len(rf.sent("thread/unsubscribe")), Pending: len(n.codexAbandoned)}
		},
	}
}

func TestCodexStartOnSignInScreenFailsAtOnce(t *testing.T) {
	codexapptest.CheckCodexSignInStartup(t, codexStartScreenHarness())
}
func TestCodexSignInCleanupFailureKeepsItsCode(t *testing.T) {
	codexapptest.CheckCodexSignInCleanupFailure(t, codexStartScreenHarness())
}
func TestCodexStartHooksReview(t *testing.T) {
	codexapptest.CheckCodexHooksReviewStartup(t, codexStartScreenHarness())
}
