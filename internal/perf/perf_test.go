// Package perf contains performance tests and benchmarks for large Argo CD
// installations (thousands of applications, tens of thousands of resources).
// Run with: go test ./internal/perf -run Perf -v   (skipped with -short)
package perf

import (
	"context"
	"fmt"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/fake"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

func heapMB() float64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.HeapAlloc) / (1 << 20)
}

func measure(t *testing.T, name string, limit time.Duration, fn func()) time.Duration {
	t.Helper()
	start := time.Now()
	fn()
	d := time.Since(start)
	t.Logf("%-45s %10v (limit %v)", name, d.Round(time.Microsecond), limit)
	if d > limit {
		t.Errorf("%s took %v, limit %v", name, d, limit)
	}
	return d
}

func TestPerfApplications(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("perf test (skipped with -short and -race: the race detector slows code down several times)")
	}
	for _, n := range []int{1000, 5000, 10000} {
		t.Run(fmt.Sprintf("apps=%d", n), func(t *testing.T) {
			fs := fake.New(fake.Config{Apps: n, ResourcesPerApp: 30, Projects: 40})
			srv := httptest.NewServer(fs)
			defer srv.Close()
			defer fs.Close()
			c, _ := argocd.New(argocd.Options{Server: srv.URL})
			ctx := context.Background()
			before := heapMB()
			var lst *argocd.ApplicationList
			measure(t, "list+decode over HTTP", time.Duration(n/10)*time.Millisecond+500*time.Millisecond, func() {
				var err error
				if lst, err = c.ListApplications(ctx, ""); err != nil {
					t.Fatal(err)
				}
			})
			st := model.NewAppStore()
			measure(t, "store.Replace (index build)", time.Duration(n/50)*time.Millisecond+50*time.Millisecond, func() { st.Replace(lst) })
			lst = nil
			t.Logf("%-45s %10.1f MB", "heap for store", heapMB()-before)
			measure(t, "select all, sort by name", 100*time.Millisecond, func() { st.Select(model.Query{}, model.SortSpec{Column: "name"}) })
			measure(t, "filter text+fields, sort by health", 100*time.Millisecond, func() {
				st.Select(model.ParseQuery("app-0 !h:healthy proj:team-1,team-2"), model.SortSpec{Column: "health"})
			})
			// Watch event throughput.
			evs := make([]argocd.ApplicationWatchEvent, 20000)
			for i := range evs {
				a := argocd.Application{}
				a.Metadata.Name = fmt.Sprintf("app-%05d", i%n)
				a.Metadata.Namespace = "argocd"
				a.Status.Health.Status = "Degraded"
				evs[i] = argocd.ApplicationWatchEvent{Type: "MODIFIED", Application: a}
			}
			d := measure(t, "apply 20k watch events", 2*time.Second, func() { st.ApplyBatch(evs) })
			t.Logf("%-45s %10.0f events/s", "watch throughput", 20000/d.Seconds())
		})
	}
}

func TestPerfResourceTree(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("perf test (skipped with -short and -race: the race detector slows code down several times)")
	}
	for _, n := range []int{10000, 50000} {
		t.Run(fmt.Sprintf("nodes=%d", n), func(t *testing.T) {
			fs := fake.New(fake.Config{Apps: 0, BigApp: "big", BigAppResources: n})
			srv := httptest.NewServer(fs)
			defer srv.Close()
			defer fs.Close()
			c, _ := argocd.New(argocd.Options{Server: srv.URL})
			ctx := context.Background()
			var tree *argocd.ApplicationTree
			var app *argocd.Application
			measure(t, "get app + resource tree over HTTP", time.Duration(n/20)*time.Millisecond+500*time.Millisecond, func() {
				var err error
				if app, err = c.GetApplication(ctx, "big", "", ""); err != nil {
					t.Fatal(err)
				}
				if tree, err = c.ResourceTree(ctx, "big", ""); err != nil {
					t.Fatal(err)
				}
			})
			var tr *model.Tree
			measure(t, "build tree", time.Duration(n/100)*time.Millisecond+100*time.Millisecond, func() {
				tr = model.BuildTree(tree, app.Status.Resources)
			})
			var rows []model.Row
			measure(t, "flatten expanded", 300*time.Millisecond, func() { rows = tr.Flatten(model.FlattenOptions{DefaultExpanded: true}) })
			if len(rows) != len(tr.All) {
				t.Errorf("rows %d != nodes %d", len(rows), len(tr.All))
			}
			measure(t, "flatten collapsed", 100*time.Millisecond, func() { tr.Flatten(model.FlattenOptions{}) })
			measure(t, "filter kind:pod (tree with ancestors)", 300*time.Millisecond, func() {
				tr.Flatten(model.FlattenOptions{Query: model.ParseQuery("kind:pod web-1")})
			})
			measure(t, "flat list + filter", 300*time.Millisecond, func() {
				tr.Flatten(model.FlattenOptions{Flat: true, Query: model.ParseQuery("h:healthy")})
			})
		})
	}
}

func TestPerfVirtualTableDraw(t *testing.T) {
	if testing.Short() || raceEnabled {
		t.Skip("perf test (skipped with -short and -race: the race detector slows code down several times)")
	}
	// Measures tview drawing cost of a virtual table with 100k rows: only
	// visible rows are materialised so a frame must stay well below 16ms.
	scr := tcell.NewSimulationScreen("UTF-8")
	if err := scr.Init(); err != nil {
		t.Fatal(err)
	}
	scr.SetSize(200, 60)
	tbl := tview.NewTable().SetContent(&bigContent{rows: 100000, cols: 9}).SetFixed(1, 0).SetSelectable(true, false)
	tbl.SetRect(0, 0, 200, 60)
	tbl.Select(50000, 0)
	frames := 50
	d := measure(t, fmt.Sprintf("%d frames, 100k rows", frames), 2*time.Second, func() {
		for i := 0; i < frames; i++ {
			tbl.Select(50000+i, 0)
			tbl.Draw(scr)
			scr.Show()
		}
	})
	t.Logf("%-45s %10v", "per frame", (d / time.Duration(frames)).Round(time.Microsecond))
}

type bigContent struct {
	tview.TableContentReadOnly
	rows, cols int
}

func (b *bigContent) GetCell(r, c int) *tview.TableCell {
	return tview.NewTableCell(fmt.Sprintf("cell-%d-%d", r, c))
}
func (b *bigContent) GetRowCount() int    { return b.rows }
func (b *bigContent) GetColumnCount() int { return b.cols }

func BenchmarkListDecode5000(b *testing.B) {
	fs := fake.New(fake.Config{Apps: 5000, ResourcesPerApp: 10})
	srv := httptest.NewServer(fs)
	defer srv.Close()
	c, _ := argocd.New(argocd.Options{Server: srv.URL})
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.ListApplications(context.Background(), ""); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkBuildTree20k(b *testing.B) {
	fs := fake.New(fake.Config{BigApp: "big", BigAppResources: 20000})
	srv := httptest.NewServer(fs)
	defer srv.Close()
	c, _ := argocd.New(argocd.Options{Server: srv.URL})
	app, _ := c.GetApplication(context.Background(), "big", "", "")
	tree, _ := c.ResourceTree(context.Background(), "big", "")
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		model.BuildTree(tree, app.Status.Resources).Flatten(model.FlattenOptions{DefaultExpanded: true})
	}
}
