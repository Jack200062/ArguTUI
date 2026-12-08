package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/pmezard/go-difflib/difflib"
	"github.com/rivo/tview"
	"gopkg.in/yaml.v3"

	"github.com/Jack200062/ArguTUI/internal/argocd"
)

// TextView is a scrollable, searchable text screen (YAML, diff, describe).
type TextView struct {
	app      *App
	name     string
	title    string
	tv       *tview.TextView
	raw      string // plain text
	colorize func(string) string
	filter   string
	matches  int
	cur      int
	loader   func(ctx context.Context) (string, error)
	cancel   context.CancelFunc
	extra    []Hint
	keysFn   func(ev *tcell.EventKey) *tcell.EventKey
	wrap     bool
}

// NewTextView creates a text screen; loader fetches the content.
func NewTextView(a *App, name, title string, colorize func(string) string, loader func(ctx context.Context) (string, error)) *TextView {
	v := &TextView{app: a, name: name, title: title, colorize: colorize, loader: loader}
	v.tv = tview.NewTextView().SetDynamicColors(true).SetRegions(true).SetWrap(false).SetScrollable(true)
	v.tv.SetBorder(true).SetBorderColor(colorBorder).SetBorderPadding(0, 0, 1, 1)
	v.tv.SetInputCapture(v.keys)
	v.setTitle()
	v.tv.SetText("[gray]loading…")
	return v
}

func (v *TextView) Name() string               { return v.name }
func (v *TextView) Primitive() tview.Primitive { return v.tv }
func (v *TextView) Filter() string             { return v.filter }
func (v *TextView) Tick()                      {}

func (v *TextView) Hints() []Hint {
	return append([]Hint{{"/", "Search"}, {"n/N", "Next/prev match"}, {"w", "Wrap"}, {"g/G", "Top/bottom"}, {"ctrl-r", "Reload"}}, v.extra...)
}

func (v *TextView) setTitle() {
	t := fmt.Sprintf(" [%s::b]%s", hex(colorTitle), tview.Escape(v.title))
	if v.filter != "" {
		t += fmt.Sprintf(" [%s::-]</%s> [%s]%d matches", hex(colorCounter), tview.Escape(v.filter), hex(colorTitle), v.matches)
	}
	v.tv.SetTitle(t + " ")
}

func (v *TextView) Start() { v.reload() }

func (v *TextView) Stop() {
	if v.cancel != nil {
		v.cancel()
	}
}

func (v *TextView) reload() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(v.app.ctx)
	v.cancel = cancel
	go func() {
		s, err := v.loader(ctx)
		if ctx.Err() != nil {
			return
		}
		v.app.QueueUpdateDraw(func() {
			if err != nil {
				v.raw = ""
				v.tv.SetText(fmt.Sprintf("[%s]%s", hex(colorError), tview.Escape(err.Error())))
				return
			}
			v.raw = s
			v.render()
		})
	}()
}

// SetFilter highlights matches.
func (v *TextView) SetFilter(f string) {
	v.filter = f
	v.cur = 0
	v.render()
	if v.matches > 0 {
		v.tv.Highlight("m0").ScrollToHighlight()
	}
}

func (v *TextView) render() {
	text := v.raw
	v.matches = 0
	var out string
	if v.filter == "" {
		if v.colorize != nil {
			out = v.colorize(text)
		} else {
			out = tview.Escape(text)
		}
	} else {
		re, err := regexp.Compile("(?i)" + v.filter)
		if err != nil {
			re = regexp.MustCompile("(?i)" + regexp.QuoteMeta(v.filter))
		}
		var b strings.Builder
		for _, line := range strings.Split(text, "\n") {
			idx := re.FindAllStringIndex(line, -1)
			if len(idx) == 0 {
				if v.colorize != nil {
					b.WriteString(v.colorize(line))
				} else {
					b.WriteString(tview.Escape(line))
				}
				b.WriteByte('\n')
				continue
			}
			last := 0
			for _, m := range idx {
				b.WriteString(tview.Escape(line[last:m[0]]))
				fmt.Fprintf(&b, `["m%d"][black:yellow]%s[-:-][""]`, v.matches, tview.Escape(line[m[0]:m[1]]))
				v.matches++
				last = m[1]
			}
			b.WriteString(tview.Escape(line[last:]))
			b.WriteByte('\n')
		}
		out = b.String()
	}
	row, col := v.tv.GetScrollOffset()
	v.tv.SetText(out)
	v.tv.ScrollTo(row, col)
	v.setTitle()
}

func (v *TextView) keys(ev *tcell.EventKey) *tcell.EventKey {
	if v.keysFn != nil {
		if ev = v.keysFn(ev); ev == nil {
			return nil
		}
	}
	switch ev.Key() {
	case tcell.KeyCtrlR:
		v.reload()
		return nil
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'w':
			v.toggleWrap()
			return nil
		case 'n', 'N':
			if v.matches > 0 {
				if ev.Rune() == 'n' {
					v.cur = (v.cur + 1) % v.matches
				} else {
					v.cur = (v.cur - 1 + v.matches) % v.matches
				}
				v.tv.Highlight(fmt.Sprintf("m%d", v.cur)).ScrollToHighlight()
			}
			return nil
		}
	}
	return ev
}

func (v *TextView) toggleWrap() {
	v.wrap = !v.wrap
	v.tv.SetWrap(v.wrap)
	v.app.Flash(flashInfo, "wrap: %v", v.wrap)
}

// ---- colorizers ------------------------------------------------------------

var yamlKeyRe = regexp.MustCompile(`^(\s*-?\s*)([^:\s][^:]*?):(\s|$)`)

func colorYAML(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if m := yamlKeyRe.FindStringSubmatchIndex(l); m != nil {
			lines[i] = tview.Escape(l[:m[3]]) + "[" + hex(colorFocus) + "]" + tview.Escape(l[m[4]:m[5]]) + "[" + hex(colorInfoVal) + "]:" + tview.Escape(l[m[5]+1:]) + "[-]"
		} else {
			lines[i] = "[" + hex(colorInfoVal) + "]" + tview.Escape(l) + "[-]"
		}
	}
	return strings.Join(lines, "\n")
}

func colorDiff(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		e := tview.Escape(l)
		switch {
		case strings.HasPrefix(l, "+++") || strings.HasPrefix(l, "---"):
			lines[i] = "[white::b]" + e + "[-::-]"
		case strings.HasPrefix(l, "+"):
			lines[i] = "[green]" + e + "[-]"
		case strings.HasPrefix(l, "-"):
			lines[i] = "[red]" + e + "[-]"
		case strings.HasPrefix(l, "@@"):
			lines[i] = "[" + hex(colorFocus) + "]" + e + "[-]"
		case strings.HasPrefix(l, "==="):
			lines[i] = "[" + hex(colorInfoKey) + "::b]" + e + "[-::-]"
		default:
			lines[i] = "[gray]" + e + "[-]"
		}
	}
	return strings.Join(lines, "\n")
}

// ---- conversions -----------------------------------------------------------

// cleanObject removes noisy fields from a Kubernetes object.
func cleanObject(obj map[string]interface{}, dropStatus bool) {
	if md, ok := obj["metadata"].(map[string]interface{}); ok {
		delete(md, "managedFields")
		if dropStatus {
			for _, k := range []string{"resourceVersion", "uid", "generation", "creationTimestamp", "selfLink"} {
				delete(md, k)
			}
			if an, ok := md["annotations"].(map[string]interface{}); ok {
				delete(an, "kubectl.kubernetes.io/last-applied-configuration")
				if len(an) == 0 {
					delete(md, "annotations")
				}
			}
		}
	}
	if dropStatus {
		delete(obj, "status")
	}
}

func jsonToYAML(js string, dropStatus bool) (string, error) {
	if strings.TrimSpace(js) == "" || js == "null" {
		return "", nil
	}
	var obj map[string]interface{}
	if err := json.Unmarshal([]byte(js), &obj); err != nil {
		return "", err
	}
	cleanObject(obj, dropStatus)
	return toYAML(obj)
}

func toYAML(v interface{}) (string, error) {
	var b strings.Builder
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return b.String(), nil
}

// ---- concrete views --------------------------------------------------------

// NewManifestView shows the live manifest of a resource.
func NewManifestView(a *App, app, ns string, ref argocd.ResourceRef) *TextView {
	s := a.Session()
	return NewTextView(a, "yaml", fmt.Sprintf("%s/%s", ref.Kind, ref.Name), colorYAML, func(ctx context.Context) (string, error) {
		m, err := s.Client.GetResource(ctx, app, ns, ref)
		if err != nil {
			return "", err
		}
		return jsonToYAML(m, false)
	})
}

// NewAppYAMLView shows the Application object.
func NewAppYAMLView(a *App, app, ns string) *TextView {
	s := a.Session()
	return NewTextView(a, "yaml", "Application "+app, colorYAML, func(ctx context.Context) (string, error) {
		obj, err := s.Client.GetApplication(ctx, app, ns, "")
		if err != nil {
			return "", err
		}
		b, _ := json.Marshal(obj)
		var m map[string]interface{}
		_ = json.Unmarshal(b, &m)
		return toYAML(m)
	})
}

// NewDiffView shows live vs desired state for one resource (ref) or all
// out-of-sync resources of the application.
func NewDiffView(a *App, app, ns string, ref *argocd.ResourceRef) *TextView {
	s := a.Session()
	title := "Diff " + app
	if ref != nil {
		title = fmt.Sprintf("Diff %s/%s", ref.Kind, ref.Name)
	}
	return NewTextView(a, "diff", title, colorDiff, func(ctx context.Context) (string, error) {
		items, err := s.Client.ManagedResources(ctx, app, ns, ref)
		if err != nil {
			return "", err
		}
		return renderDiff(items, ref != nil)
	})
}

func renderDiff(items []argocd.ManagedResource, showAll bool) (string, error) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		return items[i].Name < items[j].Name
	})
	var b strings.Builder
	n := 0
	for _, it := range items {
		desired := it.PredictedLiveState
		if desired == "" {
			desired = it.TargetState
		}
		live := it.NormalizedLiveState
		if live == "" {
			live = it.LiveState
		}
		ly, err := jsonToYAML(live, true)
		if err != nil {
			return "", err
		}
		dy, err := jsonToYAML(desired, true)
		if err != nil {
			return "", err
		}
		if ly == dy && !showAll {
			continue
		}
		n++
		id := fmt.Sprintf("%s %s/%s", it.Kind, it.Namespace, it.Name)
		fmt.Fprintf(&b, "=== %s\n", id)
		if ly == dy {
			b.WriteString("(no differences)\n\n")
			continue
		}
		ud, _ := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
			A: difflib.SplitLines(ly), B: difflib.SplitLines(dy),
			FromFile: "live", ToFile: "desired", Context: 3,
		})
		b.WriteString(ud)
		b.WriteString("\n")
	}
	if n == 0 {
		return "No differences: all resources are in sync.", nil
	}
	return b.String(), nil
}

// NewDescribeView shows a human readable summary of an application.
func NewDescribeView(a *App, app, ns string) *TextView {
	s := a.Session()
	return NewTextView(a, "describe", "Describe "+app, colorYAML, func(ctx context.Context) (string, error) {
		obj, err := s.Client.GetApplication(ctx, app, ns, "")
		if err != nil {
			return "", err
		}
		return describeApp(obj), nil
	})
}

func describeApp(o *argocd.Application) string {
	var b strings.Builder
	kv := func(k, v string) { fmt.Fprintf(&b, "%-16s %s\n", k+":", v) }
	kv("Name", o.Metadata.Name)
	kv("Namespace", o.Metadata.Namespace)
	kv("Project", o.Spec.Project)
	kv("Created", o.Metadata.CreationTimestamp.Format(time.RFC3339)+" ("+age(o.Metadata.CreationTimestamp)+" ago)")
	kv("Destination", o.DestinationString())
	srcs := o.Spec.Sources
	if o.Spec.Source != nil {
		srcs = append([]argocd.AppSource{*o.Spec.Source}, srcs...)
	}
	for i, src := range srcs {
		p := src.Path
		if src.Chart != "" {
			p = "chart " + src.Chart
		}
		kv(fmt.Sprintf("Source[%d]", i), fmt.Sprintf("%s %s @ %s", src.RepoURL, p, src.TargetRevision))
	}
	auto := "manual"
	if o.AutoSync() {
		auto = fmt.Sprintf("automated (prune=%v, selfHeal=%v)", o.Spec.SyncPolicy.Automated.Prune, o.Spec.SyncPolicy.Automated.SelfHeal)
	}
	kv("Sync Policy", auto)
	kv("Sync Status", o.Status.Sync.Status+" to "+o.Revision())
	kv("Health", o.Status.Health.Status+" "+o.Status.Health.Message)
	if l := o.Metadata.Labels; len(l) > 0 {
		var ks []string
		for k, v := range l {
			ks = append(ks, k+"="+v)
		}
		sort.Strings(ks)
		kv("Labels", strings.Join(ks, ", "))
	}
	if op := o.Status.OperationState; op != nil {
		kv("Operation", op.Phase+": "+op.Message)
		if op.StartedAt != nil {
			kv("Started", op.StartedAt.Format(time.RFC3339))
		}
		if op.FinishedAt != nil {
			kv("Finished", op.FinishedAt.Format(time.RFC3339))
		}
	}
	if len(o.Status.Conditions) > 0 {
		b.WriteString("\nConditions:\n")
		for _, c := range o.Status.Conditions {
			fmt.Fprintf(&b, "  - %s: %s\n", c.Type, c.Message)
		}
	}
	if imgs := o.Status.Summary.Images; len(imgs) > 0 {
		b.WriteString("\nImages:\n")
		for _, i := range imgs {
			fmt.Fprintf(&b, "  - %s\n", i)
		}
	}
	counts := map[string]int{}
	var oos []string
	for _, r := range o.Status.Resources {
		if r.Health != nil {
			counts[r.Health.Status]++
		}
		if r.Status == argocd.SyncOutOfSync {
			oos = append(oos, fmt.Sprintf("%s %s/%s", r.Kind, r.Namespace, r.Name))
		}
	}
	fmt.Fprintf(&b, "\nResources:       %d managed", len(o.Status.Resources))
	var hk []string
	for k, n := range counts {
		hk = append(hk, fmt.Sprintf("%s=%d", k, n))
	}
	sort.Strings(hk)
	if len(hk) > 0 {
		b.WriteString(" (" + strings.Join(hk, ", ") + ")")
	}
	b.WriteString("\n")
	if len(oos) > 0 {
		b.WriteString("\nOut of sync:\n")
		for _, r := range oos {
			fmt.Fprintf(&b, "  - %s\n", r)
		}
	}
	return b.String()
}
