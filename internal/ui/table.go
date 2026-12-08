package ui

import (
	"fmt"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

// Column describes a table column.
type Column struct {
	Title    string
	Expand   int
	MaxWidth int
	Align    int
	SortKey  string // model sort column; "" = not sortable
	Wide     bool   // hidden unless wide mode is on
}

// RowSource provides virtual rows.
type RowSource interface {
	RowCount() int
	// Cell returns the text of a cell and the row colour.
	Cell(row, col int) string
	RowColor(row int) tcell.Color
	RowKey(row int) string
}

// Table is a virtual k9s-style table: only visible cells are materialised,
// so it renders 100k rows as fast as 100.
type Table struct {
	*tview.Table
	content *tableContent
	title   string
	filter  string
	marks   map[string]bool
}

type tableContent struct {
	tview.TableContentReadOnly
	t        *Table
	cols     []Column
	visible  []int // indexes into cols
	src      RowSource
	sortCol  string
	sortDesc bool
	wide     bool
}

// NewTable creates a table.
func NewTable(cols []Column) *Table {
	t := &Table{Table: tview.NewTable(), marks: map[string]bool{}}
	t.content = &tableContent{t: t, cols: cols}
	t.content.recompute()
	t.SetContent(t.content)
	t.SetFixed(1, 0)
	t.SetSelectable(true, false)
	t.SetBorder(true)
	t.SetBorderPadding(0, 0, 1, 1)
	t.SetBorderColor(colorBorder)
	t.SetSelectedStyle(tcell.StyleDefault.Reverse(true))
	t.Select(1, 0)
	return t
}

func (c *tableContent) recompute() {
	c.visible = c.visible[:0]
	for i, col := range c.cols {
		if col.Wide && !c.wide {
			continue
		}
		c.visible = append(c.visible, i)
	}
}

// SetSource sets the row source and keeps the cursor on the same row key.
func (t *Table) SetSource(src RowSource) {
	key := t.SelectedKey()
	t.content.src = src
	t.restore(key)
}

// Refresh re-reads the current source keeping the selection.
func (t *Table) Refresh() { t.SetSource(t.content.src) }

func (t *Table) restore(key string) {
	n := t.RowCount()
	row, _ := t.GetSelection()
	if key != "" && n > 0 {
		// Fast path: same position.
		if row >= 1 && row-1 < n && t.content.src.RowKey(row-1) == key {
			t.Select(row, 0)
			return
		}
		for i := 0; i < n; i++ {
			if t.content.src.RowKey(i) == key {
				t.Select(i+1, 0)
				return
			}
		}
	}
	if row < 1 {
		row = 1
	}
	if row > n {
		row = n
	}
	if row < 1 {
		row = 1
	}
	t.Select(row, 0)
}

// RowCount returns the number of data rows.
func (t *Table) RowCount() int {
	if t.content.src == nil {
		return 0
	}
	return t.content.src.RowCount()
}

// SelectedRow returns the selected data row index or -1.
func (t *Table) SelectedRow() int {
	r, _ := t.GetSelection()
	if r < 1 || r > t.RowCount() {
		return -1
	}
	return r - 1
}

// SelectedKey returns the key of the selected row.
func (t *Table) SelectedKey() string {
	r := t.SelectedRow()
	if r < 0 || t.content.src == nil {
		return ""
	}
	return t.content.src.RowKey(r)
}

// SelectKey moves the cursor to the row with key.
func (t *Table) SelectKey(key string) { t.restore(key) }

// SetSort sets the sort indicator.
func (t *Table) SetSort(col string, desc bool) {
	t.content.sortCol, t.content.sortDesc = col, desc
}

// ToggleWide toggles wide columns.
func (t *Table) ToggleWide() bool {
	t.content.wide = !t.content.wide
	t.content.recompute()
	return t.content.wide
}

// ToggleMark toggles the mark on the selected row and moves down.
func (t *Table) ToggleMark() {
	k := t.SelectedKey()
	if k == "" {
		return
	}
	if t.marks[k] {
		delete(t.marks, k)
	} else {
		t.marks[k] = true
	}
	if r, _ := t.GetSelection(); r < t.RowCount() {
		t.Select(r+1, 0)
	}
}

// ClearMarks removes all marks.
func (t *Table) ClearMarks() { t.marks = map[string]bool{} }

// Marked returns the marked keys still present in the source, or the
// selected key when nothing is marked.
func (t *Table) Marked() []string {
	var out []string
	if len(t.marks) > 0 && t.content.src != nil {
		for i := 0; i < t.RowCount(); i++ {
			if k := t.content.src.RowKey(i); t.marks[k] {
				out = append(out, k)
			}
		}
	}
	if len(out) == 0 {
		if k := t.SelectedKey(); k != "" {
			out = []string{k}
		}
	}
	return out
}

// MarkCount returns the number of marks.
func (t *Table) MarkCount() int { return len(t.marks) }

// SetTitleInfo renders a k9s style title: " Name(scope)[count] </filter> ".
func (t *Table) SetTitleInfo(name, scope string, count, total int, filter string) {
	var b strings.Builder
	fmt.Fprintf(&b, " [%s::b]%s", hex(colorTitle), name)
	if scope != "" {
		fmt.Fprintf(&b, "([%s::b]%s[%s::b])", hex(colorCounter), tview.Escape(scope), hex(colorTitle))
	}
	if count == total {
		fmt.Fprintf(&b, "[[%s::b]%d[%s::b]]", hex(colorCounter), count, hex(colorTitle))
	} else {
		fmt.Fprintf(&b, "[[%s::b]%d/%d[%s::b]]", hex(colorCounter), count, total, hex(colorTitle))
	}
	if n := len(t.marks); n > 0 {
		fmt.Fprintf(&b, " [%s::b]✓%d", hex(colorMark), n)
	}
	if filter != "" {
		fmt.Fprintf(&b, " [%s::-]<[%s::b]/%s[%s::-]>", hex(colorTitle), hex(colorCounter), tview.Escape(filter), hex(colorTitle))
	}
	b.WriteString("[-::-] ")
	t.SetTitle(b.String())
}

// ---- tview.TableContent ----------------------------------------------------

func (c *tableContent) GetRowCount() int {
	if c.src == nil {
		return 1
	}
	return c.src.RowCount() + 1
}

func (c *tableContent) GetColumnCount() int { return len(c.visible) }

func (c *tableContent) GetCell(row, column int) *tview.TableCell {
	if column < 0 || column >= len(c.visible) {
		return nil
	}
	ci := c.visible[column]
	col := c.cols[ci]
	if row == 0 {
		title := col.Title
		if col.SortKey != "" && col.SortKey == c.sortCol {
			if c.sortDesc {
				title += "↓"
			} else {
				title += "↑"
			}
		}
		return tview.NewTableCell(title).
			SetTextColor(colorHeader).SetAttributes(tcell.AttrBold).
			SetSelectable(false).SetExpansion(col.Expand).SetAlign(col.Align).SetMaxWidth(col.MaxWidth)
	}
	if c.src == nil || row-1 >= c.src.RowCount() {
		return nil
	}
	r := row - 1
	color := c.src.RowColor(r)
	text := c.src.Cell(r, ci)
	attr := tcell.AttrNone
	if c.t.marks[c.src.RowKey(r)] {
		color = colorMark
		attr = tcell.AttrBold
		if column == 0 {
			text = "✓" + text
		}
	}
	cell := tview.NewTableCell(tview.Escape(text)).SetTextColor(color).SetAttributes(attr).
		SetExpansion(col.Expand).SetAlign(col.Align).SetMaxWidth(col.MaxWidth)
	cell.SetSelectedStyle(tcell.StyleDefault.Background(color).Foreground(tcell.ColorBlack).Attributes(tcell.AttrBold))
	return cell
}
