package ui

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/skratchdot/open-golang/open"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

var appColumns = []Column{
	{Title: "NAME", SortKey: "name", Expand: 3, MaxWidth: 60},
	{Title: "PROJECT", SortKey: "project", Expand: 1, MaxWidth: 25},
	{Title: "SYNC", SortKey: "sync"},
	{Title: "HEALTH", SortKey: "health"},
	{Title: "OPERATION"},
	{Title: "REVISION", MaxWidth: 12},
	{Title: "DESTINATION", SortKey: "destination", Expand: 2, MaxWidth: 50},
	{Title: "REPO", Expand: 2, MaxWidth: 60, Wide: true},
	{Title: "TARGET", MaxWidth: 20, Wide: true},
	{Title: "AUTO"},
	{Title: "AGE", SortKey: "age", Align: tview.AlignRight},
}

// quick filters bound to number keys
var quickFilters = []struct{ key, desc, query string }{
	{"0", "all", ""},
	{"1", "out-of-sync", "sync:outofsync"},
	{"2", "unhealthy", "!health:healthy"},
	{"3", "syncing", "phase:running"},
	{"4", "degraded", "health:degraded,missing"},
	{"5", "manual-sync", "auto:false"},
}

// AppsView lists applications.
type AppsView struct {
	app     *App
	table   *Table
	filter  string
	query   model.Query
	sort    model.SortSpec
	rows    []*model.AppItem
	version uint64
	dirty   bool
	total   int
}

// NewAppsView creates the application list view.
func NewAppsView(a *App, filter string) *AppsView {
	v := &AppsView{app: a, table: NewTable(appColumns), sort: model.SortSpec{Column: "name"}}
	v.table.SetSort("name", false)
	v.filter = filter
	v.query = model.ParseQuery(filter)
	v.table.SetInputCapture(v.keys)
	return v
}

func (v *AppsView) Name() string               { return "applications" }
func (v *AppsView) Primitive() tview.Primitive { return v.table }
func (v *AppsView) Start()                     { v.reload(true) }
func (v *AppsView) Stop()                      {}
func (v *AppsView) Filter() string             { return v.filter }

// SetFilter implements Filterable.
func (v *AppsView) SetFilter(f string) {
	v.filter = f
	v.query = model.ParseQuery(f)
	v.reload(true)
}

// Tick re-renders when the store changed.
func (v *AppsView) Tick() { v.reload(false) }

func (v *AppsView) reload(force bool) {
	s := v.app.Session()
	if s == nil {
		return
	}
	ver := s.Store.Version()
	if !force && ver == v.version {
		return
	}
	v.version = ver
	v.rows = s.Store.Select(v.query, v.sort)
	v.total = s.Store.Len()
	v.table.SetSource(v)
	v.table.SetTitleInfo("Applications", s.Inst.Name, len(v.rows), v.total, v.filter)
}

func (v *AppsView) Hints() []Hint {
	h := []Hint{
		{"enter", "Resources"}, {"d", "Describe"}, {"y", "YAML"}, {"D", "Diff"},
		{"s", "Sync"}, {"r", "Refresh"}, {"R", "Hard refresh"}, {"h", "History"},
		{"e", "Events"}, {"t", "Terminate op"}, {"a", "Toggle auto-sync"}, {"ctrl-d", "Delete"},
		{"space", "Mark"}, {"ctrl-space", "Clear marks"}, {"o", "Open in browser"}, {"w", "Wide"},
		{"c", "Copy name"}, {"ctrl-r", "Reload"},
		{"shift-n/p/y/h/a", "Sort"},
	}
	for _, q := range quickFilters {
		h = append(h, Hint{q.key, q.desc})
	}
	return h
}

// ---- RowSource -------------------------------------------------------------

func (v *AppsView) RowCount() int { return len(v.rows) }
func (v *AppsView) RowKey(r int) string {
	return v.rows[r].Key
}

func (v *AppsView) RowColor(r int) tcell.Color {
	a := v.rows[r].App
	return stateColor(a.Status.Health.Status, a.Status.Sync.Status, a.Phase())
}

func (v *AppsView) Cell(r, c int) string {
	a := v.rows[r].App
	switch c {
	case 0:
		return a.Metadata.Name
	case 1:
		return a.Spec.Project
	case 2:
		return syncIcon(a.Status.Sync.Status)
	case 3:
		return healthIcon(a.Status.Health.Status)
	case 4:
		p := a.Phase()
		if a.Metadata.DeletionTimestamp != nil {
			p = "Deleting"
		} else if a.HasErrors() {
			if p == "" || p == "Succeeded" {
				p = "Error"
			}
		}
		return p
	case 5:
		return a.Revision()
	case 6:
		return a.DestinationString()
	case 7:
		return shortRepo(a.RepoURL())
	case 8:
		return a.TargetRevision()
	case 9:
		if a.AutoSync() {
			return "on"
		}
		return "off"
	case 10:
		return age(a.LastActivity())
	}
	return ""
}

// ---- actions ---------------------------------------------------------------

func (v *AppsView) selected() *model.AppItem {
	r := v.table.SelectedRow()
	if r < 0 || r >= len(v.rows) {
		return nil
	}
	return v.rows[r]
}

func (v *AppsView) targets() []*model.AppItem {
	s := v.app.Session()
	var out []*model.AppItem
	for _, k := range v.table.Marked() {
		if it := s.Store.Get(k); it != nil {
			out = append(out, it)
		}
	}
	return out
}

func (v *AppsView) setSort(col string) {
	if v.sort.Column == col {
		v.sort.Desc = !v.sort.Desc
	} else {
		v.sort = model.SortSpec{Column: col}
	}
	v.table.SetSort(col, v.sort.Desc)
	v.reload(true)
}

func (v *AppsView) keys(ev *tcell.EventKey) *tcell.EventKey {
	a := v.app
	switch ev.Key() {
	case tcell.KeyEnter:
		if it := v.selected(); it != nil {
			a.Push(NewResourcesView(a, it.App.Metadata.Name, it.App.Metadata.Namespace))
		}
		return nil
	case tcell.KeyCtrlD:
		v.deleteApps()
		return nil
	case tcell.KeyCtrlSpace, tcell.KeyCtrlBackslash:
		v.table.ClearMarks()
		v.reload(true)
		return nil
	case tcell.KeyCtrlR:
		if s := a.Session(); s != nil {
			s.Resync()
			a.Flash(flashInfo, "Reloading application list…")
		}
		return nil
	case tcell.KeyRune:
	default:
		return ev
	}
	it := v.selected()
	switch ev.Rune() {
	case ' ':
		v.table.ToggleMark()
		v.reload(true)
	case 'N':
		v.setSort("name")
	case 'P':
		v.setSort("project")
	case 'Y':
		v.setSort("sync")
	case 'H':
		v.setSort("health")
	case 'A':
		v.setSort("age")
	case 'w':
		v.table.ToggleWide()
	case 'c':
		if it != nil {
			a.Copy(it.App.Metadata.Name)
		}
	case 's':
		v.syncApps()
	case 'r', 'R':
		v.refreshApps(ev.Rune() == 'R')
	case 't':
		v.terminate()
	case 'a':
		v.toggleAutoSync()
	case 'd':
		if it != nil {
			a.Push(NewDescribeView(a, it.App.Metadata.Name, it.App.Metadata.Namespace))
		}
	case 'y':
		if it != nil {
			a.Push(NewAppYAMLView(a, it.App.Metadata.Name, it.App.Metadata.Namespace))
		}
	case 'D':
		if it != nil {
			a.Push(NewDiffView(a, it.App.Metadata.Name, it.App.Metadata.Namespace, nil))
		}
	case 'h':
		if it != nil {
			a.Push(NewHistoryView(a, it.App.Metadata.Name, it.App.Metadata.Namespace))
		}
	case 'e':
		if it != nil {
			a.Push(NewEventsView(a, it.App.Metadata.Name, it.App.Metadata.Namespace, nil))
		}
	case 'o':
		if it != nil {
			v.openBrowser(it.App)
		}
	default:
		for _, q := range quickFilters {
			if string(ev.Rune()) == q.key {
				v.SetFilter(q.query)
				a.updateCrumbs()
				return nil
			}
		}
		return ev
	}
	return nil
}

func (v *AppsView) guard() bool {
	if v.app.ReadOnly() {
		v.app.Flash(flashWarn, "read-only mode: action disabled")
		return false
	}
	return true
}

func names(items []*model.AppItem) string {
	if len(items) == 1 {
		return items[0].App.Metadata.Name
	}
	return fmt.Sprintf("%d applications", len(items))
}

// bulk runs fn for each target with bounded parallelism.
func (v *AppsView) bulk(what string, items []*model.AppItem, fn func(ctx context.Context, a *argocd.Application) error) {
	a := v.app
	a.Flash(flashInfo, "%s %s…", what, names(items))
	go func() {
		ctx, cancel := context.WithCancel(a.ctx)
		defer cancel()
		sem := make(chan struct{}, 8)
		var wg sync.WaitGroup
		var failed atomic.Int32
		var firstErr atomic.Value
		for _, it := range items {
			it := it
			wg.Add(1)
			sem <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-sem }()
				if err := fn(ctx, it.App); err != nil {
					failed.Add(1)
					firstErr.CompareAndSwap(nil, fmt.Errorf("%s: %w", it.App.Metadata.Name, err))
				}
			}()
		}
		wg.Wait()
		a.QueueUpdateDraw(func() {
			if n := failed.Load(); n > 0 {
				a.Flash(flashErr, "%s: %d of %d failed: %v", what, n, len(items), firstErr.Load())
				return
			}
			a.Flash(flashInfo, "%s %s: done", what, names(items))
			v.table.ClearMarks()
			v.reload(true)
		})
	}()
}

func (v *AppsView) syncApps() {
	items := v.targets()
	if len(items) == 0 || !v.guard() {
		return
	}
	var prune, dry, force, applyOnly bool
	v.app.Confirm("Sync", fmt.Sprintf("Sync [::b]%s[::-]?", tview.Escape(names(items))),
		[]Option{{"Prune", &prune}, {"Dry run", &dry}, {"Force", &force}, {"Apply only (skip hooks)", &applyOnly}},
		func() {
			s := v.app.Session()
			if !dry {
				for _, it := range items {
					v.app.TrackOp(it.Key)
				}
			}
			v.bulk("Sync", items, func(ctx context.Context, app *argocd.Application) error {
				return s.Client.Sync(ctx, app.Metadata.Name, app.Metadata.Namespace,
					argocd.SyncOptions{Prune: prune, DryRun: dry, Force: force, ApplyOnly: applyOnly})
			})
		})
}

func (v *AppsView) refreshApps(hard bool) {
	items := v.targets()
	if len(items) == 0 {
		return
	}
	s := v.app.Session()
	what := "Refresh"
	if hard {
		what = "Hard refresh"
	}
	v.bulk(what, items, func(ctx context.Context, app *argocd.Application) error {
		return s.Client.Refresh(ctx, app.Metadata.Name, app.Metadata.Namespace, hard)
	})
}

func (v *AppsView) terminate() {
	items := v.targets()
	if len(items) == 0 || !v.guard() {
		return
	}
	v.app.Confirm("Terminate", fmt.Sprintf("Terminate the running operation of [::b]%s[::-]?", tview.Escape(names(items))), nil, func() {
		s := v.app.Session()
		v.bulk("Terminate", items, func(ctx context.Context, app *argocd.Application) error {
			return s.Client.TerminateOperation(ctx, app.Metadata.Name, app.Metadata.Namespace)
		})
	})
}

func (v *AppsView) toggleAutoSync() {
	items := v.targets()
	if len(items) == 0 || !v.guard() {
		return
	}
	enable := !items[0].App.AutoSync()
	verb := "Disable"
	if enable {
		verb = "Enable"
	}
	v.app.Confirm("Auto-sync", fmt.Sprintf("%s automated sync for [::b]%s[::-]?", verb, tview.Escape(names(items))), nil, func() {
		s := v.app.Session()
		v.bulk(verb+" auto-sync", items, func(ctx context.Context, app *argocd.Application) error {
			return s.Client.SetAutoSync(ctx, app.Metadata.Name, app.Metadata.Namespace, enable)
		})
	})
}

func (v *AppsView) deleteApps() {
	items := v.targets()
	if len(items) == 0 || !v.guard() {
		return
	}
	cascade, background := true, false
	v.app.Confirm("Delete", fmt.Sprintf("[red::b]Delete %s?[-::-] This cannot be undone.", tview.Escape(names(items))),
		[]Option{{"Cascade (delete resources)", &cascade}, {"Background propagation", &background}},
		func() {
			s := v.app.Session()
			prop := "foreground"
			if background {
				prop = "background"
			}
			v.bulk("Delete", items, func(ctx context.Context, app *argocd.Application) error {
				return s.Client.DeleteApplication(ctx, app.Metadata.Name, app.Metadata.Namespace, cascade, prop)
			})
		})
}

func (v *AppsView) openBrowser(app *argocd.Application) {
	s := v.app.Session()
	u := strings.TrimSuffix(s.Client.BaseURL(), "/") + "/applications/"
	if app.Metadata.Namespace != "" {
		u += url.PathEscape(app.Metadata.Namespace) + "/"
	}
	u += url.PathEscape(app.Metadata.Name)
	open := v.app.opts.OpenBrowser
	if open == nil {
		open = openURL
	}
	if err := open(u); err != nil {
		v.app.Flash(flashErr, "cannot open browser: %v (%s)", err, u)
		return
	}
	v.app.Flash(flashInfo, "Opened %s", u)
}

var openURL = open.Start
