package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

var resColumns = []Column{
	{Title: "NAME", Expand: 3, MaxWidth: 90},
	{Title: "KIND", Expand: 1, MaxWidth: 30},
	{Title: "NAMESPACE", Expand: 1, MaxWidth: 30},
	{Title: "SYNC"},
	{Title: "HEALTH"},
	{Title: "INFO", Expand: 2, MaxWidth: 60},
	{Title: "MESSAGE", Expand: 2, MaxWidth: 80, Wide: true},
	{Title: "AGE", Align: tview.AlignRight},
}

// ResourcesView shows the resource tree of an application. The tree and the
// application are streamed; updates are coalesced and applied at most every
// tick so large trees (tens of thousands of nodes) stay responsive.
type ResourcesView struct {
	app      *App
	name, ns string
	table    *Table
	filter   string
	query    model.Query
	flat     bool
	orphaned bool
	expanded map[string]bool
	defExp   bool
	defSet   bool

	tree    *model.Tree
	rows    []model.Row
	appObj  *argocd.Application
	cancel  context.CancelFunc
	pending chan func()
	loaded  bool
	lastErr error
}

// NewResourcesView creates the view.
func NewResourcesView(a *App, name, ns string) *ResourcesView {
	v := &ResourcesView{app: a, name: name, ns: ns, table: NewTable(resColumns), expanded: map[string]bool{},
		pending: make(chan func(), 64)}
	v.table.SetInputCapture(v.keys)
	v.table.SetTitleInfo(name, "loading…", 0, 0, "")
	return v
}

func (v *ResourcesView) Name() string               { return v.name }
func (v *ResourcesView) Primitive() tview.Primitive { return v.table }
func (v *ResourcesView) Filter() string             { return v.filter }

func (v *ResourcesView) SetFilter(f string) {
	v.filter = f
	v.query = model.ParseQuery(f)
	v.render()
}

func (v *ResourcesView) Hints() []Hint {
	return []Hint{
		{"enter", "Expand/collapse"}, {"→/←", "Expand/collapse"}, {"E/C", "Expand/collapse all"}, {"t", "Tree/flat"},
		{"y", "YAML"}, {"d", "Diff"}, {"D", "App diff"}, {"l", "Logs"}, {"e", "Events"}, {"x", "Actions"},
		{"s", "Sync (marked)"}, {"r", "Refresh app"}, {"h", "History"}, {"i", "App info"},
		{"ctrl-d", "Delete resource"}, {"space", "Mark"}, {"o", "Orphaned"}, {"w", "Wide"}, {"c", "Copy name"},
	}
}

func (v *ResourcesView) Start() {
	ctx, cancel := context.WithCancel(v.app.ctx)
	v.cancel = cancel
	s := v.app.Session()
	if s == nil {
		return
	}
	go v.load(ctx, s)
}

func (v *ResourcesView) Stop() {
	if v.cancel != nil {
		v.cancel()
	}
}

func (v *ResourcesView) post(fn func()) {
	select {
	case v.pending <- fn:
	default:
		// Queue full: drop; a newer update will follow.
	}
}

func (v *ResourcesView) load(ctx context.Context, s *Session) {
	app, err := s.Client.GetApplication(ctx, v.name, v.ns, "")
	if err != nil {
		v.post(func() { v.lastErr = err; v.app.Flash(flashErr, "load %s: %v", v.name, err); v.render() })
		return
	}
	tree, err := s.Client.ResourceTree(ctx, v.name, v.ns)
	if err != nil {
		v.post(func() { v.lastErr = err; v.app.Flash(flashErr, "resource tree %s: %v", v.name, err) })
	}
	t := model.BuildTree(tree, app.Status.Resources)
	v.post(func() { v.appObj, v.tree, v.loaded = app, t, true; v.render() })

	// Stream application and tree changes.
	var lastTree *argocd.ApplicationTree = tree
	appCh := make(chan *argocd.Application, 1)
	treeCh := make(chan *argocd.ApplicationTree, 1)
	go func() {
		for ctx.Err() == nil {
			_ = s.Client.WatchApplications(ctx, "", v.name, v.ns, func(ev argocd.ApplicationWatchEvent) {
				a := ev.Application
				select {
				case <-appCh:
				default:
				}
				appCh <- &a
			})
			sleepCtx(ctx, 3*time.Second)
		}
	}()
	go func() {
		for ctx.Err() == nil {
			err := s.Client.WatchResourceTree(ctx, v.name, v.ns, func(t *argocd.ApplicationTree) {
				select {
				case <-treeCh:
				default:
				}
				treeCh <- t
			})
			if err != nil && ctx.Err() == nil {
				// Streaming unavailable: poll the tree.
				if t, err := s.Client.ResourceTree(ctx, v.name, v.ns); err == nil {
					select {
					case <-treeCh:
					default:
					}
					treeCh <- t
				}
			}
			sleepCtx(ctx, 5*time.Second)
		}
	}()
	// Coalesce: rebuild at most once per interval. The interval grows with
	// the cost of a rebuild so huge trees never saturate the CPU.
	interval := time.Second
	tick := time.NewTicker(interval)
	defer tick.Stop()
	curApp := app
	dirty := false
	for {
		select {
		case <-ctx.Done():
			return
		case a := <-appCh:
			if a.Status.Resources == nil && curApp != nil {
				a.Status.Resources = curApp.Status.Resources
			}
			curApp, dirty = a, true
		case t := <-treeCh:
			lastTree, dirty = t, true
		case <-tick.C:
			if !dirty {
				continue
			}
			dirty = false
			start := time.Now()
			nt := model.BuildTree(lastTree, curApp.Status.Resources)
			if d := 10 * time.Since(start); d > interval {
				interval = d
				tick.Reset(interval)
			}
			ca := curApp
			v.post(func() { v.appObj, v.tree = ca, nt; v.render() })
		}
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// Tick applies pending updates on the UI goroutine.
func (v *ResourcesView) Tick() {
	for {
		select {
		case fn := <-v.pending:
			fn()
		default:
			return
		}
	}
}

func (v *ResourcesView) render() {
	if v.tree == nil {
		return
	}
	if !v.defSet {
		v.defSet = true
		v.defExp = len(v.tree.All) <= v.app.cfg.UI.ExpandThreshold
	}
	v.rows = v.tree.Flatten(model.FlattenOptions{Expanded: v.expanded, DefaultExpanded: v.defExp,
		Query: v.query, Flat: v.flat, ShowOrphaned: v.orphaned})
	v.table.SetSource(v)
	scope := ""
	if v.appObj != nil {
		a := v.appObj
		scope = fmt.Sprintf("%s %s", a.Status.Sync.Status, a.Status.Health.Status)
		if p := a.Phase(); p == "Running" {
			scope += " syncing"
		}
		if n := len(a.Status.Conditions); n > 0 {
			scope += fmt.Sprintf(" ⚠%d", n)
		}
	}
	mode := ""
	if v.flat {
		mode = "≡ "
	}
	v.table.SetTitleInfo(mode+v.name, scope, len(v.rows), len(v.tree.All), v.filter)
}

// ---- RowSource -------------------------------------------------------------

func (v *ResourcesView) RowCount() int       { return len(v.rows) }
func (v *ResourcesView) RowKey(r int) string { return v.rows[r].Node.Key() }
func (v *ResourcesView) RowColor(r int) tcell.Color {
	n := v.rows[r].Node
	if n.Orphaned {
		return colorDim
	}
	c := stateColor(n.Health, n.Sync, "")
	if c == colorOK && n.HasProblems() {
		return colorWarn
	}
	return c
}

func (v *ResourcesView) Cell(r, c int) string {
	row := v.rows[r]
	n := row.Node
	switch c {
	case 0:
		marker := "  "
		if len(n.Children) > 0 && !v.flat {
			if row.Expanded {
				marker = "▾ "
			} else {
				marker = fmt.Sprintf("▸ ")
			}
		}
		s := row.Prefix + marker + n.Ref.Name
		if len(n.Children) > 0 && !row.Expanded && !v.flat {
			s += fmt.Sprintf(" (+%d)", len(n.Children))
		}
		return s
	case 1:
		k := n.Ref.Kind
		if n.Hook {
			k += " (hook)"
		}
		return k
	case 2:
		return n.Ref.Namespace
	case 3:
		s := n.Sync
		if n.Prune {
			s += " (prune)"
		}
		return syncIcon(s)
	case 4:
		return healthIcon(n.Health)
	case 5:
		return n.InfoString()
	case 6:
		return n.HealthMsg
	case 7:
		return agePtr(n.CreatedAt)
	}
	return ""
}

// ---- actions ---------------------------------------------------------------

func (v *ResourcesView) selected() *model.ResNode {
	r := v.table.SelectedRow()
	if r < 0 || r >= len(v.rows) {
		return nil
	}
	return v.rows[r].Node
}

func (v *ResourcesView) setExpanded(n *model.ResNode, exp bool) {
	if n == nil || len(n.Children) == 0 {
		return
	}
	v.expanded[n.Key()] = exp
	v.render()
}

func (v *ResourcesView) isExpanded(n *model.ResNode) bool {
	if e, ok := v.expanded[n.Key()]; ok {
		return e
	}
	return v.defExp
}

func (v *ResourcesView) keys(ev *tcell.EventKey) *tcell.EventKey {
	a := v.app
	n := v.selected()
	switch ev.Key() {
	case tcell.KeyEnter:
		if n != nil && len(n.Children) > 0 && !v.flat {
			v.setExpanded(n, !v.isExpanded(n))
		} else if n != nil {
			a.Push(NewManifestView(a, v.name, v.ns, n.Ref))
		}
		return nil
	case tcell.KeyRight:
		v.setExpanded(n, true)
		return nil
	case tcell.KeyLeft:
		if n != nil && (len(n.Children) == 0 || !v.isExpanded(n)) && n.Parent != nil {
			v.table.SelectKey(n.Parent.Key())
			return nil
		}
		v.setExpanded(n, false)
		return nil
	case tcell.KeyCtrlD:
		v.deleteResource(n)
		return nil
	case tcell.KeyCtrlSpace, tcell.KeyCtrlBackslash:
		v.table.ClearMarks()
		v.render()
		return nil
	case tcell.KeyRune:
	default:
		return ev
	}
	switch ev.Rune() {
	case ' ':
		v.table.ToggleMark()
		v.render()
	case 'E', 'C':
		v.expanded = map[string]bool{}
		v.defExp = ev.Rune() == 'E'
		v.render()
	case 't':
		v.flat = !v.flat
		v.render()
	case 'o':
		v.orphaned = !v.orphaned
		v.render()
		a.Flash(flashInfo, "orphaned resources: %v", v.orphaned)
	case 'w':
		v.table.ToggleWide()
	case 'y':
		if n != nil {
			a.Push(NewManifestView(a, v.name, v.ns, n.Ref))
		}
	case 'd':
		if n != nil {
			ref := n.Ref
			a.Push(NewDiffView(a, v.name, v.ns, &ref))
		}
	case 'D':
		a.Push(NewDiffView(a, v.name, v.ns, nil))
	case 'l':
		if n != nil {
			v.logs(n)
		}
	case 'e':
		var ref *argocd.ResourceRef
		if n != nil {
			r := n.Ref
			ref = &r
		}
		a.Push(NewEventsView(a, v.name, v.ns, ref))
	case 'x':
		v.actions(n)
	case 's':
		v.sync()
	case 'r', 'R':
		hard := ev.Rune() == 'R'
		s := a.Session()
		a.Go("Refresh", func(ctx context.Context) error { return s.Client.Refresh(ctx, v.name, v.ns, hard) },
			func() { a.Flash(flashInfo, "Refresh of %s requested", v.name) })
	case 'c':
		if n != nil {
			a.Copy(n.Ref.Name)
		}
	case 'h':
		a.Push(NewHistoryView(a, v.name, v.ns))
	case 'i':
		a.Push(NewDescribeView(a, v.name, v.ns))
	default:
		return ev
	}
	return nil
}

var logKinds = map[string]bool{"Pod": true, "Deployment": true, "StatefulSet": true, "DaemonSet": true,
	"ReplicaSet": true, "Job": true, "CronJob": false, "Rollout": true}

func (v *ResourcesView) logs(n *model.ResNode) {
	if !logKinds[n.Ref.Kind] {
		v.app.Flash(flashWarn, "logs are available for pods and workloads, not %s", n.Ref.Kind)
		return
	}
	var containers []string
	if n.Ref.Kind == "Pod" {
		for _, i := range n.Info {
			_ = i
		}
	}
	v.app.Push(NewLogsView(v.app, v.name, v.ns, n.Ref, containers))
}

func (v *ResourcesView) guard() bool {
	if v.app.ReadOnly() {
		v.app.Flash(flashWarn, "read-only mode: action disabled")
		return false
	}
	return true
}

func (v *ResourcesView) sync() {
	if !v.guard() {
		return
	}
	var refs []argocd.ResourceRef
	if v.table.MarkCount() > 0 {
		for _, k := range v.table.Marked() {
			if n := v.tree.Get(k); n != nil && n.Managed {
				refs = append(refs, n.Ref)
			}
		}
	}
	what := v.name
	if len(refs) > 0 {
		what = fmt.Sprintf("%d resources of %s", len(refs), v.name)
	}
	var prune, dry, force, applyOnly bool
	v.app.Confirm("Sync", fmt.Sprintf("Sync [::b]%s[::-]?", tview.Escape(what)),
		[]Option{{"Prune", &prune}, {"Dry run", &dry}, {"Force", &force}, {"Apply only (skip hooks)", &applyOnly}},
		func() {
			s := v.app.Session()
			if !dry {
				v.app.TrackOp(v.ns + "/" + v.name)
			}
			v.app.Go("Sync", func(ctx context.Context) error {
				return s.Client.Sync(ctx, v.name, v.ns, argocd.SyncOptions{Prune: prune, DryRun: dry, Force: force,
					ApplyOnly: applyOnly, Resources: refs})
			}, func() {
				v.app.Flash(flashInfo, "Sync of %s started", what)
				v.table.ClearMarks()
				v.render()
			})
		})
}

func (v *ResourcesView) deleteResource(n *model.ResNode) {
	if n == nil || !v.guard() {
		return
	}
	var force, orphan bool
	v.app.Confirm("Delete resource", fmt.Sprintf("[red::b]Delete %s %s/%s?", n.Ref.Kind, n.Ref.Namespace, tview.Escape(n.Ref.Name)),
		[]Option{{"Force", &force}, {"Orphan (keep dependents)", &orphan}}, func() {
			s := v.app.Session()
			ref := n.Ref
			v.app.Go("Delete", func(ctx context.Context) error {
				return s.Client.DeleteResource(ctx, v.name, v.ns, ref, force, orphan)
			}, func() { v.app.Flash(flashInfo, "Deleted %s %s", ref.Kind, ref.Name) })
		})
}

func (v *ResourcesView) actions(n *model.ResNode) {
	if n == nil || !v.guard() {
		return
	}
	s := v.app.Session()
	ref := n.Ref
	var acts []argocd.ResourceAction
	v.app.Go("List actions", func(ctx context.Context) error {
		var err error
		acts, err = s.Client.ResourceActions(ctx, v.name, v.ns, ref)
		return err
	}, func() {
		var items []string
		var avail []argocd.ResourceAction
		for _, ac := range acts {
			if !ac.Disabled {
				items = append(items, ac.Name)
				avail = append(avail, ac)
			}
		}
		if len(items) == 0 {
			v.app.Flash(flashWarn, "no actions available for %s", ref.Kind)
			return
		}
		v.app.Choose(fmt.Sprintf("Actions: %s/%s", ref.Kind, ref.Name), items, func(i int) {
			act := avail[i].Name
			v.app.Confirm("Run action", fmt.Sprintf("Run [::b]%s[::-] on %s %s?", act, ref.Kind, tview.Escape(ref.Name)), nil, func() {
				v.app.Go("Action "+act, func(ctx context.Context) error {
					return s.Client.RunResourceAction(ctx, v.name, v.ns, ref, act)
				}, func() { v.app.Flash(flashInfo, "Action %s executed on %s", act, ref.Name) })
			})
		})
	})
}

var _ = strings.TrimSpace
