package ui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

// ListView is a generic table view over a loaded slice.
type ListView struct {
	app     *App
	name    string
	title   string
	table   *Table
	filter  string
	load    func(ctx context.Context) ([][]string, []tcell.Color, error)
	enter   func(row []string)
	extra   func(ev *tcell.EventKey, row []string) bool
	hints   []Hint
	all     [][]string
	colors  []tcell.Color
	rows    []int
	keyCol  int
	pending []func()
}

// NewListView creates a generic list.
func NewListView(a *App, name, title string, cols []Column, load func(ctx context.Context) ([][]string, []tcell.Color, error)) *ListView {
	v := &ListView{app: a, name: name, title: title, table: NewTable(cols), load: load}
	v.table.SetInputCapture(v.keys)
	v.table.SetTitleInfo(title, "loading…", 0, 0, "")
	return v
}

func (v *ListView) Name() string               { return v.name }
func (v *ListView) Primitive() tview.Primitive { return v.table }
func (v *ListView) Filter() string             { return v.filter }
func (v *ListView) Stop()                      {}
func (v *ListView) Tick()                      {}
func (v *ListView) Hints() []Hint {
	return append([]Hint{{"ctrl-r", "Reload"}}, v.hints...)
}

func (v *ListView) Start() { v.reload() }

func (v *ListView) reload() {
	var rows [][]string
	var colors []tcell.Color
	v.app.Go("Load "+v.name, func(ctx context.Context) error {
		var err error
		rows, colors, err = v.load(ctx)
		return err
	}, func() {
		v.all, v.colors = rows, colors
		v.apply()
	})
}

func (v *ListView) SetFilter(f string) {
	v.filter = f
	v.apply()
}

func (v *ListView) apply() {
	q := strings.ToLower(v.filter)
	v.rows = v.rows[:0]
	for i, r := range v.all {
		if q == "" || strings.Contains(strings.ToLower(strings.Join(r, " ")), q) {
			v.rows = append(v.rows, i)
		}
	}
	v.table.SetSource(v)
	scope := ""
	if s := v.app.Session(); s != nil {
		scope = s.Inst.Name
	}
	v.table.SetTitleInfo(v.title, scope, len(v.rows), len(v.all), v.filter)
}

func (v *ListView) RowCount() int       { return len(v.rows) }
func (v *ListView) RowKey(r int) string { return strings.Join(v.all[v.rows[r]], "\x00") }
func (v *ListView) Cell(r, c int) string {
	row := v.all[v.rows[r]]
	if c < len(row) {
		return row[c]
	}
	return ""
}
func (v *ListView) RowColor(r int) tcell.Color {
	if i := v.rows[r]; i < len(v.colors) {
		return v.colors[i]
	}
	return colorFg
}

func (v *ListView) current() []string {
	r := v.table.SelectedRow()
	if r < 0 {
		return nil
	}
	return v.all[v.rows[r]]
}

func (v *ListView) keys(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyCtrlR {
		v.reload()
		return nil
	}
	if ev.Key() == tcell.KeyEnter && v.enter != nil {
		if r := v.current(); r != nil {
			v.enter(r)
		}
		return nil
	}
	if v.extra != nil && v.extra(ev, v.current()) {
		return nil
	}
	return ev
}

// ---- History ---------------------------------------------------------------

// NewHistoryView lists deployments and allows rollback.
func NewHistoryView(a *App, app, ns string) *ListView {
	s := a.Session()
	cols := []Column{{Title: "ID", Align: tview.AlignRight}, {Title: "REVISION", Expand: 1}, {Title: "DEPLOYED"},
		{Title: "AGE", Align: tview.AlignRight}, {Title: "INITIATED BY"}, {Title: "SOURCE", Expand: 2, MaxWidth: 70}}
	v := NewListView(a, "history", "History "+app, cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		obj, err := s.Client.GetApplication(ctx, app, ns, "")
		if err != nil {
			return nil, nil, err
		}
		h := obj.Status.History
		sort.Slice(h, func(i, j int) bool { return h[i].ID > h[j].ID })
		var rows [][]string
		var colors []tcell.Color
		for i, e := range h {
			rev := e.Revision
			if rev == "" && len(e.Revisions) > 0 {
				rev = strings.Join(e.Revisions, ",")
			}
			by := "n/a"
			if e.InitiatedBy != nil {
				by = e.InitiatedBy.Username
				if e.InitiatedBy.Automated {
					by = "automated"
				}
			}
			src := ""
			if e.Source != nil {
				src = shortRepo(e.Source.RepoURL) + " " + e.Source.Path + e.Source.Chart
			}
			rows = append(rows, []string{strconv.FormatInt(e.ID, 10), rev, e.DeployedAt.Format("2006-01-02 15:04:05"), age(e.DeployedAt), by, src})
			c := colorFg
			if i == 0 {
				c = colorOK
			}
			colors = append(colors, c)
		}
		return rows, colors, nil
	})
	v.hints = []Hint{{"enter", "Rollback"}}
	v.enter = func(r []string) {
		if a.ReadOnly() {
			a.Flash(flashWarn, "read-only mode: action disabled")
			return
		}
		id, _ := strconv.ParseInt(r[0], 10, 64)
		var prune, dry bool
		a.Confirm("Rollback", fmt.Sprintf("Roll back [::b]%s[::-] to deployment %d (%s)?\nAutomated sync must be disabled.", tview.Escape(app), id, r[1]),
			[]Option{{"Prune", &prune}, {"Dry run", &dry}}, func() {
				a.Go("Rollback", func(ctx context.Context) error { return s.Client.Rollback(ctx, app, ns, id, prune, dry) },
					func() { a.Flash(flashInfo, "Rollback of %s to %d started", app, id) })
			})
	}
	return v
}

// ---- Events ----------------------------------------------------------------

// NewEventsView lists Kubernetes events of an app or resource.
func NewEventsView(a *App, app, ns string, ref *argocd.ResourceRef) *ListView {
	s := a.Session()
	title := "Events " + app
	if ref != nil {
		title = fmt.Sprintf("Events %s/%s", ref.Kind, ref.Name)
	}
	cols := []Column{{Title: "TYPE"}, {Title: "REASON"}, {Title: "OBJECT", Expand: 1, MaxWidth: 50},
		{Title: "MESSAGE", Expand: 3}, {Title: "COUNT", Align: tview.AlignRight}, {Title: "LAST SEEN", Align: tview.AlignRight}}
	return NewListView(a, "events", title, cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		evs, err := s.Client.Events(ctx, app, ns, ref)
		if err != nil {
			return nil, nil, err
		}
		sort.Slice(evs, func(i, j int) bool { return evs[i].When().After(evs[j].When()) })
		var rows [][]string
		var colors []tcell.Color
		for _, e := range evs {
			rows = append(rows, []string{e.Type, e.Reason, e.InvolvedObject.Kind + "/" + e.InvolvedObject.Name,
				strings.ReplaceAll(e.Message, "\n", " "), strconv.Itoa(int(e.Count)), age(e.When())})
			c := colorFg
			if e.Type == "Warning" {
				c = colorWarn
			}
			colors = append(colors, c)
		}
		return rows, colors, nil
	})
}

// ---- Projects / clusters / repos -------------------------------------------

// NewProjectsView lists projects; enter shows their applications.
func NewProjectsView(a *App) *ListView {
	s := a.Session()
	cols := []Column{{Title: "NAME", Expand: 1}, {Title: "APPS", Align: tview.AlignRight}, {Title: "DESCRIPTION", Expand: 2},
		{Title: "SOURCES", Expand: 2, MaxWidth: 60}, {Title: "DESTINATIONS", Expand: 2, MaxWidth: 60}}
	v := NewListView(a, "projects", "Projects", cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		ps, err := s.Client.ListProjects(ctx)
		if err != nil {
			return nil, nil, err
		}
		counts := map[string]int{}
		for _, it := range s.Store.Select(model.Query{}, sortByName) {
			counts[it.App.Spec.Project]++
		}
		sort.Slice(ps, func(i, j int) bool { return ps[i].Metadata.Name < ps[j].Metadata.Name })
		var rows [][]string
		for _, p := range ps {
			var dests []string
			for _, d := range p.Spec.Destinations {
				n := d.Name
				if n == "" {
					n = d.Server
				}
				dests = append(dests, n+"/"+d.Namespace)
			}
			rows = append(rows, []string{p.Metadata.Name, strconv.Itoa(counts[p.Metadata.Name]), p.Spec.Description,
				strings.Join(p.Spec.SourceRepos, ","), strings.Join(dests, ",")})
		}
		return rows, nil, nil
	})
	v.hints = []Hint{{"enter", "Applications"}}
	v.enter = func(r []string) { a.Reset(NewAppsView(a, "project:"+r[0])) }
	return v
}

// NewClustersView lists clusters; enter shows their applications.
func NewClustersView(a *App) *ListView {
	s := a.Session()
	cols := []Column{{Title: "NAME", Expand: 1}, {Title: "SERVER", Expand: 2}, {Title: "VERSION"}, {Title: "STATUS"},
		{Title: "APPS", Align: tview.AlignRight}, {Title: "MESSAGE", Expand: 2, MaxWidth: 60}}
	v := NewListView(a, "clusters", "Clusters", cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		cs, err := s.Client.ListClusters(ctx)
		if err != nil {
			return nil, nil, err
		}
		var rows [][]string
		var colors []tcell.Color
		for _, c := range cs {
			rows = append(rows, []string{c.Name, c.Server, c.Info.ServerVersion, c.Status(), strconv.FormatInt(c.Info.ApplicationsCount, 10), c.ConnectionState.Message})
			col := colorFg
			if st := c.Status(); st == "Failed" {
				col = colorError
			} else if st == "Unknown" {
				col = colorDim
			}
			colors = append(colors, col)
		}
		return rows, colors, nil
	})
	v.hints = []Hint{{"enter", "Applications"}}
	v.enter = func(r []string) { a.Reset(NewAppsView(a, "cluster:"+r[1])) }
	return v
}

// NewReposView lists repositories.
func NewReposView(a *App) *ListView {
	s := a.Session()
	cols := []Column{{Title: "REPO", Expand: 3}, {Title: "TYPE"}, {Title: "NAME"}, {Title: "PROJECT"}, {Title: "STATUS"}, {Title: "MESSAGE", Expand: 2, MaxWidth: 60}}
	v := NewListView(a, "repos", "Repositories", cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		rs, err := s.Client.ListRepositories(ctx)
		if err != nil {
			return nil, nil, err
		}
		var rows [][]string
		var colors []tcell.Color
		for _, r := range rs {
			t := r.Type
			if t == "" {
				t = "git"
			}
			rows = append(rows, []string{r.Repo, t, r.Name, r.Project, r.ConnectionState.Status, r.ConnectionState.Message})
			c := colorFg
			if r.ConnectionState.Status == "Failed" {
				c = colorError
			}
			colors = append(colors, c)
		}
		return rows, colors, nil
	})
	v.hints = []Hint{{"enter", "Applications"}}
	v.enter = func(r []string) { a.Reset(NewAppsView(a, "repo:"+r[0])) }
	return v
}

// NewAppSetsView lists ApplicationSets.
func NewAppSetsView(a *App) *ListView {
	s := a.Session()
	cols := []Column{{Title: "NAME", Expand: 1}, {Title: "NAMESPACE"}, {Title: "GENERATORS", Expand: 1},
		{Title: "STATUS"}, {Title: "MESSAGE", Expand: 2, MaxWidth: 80}, {Title: "AGE", Align: tview.AlignRight}}
	return NewListView(a, "applicationsets", "ApplicationSets", cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		sets, err := s.Client.ListApplicationSets(ctx)
		if err != nil {
			return nil, nil, err
		}
		var rows [][]string
		var colors []tcell.Color
		for _, as := range sets {
			var gens []string
			for _, g := range as.Spec.Generators {
				for k := range g {
					gens = append(gens, k)
				}
			}
			sort.Strings(gens)
			status, msg, col := "", "", colorFg
			for _, c := range as.Status.Conditions {
				if c.Type == "ErrorOccurred" && c.Status == "True" {
					status, msg, col = "Error", c.Message, colorError
					break
				}
				if c.Type == "ResourcesUpToDate" {
					status, msg = "UpToDate="+c.Status, c.Message
				}
			}
			rows = append(rows, []string{as.Metadata.Name, as.Metadata.Namespace, strings.Join(gens, ","), status,
				strings.ReplaceAll(msg, "\n", " "), age(as.Metadata.CreationTimestamp)})
			colors = append(colors, col)
		}
		return rows, colors, nil
	})
}

// NewContextsView lists configured Argo CD instances.
func NewContextsView(a *App) *ListView {
	cols := []Column{{Title: "NAME", Expand: 1}, {Title: "SERVER", Expand: 2}, {Title: "LOGIN"}, {Title: "SOURCE"}, {Title: "READ-ONLY"}, {Title: "ACTIVE"}}
	v := NewListView(a, "contexts", "Contexts", cols, func(ctx context.Context) ([][]string, []tcell.Color, error) {
		var rows [][]string
		var colors []tcell.Color
		cur := ""
		if s := a.Session(); s != nil {
			cur = s.Inst.Name
		}
		for _, i := range a.cfg.Instances {
			active := ""
			c := colorFg
			if i.Name == cur {
				active, c = "(*)", colorOK
			}
			rows = append(rows, []string{i.Name, i.Url, string(i.LoginType), i.Source, strconv.FormatBool(i.ReadOnly), active})
			colors = append(colors, c)
		}
		return rows, colors, nil
	})
	v.hints = []Hint{{"enter", "Connect"}, {"l", "Logout (forget session)"}}
	v.enter = func(r []string) {
		if inst := a.cfg.Find(r[0]); inst != nil {
			a.Connect(inst)
		}
	}
	v.extra = func(ev *tcell.EventKey, r []string) bool {
		if ev.Key() == tcell.KeyRune && ev.Rune() == 'l' && r != nil {
			_ = a.opts.AuthStore.Delete(r[0])
			a.Flash(flashInfo, "Cached session of %s removed", r[0])
			return true
		}
		return false
	}
	return v
}

// ---- Help ------------------------------------------------------------------

// HelpView lists key bindings and commands.
type HelpView struct{ *TextView }

// NewHelpView creates the help screen.
func NewHelpView(a *App) *HelpView {
	var b strings.Builder
	sec := func(t string) { fmt.Fprintf(&b, "\n[%s::b]%s[-::-]\n", hex(colorInfoKey), t) }
	key := func(k, d string) { fmt.Fprintf(&b, "  [%s::b]%-18s[white::-]%s\n", hex(colorKey), tview.Escape(k), d) }
	cur := a.Top()
	if cur != nil {
		sec("CURRENT VIEW (" + strings.ToUpper(cur.Name()) + ")")
		for _, h := range cur.Hints() {
			key(h.Key, h.Desc)
		}
	}
	sec("GENERAL")
	key(":", "Command mode (tab completes, ↑/↓ history)")
	key("/", "Filter / search (live). Esc clears")
	key("esc", "Back / clear filter")
	key("q", "Back (quit on the first screen)")
	key("ctrl-c", "Quit")
	key("?", "This help")
	key("j/k, ↑/↓", "Move")
	key("g/G, home/end", "Top / bottom")
	key("ctrl-f/ctrl-b", "Page down / up")
	sec("COMMANDS")
	for _, c := range commands {
		key(":"+strings.Join(c.names, "|"), c.desc)
	}
	sec("FILTER SYNTAX (applications and resources)")
	key("text", "Substring match on name, project, destination, repo")
	key("!text", "Negation")
	key("health:degraded", "Field match (prefix). Aliases: h, s, p, ns, c, l, k, n")
	key("sync:outofsync", "sync status")
	key("proj:a,b", "Any of several values")
	key("label:team=x", "Label selector (l:team for key only)")
	key("auto:false", "Automated sync disabled")
	key("phase:running", "Operation phase")
	key("repo:, cluster:", "Repository / destination cluster")
	key("kind:pod", "Resource kind (resources view)")
	key("image:nginx", "Container image")
	v := &HelpView{NewTextView(a, "help", "Help", nil, func(context.Context) (string, error) { return "", nil })}
	text := b.String()
	v.loader = func(context.Context) (string, error) { return text, nil }
	v.colorize = func(s string) string { return s }
	return v
}
