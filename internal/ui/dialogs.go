package ui

import (
	"context"
	"fmt"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"github.com/Jack200062/ArguTUI/v2/internal/auth"
	"github.com/Jack200062/ArguTUI/v2/internal/model"
)

// arrowNav lets the arrow keys move between form fields and buttons. Left
// and right stay with input fields so the cursor can still move in the text.
func arrowNav(f *tview.Form) {
	f.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		item, button := f.GetFocusedItemIndex()
		inText := false
		if item >= 0 {
			switch f.GetFormItem(item).(type) {
			case *tview.InputField, *tview.TextArea:
				inText = true
			}
		}
		switch ev.Key() {
		case tcell.KeyDown:
			return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
		case tcell.KeyUp:
			return tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone)
		case tcell.KeyRight:
			if !inText || button >= 0 {
				return tcell.NewEventKey(tcell.KeyTab, 0, tcell.ModNone)
			}
		case tcell.KeyLeft:
			if !inText || button >= 0 {
				return tcell.NewEventKey(tcell.KeyBacktab, 0, tcell.ModNone)
			}
		}
		return ev
	})
}

func styleForm(f *tview.Form, title string) {
	arrowNav(f)
	f.SetBorder(true).SetTitle(" [::b]" + title + " ").SetTitleColor(colorTitle).SetBorderColor(colorFocus)
	f.SetButtonBackgroundColor(colorBorder).SetButtonTextColor(tcell.ColorBlack)
	f.SetButtonActivatedStyle(tcell.StyleDefault.Background(colorFocus).Foreground(tcell.ColorBlack))
	f.SetFieldBackgroundColor(tcell.ColorDarkSlateGray).SetFieldTextColor(tcell.ColorWhite)
	f.SetLabelColor(colorInfoKey)
	f.SetButtonsAlign(tview.AlignCenter)
}

// Option is a boolean option shown as a checkbox.
type Option struct {
	Label string
	Value *bool
}

// Confirm shows a dialog with a message, optional checkboxes and OK/Cancel.
func (a *App) Confirm(title, message string, opts []Option, ok func()) {
	f := tview.NewForm()
	styleForm(f, title)
	tv := tview.NewTextView().SetDynamicColors(true).SetText(message).SetWrap(true)
	f.SetItemPadding(0)
	for _, o := range opts {
		o := o
		cb := tview.NewCheckbox().SetLabel(o.Label + " ").SetChecked(*o.Value).
			SetCheckedString("[x]").SetUncheckedString("[ ]").SetChangedFunc(func(c bool) { *o.Value = c })
		f.AddFormItem(cb)
	}
	f.AddButton("OK", func() { a.closeModal(); ok() })
	f.AddButton("Cancel", func() { a.closeModal() })
	f.SetCancelFunc(func() { a.closeModal() })
	if len(opts) == 0 {
		f.SetFocus(0)
	}
	lines := len(message)/60 + 2
	flex := tview.NewFlex().SetDirection(tview.FlexRow)
	inner := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(tv, lines, 0, false).
		AddItem(f, 0, 1, true)
	inner.SetBorder(true).SetBorderColor(colorFocus).SetTitle(" [::b]" + title + " ").SetTitleColor(colorTitle)
	f.SetBorder(false)
	tv.SetBorderPadding(0, 0, 1, 1)
	flex.AddItem(inner, 0, 1, true)
	a.ShowModal(flex, 70, lines+len(opts)+6)
}

// Choose shows a list of choices.
func (a *App) Choose(title string, items []string, pick func(i int)) {
	l := tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true)
	l.SetBorder(true).SetTitle(" [::b]" + title + " ").SetBorderColor(colorFocus).SetTitleColor(colorTitle)
	l.SetSelectedBackgroundColor(colorFocus).SetSelectedTextColor(tcell.ColorBlack).SetMainTextColor(colorFg)
	for i, it := range items {
		i := i
		sc := rune(0)
		if i < 9 {
			sc = rune('1' + i)
		}
		l.AddItem(it, "", sc, func() { a.closeModal(); pick(i) })
	}
	l.SetDoneFunc(func() { a.closeModal() })
	h := len(items) + 2
	if h > 20 {
		h = 20
	}
	a.ShowModal(l, 60, h)
}

// uiPrompter implements auth.Prompter on top of the UI.
type uiPrompter struct{ app *App }

func (p *uiPrompter) Credentials(ctx context.Context, instance, username, errMsg string) (string, string, error) {
	type res struct {
		u, p string
		err  error
	}
	ch := make(chan res, 1)
	p.app.QueueUpdateDraw(func() {
		a := p.app
		f := tview.NewForm()
		styleForm(f, "Login: "+instance)
		user, pass := username, ""
		f.AddInputField("Username", username, 30, nil, func(t string) { user = t })
		f.AddPasswordField("Password", "", 30, '*', func(t string) { pass = t })
		if errMsg != "" {
			f.AddTextView("", "[red]"+tview.Escape(errMsg), 40, 1, true, false)
		}
		f.AddButton("Login", func() { a.closeModal(); ch <- res{u: user, p: pass} })
		f.AddButton("Cancel", func() { a.closeModal(); ch <- res{err: auth.ErrCancelled} })
		f.SetCancelFunc(func() { a.closeModal(); ch <- res{err: auth.ErrCancelled} })
		if username != "" {
			f.SetFocus(1)
		}
		a.ShowModal(f, 56, 11)
	})
	select {
	case r := <-ch:
		return r.u, r.p, r.err
	case <-ctx.Done():
		return "", "", ctx.Err()
	}
}

func (p *uiPrompter) SSOStarted(instance, url string) {
	p.app.QueueUpdateDraw(func() {
		a := p.app
		tv := tview.NewTextView().SetDynamicColors(true).SetWrap(true)
		tv.SetBorder(true).SetTitle(" [::b]SSO login: " + instance + " ").SetBorderColor(colorFocus).SetTitleColor(colorTitle)
		tv.SetBorderPadding(1, 1, 2, 2)
		tv.SetText(fmt.Sprintf("[white]A browser window was opened for single sign-on.\nIf it did not open, visit:\n\n[%s]%s\n\n[gray]Waiting for the callback on localhost:%d… (esc to hide)",
			hex(colorFocus), tview.Escape(url), auth.SSOCallbackPort))
		tv.SetDoneFunc(func(tcell.Key) { a.closeModal() })
		a.ShowModal(tv, 80, 14)
	})
}

var sortByName = model.SortSpec{Column: "name"}

func nameQuery(s string) model.Query {
	if s == "" {
		return model.Query{}
	}
	return model.ParseQuery("name:" + s)
}
