// Package ui implements the k9s inspired terminal user interface.
package ui

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/config"
	"github.com/Jack200062/ArguTUI/v2/internal/argocd"
	"github.com/Jack200062/ArguTUI/v2/internal/auth"
)

// Hint is a key hint shown in the header.
type Hint struct {
	Key  string
	Desc string
}

// View is a screen in the navigation stack.
type View interface {
	// Name is shown in the breadcrumbs.
	Name() string
	Primitive() tview.Primitive
	Hints() []Hint
	// Start is called when the view becomes active, Stop when it is popped.
	Start()
	Stop()
	// Tick is called periodically while the view is on top.
	Tick()
}

// Filterable views support "/" filtering.
type Filterable interface {
	SetFilter(string)
	Filter() string
}

// Options configure the App.
type Options struct {
	Config      *config.Config
	Version     string
	Instance    string // instance to open (overrides defaultInstance)
	Command     string // initial command, e.g. "apps proj:foo"
	ReadOnly    bool
	Screen      tcell.Screen // for tests
	AuthStore   auth.Store
	OpenBrowser func(string) error
	HTTPTimeout time.Duration
}

// App is the root of the UI.
type App struct {
	*tview.Application
	opts   Options
	cfg    *config.Config
	ctx    context.Context
	cancel context.CancelFunc

	root   *tview.Flex
	header *tview.Flex
	info   *tview.TextView
	menu   *tview.TextView
	logo   *tview.TextView
	prompt *tview.InputField
	pages  *tview.Pages
	crumbs *tview.TextView
	flash  *tview.TextView
	body   *tview.Flex

	stack      []View
	promptMode rune // 0, ':' or '/'
	promptPrev string
	cmdHistory []string
	histIdx    int

	mu        sync.Mutex
	session   *Session
	flashSeq  int
	modalOpen bool
	screen    tcell.Screen
	ops       map[string]time.Time // app key -> time an operation was requested
}

// New creates the application.
func New(opts Options) *App {
	applyTheme()
	ctx, cancel := context.WithCancel(context.Background())
	a := &App{Application: tview.NewApplication(), opts: opts, cfg: opts.Config, ctx: ctx, cancel: cancel}
	if opts.Screen != nil {
		a.SetScreen(opts.Screen)
	}
	if a.opts.AuthStore == nil {
		a.opts.AuthStore = auth.DefaultStore()
	}
	a.ops = map[string]time.Time{}
	a.build()
	a.SetBeforeDrawFunc(func(s tcell.Screen) bool { a.screen = s; return false })
	if opts.Config.UI.Mouse {
		a.EnableMouse(true)
	}
	return a
}

// Copy puts text on the clipboard using OSC 52 (works over SSH in most terminals).
func (a *App) Copy(text string) {
	if a.screen == nil {
		return
	}
	a.screen.SetClipboard([]byte(text))
	a.Flash(flashInfo, "Copied %q to clipboard", truncate(text, 60))
}

// TrackOp reports the result of an operation on the application once it
// finishes. Must be called on the UI goroutine.
func (a *App) TrackOp(key string) { a.ops[key] = time.Now().Add(-2 * time.Second) }

func (a *App) checkOps() {
	s := a.Session()
	if s == nil || len(a.ops) == 0 {
		return
	}
	for key, since := range a.ops {
		it := s.Store.Get(key)
		if it == nil || time.Since(since) > 30*time.Minute {
			delete(a.ops, key)
			continue
		}
		op := it.App.Status.OperationState
		if op == nil || op.StartedAt == nil || op.StartedAt.Before(since) || op.FinishedAt == nil {
			continue
		}
		delete(a.ops, key)
		switch op.Phase {
		case "Succeeded":
			a.Flash(flashInfo, "%s: operation succeeded (%s)", it.App.Metadata.Name, truncate(op.Message, 80))
		default:
			a.Flash(flashErr, "%s: operation %s: %s", it.App.Metadata.Name, op.Phase, truncate(op.Message, 120))
		}
	}
}

func (a *App) build() {
	a.info = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.menu = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.logo = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.logo.SetText(logoText())
	a.header = tview.NewFlex().
		AddItem(a.info, 46, 0, false).
		AddItem(a.menu, 0, 1, false)
	if !a.cfg.UI.NoLogo {
		a.header.AddItem(a.logo, logoWidth+1, 0, false)
	}
	a.prompt = tview.NewInputField().SetFieldBackgroundColor(tcell.ColorDefault).SetFieldTextColor(colorHeader)
	a.prompt.SetBorder(true).SetBorderColor(colorPromptBdr).SetBorderPadding(0, 0, 1, 1)
	a.prompt.SetDoneFunc(a.promptDone)
	a.prompt.SetChangedFunc(a.promptChanged)
	a.prompt.SetAutocompleteFunc(a.autocomplete)
	a.prompt.SetAutocompletedFunc(func(text string, _ int, source int) bool {
		a.prompt.SetText(text)
		if source == tview.AutocompletedEnter {
			a.promptDone(tcell.KeyEnter)
		}
		return source != tview.AutocompletedNavigate
	})
	a.prompt.SetAutocompleteStyles(tcell.ColorDarkBlue, tcell.StyleDefault.Foreground(colorFg).Background(tcell.ColorDarkBlue),
		tcell.StyleDefault.Foreground(tcell.ColorBlack).Background(colorFocus))
	a.prompt.SetInputCapture(a.promptKeys)
	a.pages = tview.NewPages()
	a.crumbs = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.flash = tview.NewTextView().SetDynamicColors(true).SetWrap(false)
	a.body = tview.NewFlex().SetDirection(tview.FlexRow)
	a.root = tview.NewFlex().SetDirection(tview.FlexRow)
	a.layout()
	a.SetRoot(a.root, true)
	a.SetInputCapture(a.globalKeys)
}

func (a *App) layout() {
	a.root.Clear()
	if !a.cfg.UI.Headless {
		a.root.AddItem(a.header, 7, 0, false)
	}
	if a.promptMode != 0 {
		a.root.AddItem(a.prompt, 3, 0, true)
	}
	a.root.AddItem(a.pages, 0, 1, a.promptMode == 0)
	a.root.AddItem(a.crumbs, 1, 0, false)
	a.root.AddItem(a.flash, 1, 0, false)
}

const logoWidth = 36

func logoText() string {
	// figlet "small" font; all lines have the same width so they stay aligned.
	lines := []string{
		"   _                _____ _   _ ___ ",
		"  /_\\  _ _ __ _ _  |_   _| | | |_ _|",
		" / _ \\| '_/ _` | || || | | |_| || | ",
		"/_/ \\_\\_| \\__, |\\_,_||_|  \\___/|___|",
		"          |___/                     ",
		"                         for Argo CD",
	}
	return "[" + hex(colorLogo) + "::b]" + strings.Join(lines, "\n")
}

// Run starts the UI.
func (a *App) Run() error {
	go a.ticker()
	go a.QueueUpdateDraw(a.boot)
	err := a.Application.Run()
	a.cancel()
	if s := a.Session(); s != nil {
		s.Stop()
	}
	return err
}

// Stop stops the application.
func (a *App) Quit() {
	a.cancel()
	a.Stop()
}

func (a *App) boot() {
	name := a.opts.Instance
	if name == "" {
		name = a.cfg.DefaultInstance
	}
	var inst *config.Instance
	if name != "" {
		inst = a.cfg.Find(name)
		if inst == nil {
			a.Flash(flashErr, "unknown instance %q", name)
		}
	} else if len(a.cfg.Instances) == 1 {
		inst = a.cfg.Instances[0]
	} else if last := loadState().LastContext; last != "" {
		inst = a.cfg.Find(last)
	}
	if inst == nil {
		a.Push(NewContextsView(a))
		return
	}
	a.Connect(inst)
}

// Session returns the active session (may be nil).
func (a *App) Session() *Session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.session
}

// ReadOnly reports whether mutating actions are disabled.
func (a *App) ReadOnly() bool {
	if a.opts.ReadOnly {
		return true
	}
	s := a.Session()
	return s != nil && s.Inst.ReadOnly
}

// Connect switches to an instance: authenticates, starts the session and
// shows the application list.
func (a *App) Connect(inst *config.Instance) {
	if old := a.Session(); old != nil {
		old.Stop()
	}
	a.mu.Lock()
	a.session = nil
	a.mu.Unlock()
	a.updateInfo()
	a.Flash(flashInfo, "Connecting to %s (%s)…", inst.Name, inst.Url)
	go func() {
		client, err := argocd.New(argocd.Options{Server: inst.Url, Insecure: inst.InsecureSkipVerify,
			GRPCWebRootPath: inst.GRPCWebRootPath, Headers: inst.Headers, Timeout: a.opts.HTTPTimeout})
		if err != nil {
			a.QueueUpdateDraw(func() { a.connectFailed(inst, err) })
			return
		}
		authn := &auth.Authenticator{Instance: inst, Client: client, Store: a.opts.AuthStore,
			Prompter: &uiPrompter{app: a}, OpenBrowser: a.opts.OpenBrowser}
		force := false
		for attempt := 0; attempt < 2; attempt++ {
			tok, err := authn.Login(a.ctx, force)
			if err != nil {
				a.QueueUpdateDraw(func() { a.connectFailed(inst, err) })
				return
			}
			client.SetToken(tok)
			s := NewSession(inst, client, a.cfg.UI.RefreshRate)
			err = s.Start(a.ctx)
			if err != nil && argocd.IsUnauthorized(err) && inst.LoginType != config.LOGIN_TYPE_TOKEN && !force {
				// Cached session rejected: log in again.
				_ = authn.Logout()
				force = true
				continue
			}
			if err != nil {
				a.QueueUpdateDraw(func() { a.connectFailed(inst, err) })
				return
			}
			s.OnAuthError = func() {
				a.QueueUpdateDraw(func() {
					a.Flash(flashErr, "Session expired or unauthorized. Use :ctx to log in again.")
				})
			}
			a.QueueUpdateDraw(func() {
				a.mu.Lock()
				a.session = s
				a.mu.Unlock()
				a.closeModal()
				a.Flash(flashInfo, "Connected to %s: %d applications", inst.Name, s.Store.Len())
				saveState(uiState{LastContext: inst.Name})
				a.Reset(NewAppsView(a, a.cfg.UI.DefaultFilter))
				if c := a.opts.Command; c != "" {
					a.opts.Command = ""
					a.runCommand(c)
				}
				a.updateInfo()
			})
			return
		}
	}()
}

func (a *App) connectFailed(inst *config.Instance, err error) {
	a.closeModal()
	slog.Error("connect failed", "instance", inst.Name, "err", err)
	a.Flash(flashErr, "%s: %v", inst.Name, err)
	if len(a.stack) == 0 || a.stack[len(a.stack)-1].Name() != "contexts" {
		a.Reset(NewContextsView(a))
	}
}

// ---- navigation ------------------------------------------------------------

// Push shows a view on top of the stack.
func (a *App) Push(v View) {
	name := fmt.Sprintf("v%d", len(a.stack))
	a.stack = append(a.stack, v)
	a.pages.AddAndSwitchToPage(name, v.Primitive(), true)
	v.Start()
	a.SetFocus(v.Primitive())
	a.refreshChrome()
}

// Pop removes the top view.
func (a *App) Pop() {
	if len(a.stack) <= 1 {
		return
	}
	top := a.stack[len(a.stack)-1]
	top.Stop()
	a.pages.RemovePage(fmt.Sprintf("v%d", len(a.stack)-1))
	a.stack = a.stack[:len(a.stack)-1]
	cur := a.stack[len(a.stack)-1]
	a.pages.SwitchToPage(fmt.Sprintf("v%d", len(a.stack)-1))
	cur.Tick()
	a.SetFocus(cur.Primitive())
	a.refreshChrome()
}

// Reset replaces the whole stack with v.
func (a *App) Reset(v View) {
	for i := len(a.stack) - 1; i >= 0; i-- {
		a.stack[i].Stop()
		a.pages.RemovePage(fmt.Sprintf("v%d", i))
	}
	a.stack = nil
	a.Push(v)
}

// Top returns the active view.
func (a *App) Top() View {
	if len(a.stack) == 0 {
		return nil
	}
	return a.stack[len(a.stack)-1]
}

func (a *App) refreshChrome() {
	a.updateMenu()
	a.updateCrumbs()
	a.updateInfo()
}

func (a *App) updateCrumbs() {
	var b strings.Builder
	for i, v := range a.stack {
		bg := colorCrumbBg
		if i == len(a.stack)-1 {
			bg = colorCrumbLast
		}
		fmt.Fprintf(&b, "[black:%s:b] <%s> [-:-:-] ", hex(bg), tview.Escape(v.Name()))
	}
	a.crumbs.SetText(b.String())
}

func (a *App) updateMenu() {
	v := a.Top()
	if v == nil {
		a.menu.SetText("")
		return
	}
	hints := append([]Hint{}, v.Hints()...)
	hints = append(hints, Hint{":", "Command"}, Hint{"/", "Filter"}, Hint{"?", "Help"}, Hint{"esc", "Back"})
	const rows = 6
	cols := (len(hints) + rows - 1) / rows
	widths := make([]int, cols)
	for i, h := range hints {
		c := i / rows
		if w := len(h.Key) + 3 + len(h.Desc) + 2; w > widths[c] {
			widths[c] = w
		}
	}
	lines := make([]string, rows)
	for i, h := range hints {
		c, r := i/rows, i%rows
		kc := colorKey
		if len(h.Key) == 1 && h.Key[0] >= '0' && h.Key[0] <= '9' {
			kc = colorNumKey
		}
		cell := fmt.Sprintf("[%s::b]<%s>[-::-] [%s]%s", hex(kc), tview.Escape(h.Key), "white", h.Desc)
		pad := widths[c] - (len(h.Key) + 3 + len(h.Desc))
		lines[r] += cell + strings.Repeat(" ", pad)
	}
	a.menu.SetText(strings.Join(lines, "\n"))
}

func (a *App) updateInfo() {
	kv := func(k, v string) string {
		return fmt.Sprintf("[%s::b]%-9s[%s::b]%s\n", hex(colorInfoKey), k+":", hex(colorInfoVal), tview.Escape(v))
	}
	var b strings.Builder
	s := a.Session()
	if s == nil {
		b.WriteString(kv("Context", "n/a"))
		b.WriteString(kv("Server", "n/a"))
	} else {
		user, ver := s.Info()
		st, err := s.State()
		ro := ""
		if a.ReadOnly() {
			ro = " [RO]"
		}
		b.WriteString(kv("Context", s.Inst.Name+ro))
		b.WriteString(kv("Server", truncate(strings.TrimPrefix(s.Client.BaseURL(), "https://"), 34)))
		if user == "" {
			user = "n/a"
		}
		b.WriteString(kv("User", user))
		if ver == "" {
			ver = "n/a"
		}
		b.WriteString(kv("Argo CD", truncate(ver, 34)))
		stats := s.Store.Stats()
		b.WriteString(fmt.Sprintf("[%s::b]%-9s[%s::b]%d [%s]♥%d [%s]✖%d [%s]↻%d\n", hex(colorInfoKey), "Apps:", hex(colorInfoVal), stats.Total,
			hex(colorOK), stats.Health[argocd.HealthHealthy], hex(colorError), stats.Health[argocd.HealthDegraded]+stats.Health[argocd.HealthMissing],
			hex(colorOutOfSync), stats.Sync[argocd.SyncOutOfSync]))
		stTxt := st
		if err != nil && st != "watching" {
			stTxt = st + ": " + err.Error()
		}
		b.WriteString(kv("Sync", truncate(stTxt, 34)))
	}
	b.WriteString(kv("ArguTUI", a.opts.Version))
	a.info.SetText(strings.TrimRight(b.String(), "\n"))
}

// ---- flash -----------------------------------------------------------------

const (
	flashInfo = iota
	flashWarn
	flashErr
)

// Flash shows a transient message. Must be called on the UI goroutine.
func (a *App) Flash(level int, format string, args ...interface{}) {
	msg := fmt.Sprintf(format, args...)
	color, icon := "navajowhite", "😎 "
	switch level {
	case flashWarn:
		color, icon = hex(colorWarn), "⚠ "
	case flashErr:
		color, icon = hex(colorError), "💥 "
		slog.Warn("flash", "msg", msg)
	}
	a.flashSeq++
	seq := a.flashSeq
	a.flash.SetText(fmt.Sprintf("[%s::b]%s%s", color, icon, tview.Escape(strings.ReplaceAll(msg, "\n", " "))))
	go func() {
		time.Sleep(6 * time.Second)
		a.QueueUpdateDraw(func() {
			if a.flashSeq == seq {
				a.flash.SetText("")
			}
		})
	}()
}

// FlashAsync is Flash from any goroutine.
func (a *App) FlashAsync(level int, format string, args ...interface{}) {
	a.QueueUpdateDraw(func() { a.Flash(level, format, args...) })
}

// ---- background ------------------------------------------------------------

func (a *App) ticker() {
	t := time.NewTicker(400 * time.Millisecond)
	defer t.Stop()
	n := 0
	for {
		select {
		case <-a.ctx.Done():
			return
		case <-t.C:
			n++
			a.QueueUpdateDraw(func() {
				if v := a.Top(); v != nil && !a.modalOpen {
					v.Tick()
				}
				a.checkOps()
				if n%5 == 0 {
					a.updateInfo()
				}
			})
		}
	}
}

// Go runs fn in the background with a timeout and reports errors in the
// flash bar; done runs on the UI goroutine afterwards.
func (a *App) Go(what string, fn func(ctx context.Context) error, done func()) {
	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 2*time.Minute)
		defer cancel()
		err := fn(ctx)
		a.QueueUpdateDraw(func() {
			if err != nil {
				a.Flash(flashErr, "%s failed: %v", what, err)
			} else if done != nil {
				done()
			}
		})
	}()
}

// ---- keys ------------------------------------------------------------------

func (a *App) globalKeys(ev *tcell.EventKey) *tcell.EventKey {
	if a.promptMode != 0 || a.modalOpen {
		if ev.Key() == tcell.KeyCtrlC {
			a.Quit()
			return nil
		}
		return ev
	}
	switch ev.Key() {
	case tcell.KeyCtrlC:
		a.Quit()
		return nil
	case tcell.KeyEsc:
		if f, ok := a.Top().(Filterable); ok && f.Filter() != "" {
			f.SetFilter("")
			a.updateCrumbs()
			return nil
		}
		a.Pop()
		return nil
	case tcell.KeyRune:
		switch ev.Rune() {
		case ':':
			a.openPrompt(':', "")
			return nil
		case '/':
			if f, ok := a.Top().(Filterable); ok {
				a.openPrompt('/', f.Filter())
				return nil
			}
		case '?':
			if _, ok := a.Top().(*HelpView); !ok {
				a.Push(NewHelpView(a))
			}
			return nil
		case 'q':
			if len(a.stack) <= 1 {
				a.Quit()
			} else {
				a.Pop()
			}
			return nil
		}
	}
	return ev
}

// ---- prompt ----------------------------------------------------------------

func (a *App) openPrompt(mode rune, text string) {
	a.promptMode = mode
	label := "🐶> "
	if mode == '/' {
		label = "🔍 /"
		a.prompt.SetBorderColor(colorCounter)
	} else {
		a.prompt.SetBorderColor(colorPromptBdr)
	}
	a.prompt.SetLabel(label).SetLabelColor(colorFocus)
	a.promptPrev = text
	a.histIdx = len(a.cmdHistory)
	a.prompt.SetText(text)
	a.layout()
	a.SetFocus(a.prompt)
}

func (a *App) closePrompt() {
	a.promptMode = 0
	a.layout()
	if v := a.Top(); v != nil {
		a.SetFocus(v.Primitive())
	}
	a.updateCrumbs()
}

func (a *App) promptKeys(ev *tcell.EventKey) *tcell.EventKey {
	if a.promptMode == ':' {
		switch ev.Key() {
		case tcell.KeyUp:
			if a.histIdx > 0 {
				a.histIdx--
				a.prompt.SetText(a.cmdHistory[a.histIdx])
			}
			return nil
		case tcell.KeyDown:
			if a.histIdx < len(a.cmdHistory)-1 {
				a.histIdx++
				a.prompt.SetText(a.cmdHistory[a.histIdx])
			} else {
				a.histIdx = len(a.cmdHistory)
				a.prompt.SetText("")
			}
			return nil
		}
	}
	return ev
}

func (a *App) promptChanged(text string) {
	if a.promptMode == '/' {
		if f, ok := a.Top().(Filterable); ok {
			f.SetFilter(text)
		}
	}
}

func (a *App) promptDone(key tcell.Key) {
	mode := a.promptMode
	text := strings.TrimSpace(a.prompt.GetText())
	switch key {
	case tcell.KeyEscape:
		if mode == '/' {
			if f, ok := a.Top().(Filterable); ok {
				f.SetFilter(a.promptPrev)
			}
		}
		a.closePrompt()
	case tcell.KeyEnter, tcell.KeyTab:
		if key == tcell.KeyTab {
			return
		}
		a.closePrompt()
		if mode == ':' && text != "" {
			if len(a.cmdHistory) == 0 || a.cmdHistory[len(a.cmdHistory)-1] != text {
				a.cmdHistory = append(a.cmdHistory, text)
			}
			a.runCommand(text)
		}
	}
}

// commands maps command names (and aliases) to handlers.
type command struct {
	names []string
	desc  string
	run   func(a *App, args string)
	needs bool // requires a session
}

var commands []command

func init() {
	commands = []command{
		{[]string{"apps", "app", "applications", "a"}, "Applications (optional filter)", func(a *App, args string) { a.Reset(NewAppsView(a, args)) }, true},
		{[]string{"projects", "proj", "appprojects"}, "Projects", func(a *App, _ string) { a.Push(NewProjectsView(a)) }, true},
		{[]string{"clusters", "cluster", "cl"}, "Clusters", func(a *App, _ string) { a.Push(NewClustersView(a)) }, true},
		{[]string{"appsets", "applicationsets", "as"}, "ApplicationSets", func(a *App, _ string) { a.Push(NewAppSetsView(a)) }, true},
		{[]string{"repos", "repositories", "repo"}, "Repositories", func(a *App, _ string) { a.Push(NewReposView(a)) }, true},
		{[]string{"contexts", "context", "ctx", "instances"}, "Switch Argo CD instance (ctx <name>)", func(a *App, args string) {
			if args != "" {
				if inst := a.cfg.Find(args); inst != nil {
					a.Connect(inst)
					return
				}
				a.Flash(flashErr, "unknown context %q", args)
				return
			}
			a.Push(NewContextsView(a))
		}, false},
		{[]string{"res", "resources", "app-resources"}, "Resources of an application (res <app>)", func(a *App, args string) {
			s := a.Session()
			for _, it := range s.Store.Select(nameQuery(args), sortByName) {
				if it.App.Metadata.Name == args {
					a.Push(NewResourcesView(a, it.App.Metadata.Name, it.App.Metadata.Namespace))
					return
				}
			}
			a.Flash(flashErr, "application %q not found", args)
		}, true},
		{[]string{"logout"}, "Forget the cached session of the current context", func(a *App, _ string) {
			if s := a.Session(); s != nil {
				_ = a.opts.AuthStore.Delete(s.Inst.Name)
				a.Flash(flashInfo, "Session of %s removed", s.Inst.Name)
			}
		}, false},
		{[]string{"help", "h"}, "Help", func(a *App, _ string) { a.Push(NewHelpView(a)) }, false},
		{[]string{"quit", "q", "q!", "exit"}, "Quit", func(a *App, _ string) { a.Quit() }, false},
	}
}

func (a *App) runCommand(line string) {
	name, args, _ := strings.Cut(strings.TrimSpace(line), " ")
	name = strings.ToLower(name)
	args = strings.TrimSpace(args)
	for _, c := range commands {
		for _, n := range c.names {
			if n == name {
				if c.needs && a.Session() == nil {
					a.Flash(flashErr, "not connected: pick a context first (:ctx)")
					return
				}
				c.run(a, args)
				return
			}
		}
	}
	// "ctx-name" shortcut: allow typing a context name directly.
	if inst := a.cfg.Find(line); inst != nil {
		a.Connect(inst)
		return
	}
	a.Flash(flashErr, "unknown command %q (try :help)", line)
}

func (a *App) autocomplete(text string) []string {
	if a.promptMode != ':' || text == "" {
		return nil
	}
	low := strings.ToLower(text)
	var out []string
	if name, rest, ok := strings.Cut(low, " "); ok {
		switch name {
		case "ctx", "context", "contexts":
			for _, i := range a.cfg.Instances {
				if strings.HasPrefix(strings.ToLower(i.Name), rest) {
					out = append(out, name+" "+i.Name)
				}
			}
		case "res", "resources":
			if s := a.Session(); s != nil && rest != "" {
				for _, it := range s.Store.Select(nameQuery(rest), sortByName) {
					out = append(out, name+" "+it.App.Metadata.Name)
					if len(out) >= 15 {
						break
					}
				}
			}
		}
		return out
	}
	for _, c := range commands {
		if strings.HasPrefix(c.names[0], low) {
			out = append(out, c.names[0])
		}
	}
	sort.Strings(out)
	return out
}

// ---- modals ----------------------------------------------------------------

// ShowModal displays p centered on top of the current view.
func (a *App) ShowModal(p tview.Primitive, width, height int) {
	grid := tview.NewGrid().SetColumns(0, width, 0).SetRows(0, height, 0).AddItem(p, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("modal", grid, true, true)
	a.modalOpen = true
	a.SetFocus(p)
}

func (a *App) closeModal() {
	if a.pages.HasPage("modal") {
		a.pages.RemovePage("modal")
	}
	a.modalOpen = false
	if v := a.Top(); v != nil {
		a.pages.SwitchToPage(fmt.Sprintf("v%d", len(a.stack)-1))
		a.SetFocus(v.Primitive())
	}
}
