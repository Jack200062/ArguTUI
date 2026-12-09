package ui

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/auth"
	"github.com/Jack200062/ArguTUI/v2/internal/fake"
)

type harness struct {
	t      *testing.T
	app    *App
	screen tcell.SimulationScreen
	fs     *fake.Server
	done   chan error
}

func startUI(t *testing.T, fcfg fake.Config, opts Options) *harness {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	fcfg.Token = "tok"
	fs := fake.New(fcfg)
	srv := httptest.NewServer(fs)
	cfg := &config.Config{Instances: []*config.Instance{{Name: "fake", Url: srv.URL, Token: "tok", LoginType: config.LOGIN_TYPE_TOKEN}}}
	cfg.UI = config.UI{RefreshRate: time.Second, LogTail: 100, ExpandThreshold: 1500}
	scr := tcell.NewSimulationScreen("UTF-8")
	opts.Config, opts.Screen, opts.Version = cfg, scr, "test"
	opts.AuthStore = &auth.MemoryStore{}
	opts.OpenBrowser = func(string) error { return nil }
	app := New(opts)
	h := &harness{t: t, app: app, screen: scr, fs: fs, done: make(chan error, 1)}
	scr.SetSize(180, 50) // SetScreen already initialised the screen
	go func() { h.done <- app.Run() }()
	t.Cleanup(func() {
		app.Quit()
		select {
		case <-h.done:
		case <-time.After(3 * time.Second):
			t.Error("app did not stop")
		}
		fs.Close()
		srv.Close()
	})
	h.waitFor("Applications(fake)")
	return h
}

// text returns the screen content. It runs on the UI goroutine because the
// simulation screen is not synchronised.
func (h *harness) text() string {
	var out string
	h.app.QueueUpdate(func() { out = h.rawText() })
	return out
}

func (h *harness) rawText() string {
	cells, w, _ := h.screen.GetContents()
	var b strings.Builder
	for i, c := range cells {
		if len(c.Runes) > 0 {
			b.WriteRune(c.Runes[0])
		} else {
			b.WriteByte(' ')
		}
		if (i+1)%w == 0 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func (h *harness) waitFor(s string) string {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		h.app.QueueUpdateDraw(func() {})
		txt := h.text()
		if strings.Contains(txt, s) {
			return txt
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("timeout waiting for %q; screen:\n%s", s, h.text())
	return ""
}

func (h *harness) waitGone(s string) {
	h.t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		h.app.QueueUpdateDraw(func() {})
		if !strings.Contains(h.text(), s) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	h.t.Fatalf("%q still on screen:\n%s", s, h.text())
}

func (h *harness) keys(s string) {
	for _, r := range s {
		h.screen.InjectKey(tcell.KeyRune, r, tcell.ModNone)
		time.Sleep(15 * time.Millisecond)
	}
}

func (h *harness) key(k tcell.Key) {
	h.screen.InjectKey(k, 0, tcell.ModNone)
	time.Sleep(30 * time.Millisecond)
}

func TestUIBrowseFilterAndViews(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 50, ResourcesPerApp: 12}, Options{})
	h.waitFor("Applications(fake)[50]")
	h.waitFor("Context: fake")
	h.waitFor("Argo CD: v2.14.3+fake")

	// live filter
	h.keys("/app-00003")
	h.waitFor("[1/50]")
	h.key(tcell.KeyEnter)
	h.waitFor("</app-00003>")

	// resources view
	h.key(tcell.KeyEnter)
	h.waitFor("app-00003(OutOfSync Healthy)")
	h.waitFor("app-00003-web-0-7d9f8-00000")
	h.waitFor("<applications>")

	// app diff
	h.keys("D")
	h.waitFor("Diff app-00003")
	h.waitFor("+  replicas: 2")
	h.key(tcell.KeyEscape)

	// YAML of first resource
	h.waitFor("app-00003(OutOfSync Healthy)")
	h.keys("y")
	h.waitFor("kind:")
	h.key(tcell.KeyEscape)

	// collapse all / flat mode
	h.keys("C")
	h.waitGone("app-00003-web-0-7d9f8-00000")
	h.keys("t")
	h.waitFor("≡ app-00003")
	h.key(tcell.KeyEscape) // back to apps
	h.waitFor("Applications(fake)")
	h.key(tcell.KeyEscape) // clear filter
	h.waitFor("Applications(fake)[50]")

	// commands
	h.keys(":proj")
	h.key(tcell.KeyEnter)
	h.waitFor("Projects(fake)")
	h.waitFor("team-1")
	h.key(tcell.KeyEnter) // first project -> apps filtered
	h.waitFor("</project:team-0>")

	h.keys(":appsets")
	h.key(tcell.KeyEnter)
	h.waitFor("per-cluster")
	h.key(tcell.KeyEscape)

	h.keys(":clusters")
	h.key(tcell.KeyEnter)
	h.waitFor("in-cluster")
	h.key(tcell.KeyEscape)

	h.keys("?")
	h.waitFor("CURRENT VIEW (APPLICATIONS)")
	h.waitFor("for Argo CD")
}

func TestUIWatchUpdatesAndSort(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 30, ResourcesPerApp: 4}, Options{})
	h.keys("/app-00008")
	h.key(tcell.KeyEnter)
	h.waitFor("♥ Healthy")
	h.fs.Touch("app-00008", "Degraded")
	h.waitFor("✖ Degraded")
	h.key(tcell.KeyEscape)
	h.keys("H") // sort by health
	h.waitFor("HEALTH↑")
	h.keys("H")
	h.waitFor("HEALTH↓")
	h.keys("1") // quick filter: out of sync
	h.waitFor("</sync:outofsync>")
}

func TestUISyncMarkedApps(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 10, ResourcesPerApp: 4}, Options{})
	h.waitFor("app-00000")
	h.keys("  ") // mark two apps
	h.waitFor("✓2")
	h.keys("s")
	h.waitFor("Sync 2 applications?")
	for i := 0; i < 4; i++ { // skip the four checkboxes
		h.key(tcell.KeyTab)
	}
	h.key(tcell.KeyEnter)
	h.waitFor("Sync 2 applications: done")
	if h.fs.CallCount("POST /api/v1/applications/app-00000/sync") != 1 || h.fs.CallCount("POST /api/v1/applications/app-00001/sync") != 1 {
		t.Fatal("sync was not called for both marked apps")
	}
}

func TestUIReadOnly(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 3, ResourcesPerApp: 4}, Options{ReadOnly: true})
	h.waitFor("fake [RO]")
	h.keys("s")
	h.waitFor("read-only mode")
	h.key(tcell.KeyCtrlD)
	if h.fs.CallCount("DELETE /api/v1/applications/app-00000") != 0 {
		t.Fatal("delete must be blocked")
	}
}

func TestUILogs(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 3, ResourcesPerApp: 12}, Options{})
	h.key(tcell.KeyEnter)
	h.waitFor("app-00000(")
	h.waitFor("app-00000-web-0-7d9f8-00000")
	h.keys("/kind:pod")
	h.key(tcell.KeyEnter)
	h.waitFor("</kind:pod>")
	h.key(tcell.KeyDown)
	h.key(tcell.KeyDown)
	h.keys("l")
	h.waitFor("Logs Pod/app-00000-web-0-7d9f8")
	h.waitFor("GET /healthz 200 request=19")
	h.keys("/request=5")
	h.key(tcell.KeyEnter)
	h.waitGone("request=19")
}

func TestUISyncCompletionNotification(t *testing.T) {
	h := startUI(t, fake.Config{Apps: 3, ResourcesPerApp: 4}, Options{})
	h.waitFor("app-00000")
	h.keys("s")
	h.waitFor("Sync app-00000?")
	for i := 0; i < 4; i++ { // arrow keys move between dialog fields
		h.key(tcell.KeyDown)
	}
	h.key(tcell.KeyEnter)
	h.waitFor("app-00000: operation succeeded")
	h.keys("c")
	h.waitFor(`Copied "app-00000"`)
}
