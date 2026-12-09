package ui

import (
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"github.com/Jack200062/ArguTUI/v2/internal/fake"
)

// TestPerfUIEndToEnd measures user visible latencies against a fake server
// with 10k applications and an application with 50k resources.
func TestPerfUIEndToEnd(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("perf test (skipped with -short and -race)")
	}
	start := time.Now()
	h := startUI(t, fake.Config{Apps: 10000, ResourcesPerApp: 30, BigApp: "zz-big", BigAppResources: 50000,
		ChurnInterval: 5 * time.Millisecond}, Options{})
	h.waitFor("Applications(fake)[10001]")
	t.Logf("startup to first render (10k apps):        %v", time.Since(start).Round(time.Millisecond))

	lat := func(name string, limit time.Duration, act func(), want string) {
		s := time.Now()
		act()
		h.waitFor(want)
		d := time.Since(s)
		t.Logf("%-42s %v", name, d.Round(time.Millisecond))
		if d > limit {
			t.Errorf("%s: %v > %v", name, d, limit)
		}
	}
	lat("filter keystrokes (10k apps, 200 ev/s churn)", 3*time.Second, func() { h.keys("/app-0999") }, "[10/10001]")
	h.key(tcell.KeyEnter)
	h.key(tcell.KeyEscape)
	lat("sort by health", time.Second, func() { h.keys("H") }, "HEALTH↑")
	lat("scroll to bottom", time.Second, func() { h.keys("G") }, "zz-big")
	lat("open app with 50k resources", 5*time.Second, func() { h.keys("/zz-big"); h.key(tcell.KeyEnter); h.key(tcell.KeyEnter) }, "zz-big(Synced")
	lat("expand all 50k nodes", 3*time.Second, func() { h.keys("E") }, "zz-big(Synced Healthy)[50000]")
	lat("filter 50k-node tree", 3*time.Second, func() { h.keys("/web-777 kind:pod"); h.key(tcell.KeyEnter) }, "</web-777 kind:pod>")
}
