package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
)

const maxLogLines = 20000

// LogsView streams container logs of a pod or of all pods of a workload.
type LogsView struct {
	app        *App
	appName    string
	appNs      string
	ref        argocd.ResourceRef
	tv         *tview.TextView
	containers []string
	container  string
	follow     bool
	timestamps bool
	previous   bool
	wrap       bool
	filter     string
	cancel     context.CancelFunc

	mu      sync.Mutex
	lines   []string // ring of raw lines
	pending []string
	reset   bool
	status  string
}

// NewLogsView creates the view.
func NewLogsView(a *App, app, ns string, ref argocd.ResourceRef, containers []string) *LogsView {
	v := &LogsView{app: a, appName: app, appNs: ns, ref: ref, containers: containers, follow: true}
	v.tv = tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(false).SetMaxLines(maxLogLines)
	v.tv.SetBorder(true).SetBorderColor(colorBorder).SetBorderPadding(0, 0, 1, 1)
	v.tv.SetInputCapture(v.keys)
	v.tv.SetChangedFunc(func() {})
	v.setTitle()
	return v
}

func (v *LogsView) Name() string               { return "logs" }
func (v *LogsView) Primitive() tview.Primitive { return v.tv }
func (v *LogsView) Filter() string             { return v.filter }

func (v *LogsView) Hints() []Hint {
	return []Hint{{"s", "Autoscroll"}, {"w", "Wrap"}, {"t", "Timestamps"}, {"p", "Previous"},
		{"c", "Container"}, {"x", "Clear"}, {"g/G", "Top/bottom"}, {"ctrl-r", "Restart stream"}}
}

func (v *LogsView) setTitle() {
	c := v.container
	if c == "" {
		c = "default"
	}
	flags := []string{}
	if v.follow {
		flags = append(flags, "autoscroll")
	}
	if v.timestamps {
		flags = append(flags, "timestamps")
	}
	if v.previous {
		flags = append(flags, "previous")
	}
	t := fmt.Sprintf(" [%s::b]Logs %s/%s ([%s]%s[%s]) [gray]%s", hex(colorTitle), v.ref.Kind, tview.Escape(v.ref.Name),
		hex(colorCounter), tview.Escape(c), hex(colorTitle), strings.Join(flags, " "))
	if v.filter != "" {
		t += fmt.Sprintf(" [%s]</%s>", hex(colorCounter), tview.Escape(v.filter))
	}
	if v.status != "" {
		t += " [" + hex(colorWarn) + "]" + tview.Escape(v.status)
	}
	v.tv.SetTitle(t + " ")
}

func (v *LogsView) Start() {
	if len(v.containers) == 0 {
		go v.resolveContainers()
	}
	v.restart()
}

func (v *LogsView) Stop() {
	if v.cancel != nil {
		v.cancel()
	}
}

// resolveContainers reads the container names from the live manifest.
func (v *LogsView) resolveContainers() {
	s := v.app.Session()
	ctx, cancel := context.WithTimeout(v.app.ctx, 20*time.Second)
	defer cancel()
	m, err := s.Client.GetResource(ctx, v.appName, v.appNs, v.ref)
	if err != nil {
		return
	}
	var obj struct {
		Spec struct {
			Containers []struct{ Name string } `json:"containers"`
			Template   struct {
				Spec struct {
					Containers []struct{ Name string } `json:"containers"`
				} `json:"spec"`
			} `json:"template"`
			JobTemplate struct {
				Spec struct {
					Template struct {
						Spec struct {
							Containers []struct{ Name string } `json:"containers"`
						} `json:"spec"`
					} `json:"template"`
				} `json:"spec"`
			} `json:"jobTemplate"`
		} `json:"spec"`
	}
	if json.Unmarshal([]byte(m), &obj) != nil {
		return
	}
	cs := obj.Spec.Containers
	if len(cs) == 0 {
		cs = obj.Spec.Template.Spec.Containers
	}
	if len(cs) == 0 {
		cs = obj.Spec.JobTemplate.Spec.Template.Spec.Containers
	}
	var names []string
	for _, c := range cs {
		names = append(names, c.Name)
	}
	v.app.QueueUpdateDraw(func() {
		v.containers = names
		if v.container == "" && len(names) > 1 {
			// Multi-container: the API requires an explicit container.
			v.container = names[0]
			v.restart()
		}
	})
}

func (v *LogsView) restart() {
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(v.app.ctx)
	v.cancel = cancel
	v.mu.Lock()
	v.lines, v.pending, v.reset, v.status = nil, nil, true, ""
	v.mu.Unlock()
	v.setTitle()
	s := v.app.Session()
	opts := argocd.LogOptions{Namespace: v.ref.Namespace, Container: v.container, TailLines: v.app.cfg.UI.LogTail,
		Follow: true, Previous: v.previous}
	if v.ref.Kind == "Pod" {
		opts.PodName = v.ref.Name
	} else {
		opts.Kind, opts.Group, opts.ResourceName = v.ref.Kind, v.ref.Group, v.ref.Name
	}
	multiPod := v.ref.Kind != "Pod"
	go func() {
		for ctx.Err() == nil {
			err := s.Client.PodLogs(ctx, v.appName, v.appNs, opts, func(e argocd.LogEntry) {
				line := e.Content
				if multiPod && e.PodName != "" {
					line = "[" + e.PodName + "] " + line
				}
				if e.TimeStamp != nil {
					line = e.TimeStamp.Format(time.RFC3339) + "\x00" + line
				} else {
					line = "\x00" + line
				}
				v.mu.Lock()
				v.pending = append(v.pending, line)
				v.mu.Unlock()
			})
			if ctx.Err() != nil {
				return
			}
			v.mu.Lock()
			if err != nil {
				v.status = "stream error: " + err.Error()
			} else {
				v.status = "stream closed, reconnecting…"
			}
			v.mu.Unlock()
			opts.TailLines = 0
			opts.SinceSeconds = 5
			sleepCtx(ctx, 3*time.Second)
		}
	}()
}

func (v *LogsView) format(line string) (string, bool) {
	ts, content, _ := strings.Cut(line, "\x00")
	if v.filter != "" && !strings.Contains(strings.ToLower(content), strings.ToLower(v.filter)) {
		return "", false
	}
	out := tview.Escape(content)
	if v.timestamps && ts != "" {
		out = "[gray]" + ts + "[-] " + out
	}
	if strings.HasPrefix(content, "[") {
		if i := strings.Index(content, "] "); i > 0 {
			out = strings.Replace(out, tview.Escape(content[:i+1]), "["+hex(colorFocus)+"]"+tview.Escape(content[:i+1])+"[-]", 1)
		}
	}
	return out, true
}

// Tick flushes buffered lines to the screen.
func (v *LogsView) Tick() {
	v.mu.Lock()
	pending, reset, status := v.pending, v.reset, v.status
	v.pending, v.reset = nil, false
	v.lines = append(v.lines, pending...)
	if over := len(v.lines) - maxLogLines; over > 0 {
		v.lines = append([]string(nil), v.lines[over:]...)
	}
	v.mu.Unlock()
	if reset {
		v.tv.Clear()
	}
	if len(pending) > 0 {
		var b strings.Builder
		for _, l := range pending {
			if s, ok := v.format(l); ok {
				b.WriteString(s)
				b.WriteByte('\n')
			}
		}
		_, _ = v.tv.Write([]byte(b.String()))
		if v.follow {
			v.tv.ScrollToEnd()
		}
	}
	if status != "" || reset {
		v.setTitle()
	}
}

// SetFilter filters (greps) log lines.
func (v *LogsView) SetFilter(f string) {
	v.filter = f
	v.redraw()
}

func (v *LogsView) redraw() {
	v.mu.Lock()
	lines := append([]string(nil), v.lines...)
	v.mu.Unlock()
	var b strings.Builder
	for _, l := range lines {
		if s, ok := v.format(l); ok {
			b.WriteString(s)
			b.WriteByte('\n')
		}
	}
	v.tv.SetText(b.String())
	if v.follow {
		v.tv.ScrollToEnd()
	}
	v.setTitle()
}

func (v *LogsView) keys(ev *tcell.EventKey) *tcell.EventKey {
	if ev.Key() == tcell.KeyCtrlR {
		v.restart()
		return nil
	}
	if ev.Key() != tcell.KeyRune {
		if ev.Key() == tcell.KeyUp || ev.Key() == tcell.KeyPgUp || ev.Key() == tcell.KeyHome {
			v.follow = false
			v.setTitle()
		}
		return ev
	}
	switch ev.Rune() {
	case 's':
		v.follow = !v.follow
		if v.follow {
			v.tv.ScrollToEnd()
		}
		v.setTitle()
	case 'w':
		v.wrap = !v.wrap
		v.tv.SetWrap(v.wrap)
	case 't':
		v.timestamps = !v.timestamps
		v.redraw()
	case 'p':
		v.previous = !v.previous
		v.restart()
	case 'x':
		v.mu.Lock()
		v.lines = nil
		v.mu.Unlock()
		v.tv.Clear()
	case 'c':
		if len(v.containers) < 2 {
			v.app.Flash(flashInfo, "single container")
			return nil
		}
		v.app.Choose("Container", v.containers, func(i int) {
			v.container = v.containers[i]
			v.restart()
		})
	case 'G':
		v.follow = true
		v.tv.ScrollToEnd()
		v.setTitle()
	case 'g', 'k':
		v.follow = false
		v.setTitle()
		return ev
	default:
		return ev
	}
	return nil
}
