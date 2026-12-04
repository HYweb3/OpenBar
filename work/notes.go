package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// Per-symbol Chart Notes / Trade Journal: persistent timestamped notes stamped
// with price and interval, plus AI/agent-authored notes from the local API.

type chartNote struct {
	ID        int64   `json:"id"`
	Text      string  `json:"text"`
	Price     float64 `json:"price,omitempty"`
	Interval  string  `json:"interval,omitempty"`
	Author    string  `json:"author,omitempty"`
	CreatedAt int64   `json:"createdAt"`
}

func (n chartNote) valid() bool {
	return strings.TrimSpace(n.Text) != ""
}

var notesIcon = svg("<rect x='3' y='2' width='10' height='12' rx='1.5'/><path d='M5.5 5.5h5M5.5 8.5h5M5.5 11.5h3'/>")

func maxNoteID(all map[string][]chartNote) (id int64) {
	for _, ns := range all {
		for _, n := range ns {
			id = max(id, n.ID)
		}
	}
	return id
}

func (a *application) openNotes() {
	a.notesOpen = true
	a.notesFocus = true
}

func (a *application) notesCount(sym string) int {
	return len(a.set.Notes[sym])
}

func (a *application) totalNotesCount() (n int) {
	for _, ns := range a.set.Notes {
		n += len(ns)
	}
	return n
}

// addNote appends a timestamped note for sym (defaulting to the active chart's
// symbol), stamping current price and interval when available, and persists it.
func (a *application) addNote(sym, text, author string) (chartNote, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return chartNote{}, false
	}
	cl := a.activeCell()
	sym = strings.TrimSpace(sym)
	if sym == "" {
		sym = cl.symbol
	}
	var price float64
	var iv string
	for _, c := range a.cells {
		if c.symbol == sym {
			iv = c.interval
			if live := c.live(); len(live) > 0 {
				price = live[len(live)-1].C
			}
			break
		}
	}
	if price <= 0 {
		if q, ok := a.quotes[sym]; ok && q.Last > 0 {
			price = q.Last
		}
	}
	a.noteID++
	note := chartNote{
		ID:        a.noteID,
		Text:      text,
		Price:     price,
		Interval:  iv,
		Author:    strings.TrimSpace(author),
		CreatedAt: time.Now().UnixMilli(),
	}
	if a.set.Notes == nil {
		a.set.Notes = map[string][]chartNote{}
	}
	a.set.Notes[sym] = append(slices.Clone(a.set.Notes[sym]), note)
	a.save()
	return note, true
}

// deleteNote removes the note with id under sym and persists settings.
func (a *application) deleteNote(sym string, id int64) bool {
	if sym != "" {
		ns := a.set.Notes[sym]
		i := slices.IndexFunc(ns, func(n chartNote) bool { return n.ID == id })
		if i < 0 {
			return false
		}
		next := slices.Delete(slices.Clone(ns), i, i+1)
		if len(next) == 0 {
			delete(a.set.Notes, sym)
		} else {
			a.set.Notes[sym] = next
		}
		a.save()
		return true
	}
	for s, ns := range a.set.Notes {
		if slices.ContainsFunc(ns, func(n chartNote) bool { return n.ID == id }) {
			return a.deleteNote(s, id)
		}
	}
	return false
}

type noteEntry struct {
	sym  string
	note chartNote
}

func (a *application) sortedNotes(all bool, sym string) []noteEntry {
	var out []noteEntry
	if all {
		for s, ns := range a.set.Notes {
			for _, n := range ns {
				out = append(out, noteEntry{sym: s, note: n})
			}
		}
	} else {
		for _, n := range a.set.Notes[sym] {
			out = append(out, noteEntry{sym: sym, note: n})
		}
	}
	slices.SortFunc(out, func(x, y noteEntry) int {
		if c := cmp.Compare(y.note.CreatedAt, x.note.CreatedAt); c != 0 {
			return c
		}
		return cmp.Compare(y.note.ID, x.note.ID)
	})
	return out
}

func (a *application) noteTime(ms int64) string {
	loc := a.set.Chart.loc()
	at := time.UnixMilli(ms).In(loc)
	return at.Format(a.set.Chart.DateFormat) + " " + clockText(at, a.set.Chart.Clock12)
}

func (a *application) notesDialog(c *ui.Context, t *ui.Theme, k palette) {
	if !a.notesOpen {
		return
	}
	_, wh := c.Size()
	cl := a.activeCell()
	ui.DialogBase(c.Key("notes-dialog"), &a.notesOpen, func(backdrop, panel ui.Element) {
		backdrop.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(640).Height(min(640, wh-48)).Radius(10).Background(k.bg).Border(1, k.line).
			Shadow(0, 12, 40, 0, ui.RGBA(0, 0, 0, 0.35)).Label(lang.T("交易笔记"))
		ui.Column(c).FillWidth().FillHeight().Children(func() {
			dialogHeader(c, t, k, "交易笔记", "关闭笔记", func() { a.notesOpen = false })

			// Active symbol subtitle + filter toggle pills.
			ui.Row(c.Key("notes-sub")).FillWidth().Shrink(0).Padding(0, 20, 12, 20).Gap(10).AlignItems(ui.Center).Children(func() {
				a.symIcon(c, cl.symbol, 20)
				base, _ := a.names(cl.symbol)
				ui.RichText(c,
					ui.Span{Text: base, Size: 14, Weight: 600, Color: t.Text},
					ui.Span{Text: a.after(cl.symbol), Size: 12, Color: t.TextMuted},
				).SingleLine().MinWidth(0).Shrink(1)
				if last, _, _, ok, _ := a.lastPrice(); ok {
					ui.Text(c, a.commaPrice(cl.symbol, last)).FontSize(12.5).FontWeight(500).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine().Shrink(0)
				}
				if iv, ok := intervalOf(cl.interval); ok {
					pill(c, iv.name(), t.TextMuted, 18)
				}
				ui.Box(c).Grow(1)
				a.notesFilterPill(c, t, k, "notes-cur", "当前品种", a.notesCount(cl.symbol), !a.set.NotesAll, func() { a.set.NotesAll = false; a.save() })
				a.notesFilterPill(c, t, k, "notes-all", "全部品种", a.totalNotesCount(), a.set.NotesAll, func() { a.set.NotesAll = true; a.save() })
			})

			// Note composer row.
			ui.Row(c.Key("notes-composer")).FillWidth().Shrink(0).Padding(0, 20, 14, 20).Gap(8).AlignItems(ui.Center).Children(func() {
				in := ui.TextInput(c.Key("notes-input"), &a.notesInput).Grow(1).MinWidth(0).Height(34).FontSize(13).
					Background(k.field).Placeholder(lang.T("记录交易思路、入场理由或复盘…")).Label(lang.T("笔记内容"))
				if a.notesFocus {
					in.Focus()
					a.notesFocus = false
				}
				addBtn := ui.PrimaryButton(c.Key("notes-add"), lang.T("添加笔记")).Label(lang.T("添加笔记"))
				if in.Submitted() || addBtn.Clicked() {
					text := a.notesInput
					sym := cl.symbol
					a.later = append(a.later, func() {
						if _, ok := a.addNote(sym, text, ""); ok {
							a.notesInput = ""
						}
					})
				}
			})

			ui.Box(c).FillWidth().Height(1).Shrink(0).Background(k.line)

			// Scrollable newest-first list.
			entries := a.sortedNotes(a.set.NotesAll, cl.symbol)
			if len(entries) == 0 {
				ui.Column(c).Grow(1).FillWidth().AlignItems(ui.Center).Justify(ui.Center).Padding(24).Gap(6).Children(func() {
					ui.Icon(c, notesIcon).Size(28, 28).TextColor(t.TextMuted.Alpha(0.5))
					ui.Text(c, lang.T("还没有交易笔记")).FontSize(14).FontWeight(600).TextColor(t.Text)
					ui.Text(c, lang.T("在上方输入思路并按回车保存，会自动记录当前价格与周期")).FontSize(12).TextColor(t.TextMuted).TextAlign(ui.Center)
				})
				return
			}
			ui.Scroll(c.Key("notes-list")).Grow(1).FillWidth().MinHeight(0).Children(func() {
				ui.Column(c).FillWidth().Padding(4, 0, 16, 0).Children(func() {
					for _, e := range entries {
						a.noteRow(c, t, k, e)
					}
				})
			})
		})
	})
}

func (a *application) notesFilterPill(c *ui.Context, t *ui.Theme, k palette, key, label string, count int, chosen bool, onClick func()) {
	lbl := lang.T(label)
	b := ui.ButtonBase(c.Key(key)).Height(26).PaddingX(10).Center().Radius(13).Cursor(ui.CursorPointer).Label(lbl)
	ink, cntCol := t.TextMuted, k.muted
	switch {
	case chosen:
		b.Background(k.chosen).Border(1, k.accent.Alpha(0.6))
		ink, cntCol = k.accent, k.accent.Alpha(0.85)
	case b.Hovered():
		b.Background(k.hover).Border(1, k.line)
		ink = t.Text
	default:
		b.Background(k.field).Border(1, k.line)
	}
	if b.Children(func() {
		ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
			fixedText(c, ui.Span{Text: lbl, Size: 12, Weight: 500, Color: ink})
			if count > 0 {
				fixedText(c, ui.Span{Text: strconv.Itoa(count), Size: 11, Weight: 500, Color: cntCol, Features: "tnum"})
			}
		})
	}).Clicked() {
		onClick()
	}
}

func (a *application) noteRow(c *ui.Context, t *ui.Theme, k palette, e noteEntry) {
	id := strconv.FormatInt(e.note.ID, 10)
	ui.Column(c.Key("note-row-"+id)).FillWidth().Shrink(0).Padding(12, 16, 12, 20).Gap(6).
		BorderWidth(0, 0, 1, 0).BorderColor(k.line.Alpha(0.6)).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if a.set.NotesAll {
				symBtn := ui.Row(c.Key("note-sym-" + id)).Height(24).PaddingX(6).Gap(5).Radius(4).AlignItems(ui.Center).
					Cursor(ui.CursorPointer).Background(k.field).Label(lang.F("切换到 %s", a.alertName(e.sym)))
				if symBtn.Hovered() {
					symBtn.Background(k.hover)
				}
				if symBtn.Children(func() {
					a.symIcon(c, e.sym, 14)
					ui.Text(c, a.alertName(e.sym)).FontSize(12).FontWeight(600).TextColor(t.Text).SingleLine()
				}).Clicked() {
					sym := e.sym
					a.later = append(a.later, func() {
						a.notesOpen = false
						if sym != a.symbol {
							a.openSynced(sym, a.interval)
						}
					})
				}
			}
			ui.Text(c, a.noteTime(e.note.CreatedAt)).FontSize(11.5).FontFeatures("tnum").TextColor(t.TextMuted).SingleLine().Shrink(0)
			if e.note.Interval != "" {
				ivLabel := e.note.Interval
				if iv, ok := intervalOf(e.note.Interval); ok {
					ivLabel = iv.name()
				}
				pill(c, ivLabel, t.TextMuted, 18)
			}
			if e.note.Price > 0 {
				pill(c, "@ "+a.commaPrice(e.sym, e.note.Price), k.up, 18)
			}
			if e.note.Author == "agent" {
				pill(c, "AI", k.accent, 18)
			}
			ui.Box(c).Grow(1)
			del := ui.ButtonBase(c.Key("note-del-"+id)).Size(26, 26).Shrink(0).Center().Radius(4).Cursor(ui.CursorPointer).
				Label(lang.T("删除笔记")).Tooltip(lang.T("删除笔记"))
			if del.Hovered() {
				del.Background(k.hover)
			}
			if del.Children(func() { ui.Icon(c, trashIcon).Size(14, 14).TextColor(t.TextMuted) }).Clicked() {
				sym, nid := e.sym, e.note.ID
				a.later = append(a.later, func() { a.deleteNote(sym, nid) })
			}
		})
		ui.Text(c, e.note.Text).FontSize(13).TextColor(t.Text).FillWidth()
	})
}
