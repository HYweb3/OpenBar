package main

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	mygostyle "github.com/egoist/mygo/style"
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
	defer a.publishUI()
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
	a.noteID = nextID(a.noteID)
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

func (a *application) notesDialog(t *ui.Theme, k palette) {
	c := ui.Current()
	if !a.notesOpen {
		return
	}
	size := c.Size()
	cl := a.activeCell()
	dialogBase(&a.notesOpen, func(backdrop, panel ui.Element) {
		backdrop.Style(mygostyle.Background(mygostyle.RGBA(0, 0, 0, 0.45)))

		panel.Style(mygostyle.Width(640), mygostyle.Height(func() float32 { return min(640, size.Get().Height-48) })).Style(mygostyle.Radius(10), mygostyle.Background(k.bg), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line), mygostyle.Shadow(mygostyle.BoxShadow{Y: 12, Blur: 40, Color: mygostyle.RGBA(0, 0, 0, 0.35)})).Label(lang.T("交易笔记"))
		ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(mygostyle.Fill)).Children(func() {
			dialogHeader(t, k, "交易笔记", "关闭笔记", func() { a.notesOpen = false; a.publishUI() })

			// Active symbol subtitle + filter toggle pills.
			ui.Row().Key("notes-sub").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 12, 20), mygostyle.Gap(10), mygostyle.Align(mygostyle.Center)).Children(func() {
				a.symIcon(cl.symbol, 20)
				base, _ := a.names(cl.symbol)
				ui.RichText(func() {
					ui.Text(base).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
					ui.Text(a.after(cl.symbol)).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted))
				}).Style(mygostyle.SingleLine(true), mygostyle.MinWidth(0), mygostyle.Shrink(1))
				if last, _, _, ok, _ := a.lastPriceFrom(cl, cl.symbol); ok {
					ui.Text(a.commaPrice(cl.symbol, last)).Style(mygostyle.FontSize(12.5), mygostyle.FontWeight(500), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
				}
				if iv, ok := intervalOf(cl.interval); ok {
					pill(iv.name(), t.TextMuted, 18)
				}
				ui.Box().Style(mygostyle.Grow(1))
				a.notesFilterPill(t, k, "notes-cur", "当前品种", a.notesCount(cl.symbol), !a.set.NotesAll, func() { a.set.NotesAll = false; a.save() })
				a.notesFilterPill(t, k, "notes-all", "全部品种", a.totalNotesCount(), a.set.NotesAll, func() { a.set.NotesAll = true; a.save() })
			})

			// Note composer row.
			ui.Row().Key("notes-composer").Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(0, 20, 14, 20), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
				notesInputValue := ui.NewSignal(a.notesInput)
				in := ui.TextInput(notesInputValue).OnChange(func() { a.notesInput = notesInputValue.Peek() }).Placeholder(lang.T("记录交易思路、入场理由或复盘…"))
				in.Key("notes-input").Style(mygostyle.Grow(1), mygostyle.MinWidth(0), mygostyle.Height(34), mygostyle.FontSize(13), mygostyle.Background(k.field)).Label(lang.T("笔记内容"))
				if a.notesFocus {
					in.Focus()
					a.notesFocus = false
				}
				addBtn := ui.PrimaryButton(lang.T("添加笔记")).Key("notes-add").Label(lang.T("添加笔记"))
				submit := func() {
					text := a.notesInput
					sym := cl.symbol
					if _, ok := a.addNote(sym, text, ""); ok {
						notesInputValue.Set("")
						a.notesInput = ""
					}
				}
				in.OnSubmit(submit)
				addBtn.OnClick(submit)
			})

			ui.Box().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Height(1), mygostyle.NoShrink(true), mygostyle.Background(k.line))

			// Scrollable newest-first list.
			ui.DynamicOn(modelValue(a, func() [3]int {
				return [3]int{a.totalNotesCount(), a.notesCount(cl.symbol), map[bool]int{true: 1}[a.set.NotesAll]}
			}).Get, func([3]int) {
				entries := a.sortedNotes(a.set.NotesAll, cl.symbol)
				if len(entries) == 0 {
					ui.Column().Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Padding(24), mygostyle.Gap(6)).Children(func() {
						ui.Icon(notesIcon).Style(mygostyle.Width(28), mygostyle.Height(28), mygostyle.TextColor(t.TextMuted.Alpha(0.5)))
						ui.Text(lang.T("还没有交易笔记")).Style(mygostyle.FontSize(14), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text))
						ui.Text(lang.T("在上方输入思路并按回车保存，会自动记录当前价格与周期")).Style(mygostyle.FontSize(12), mygostyle.TextColor(t.TextMuted), mygostyle.TextAlign(mygostyle.Center))
					})
					return
				}
				ui.ScrollView().Key("notes-list").Style(mygostyle.Grow(1), mygostyle.Width(mygostyle.Fill), mygostyle.MinHeight(0)).Children(func() {
					ui.Column().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Padding(4, 0, 16, 0)).Children(func() {
						for _, e := range entries {
							a.noteRow(t, k, e)
						}
					})
				})
			})
		})
	}, func() { a.notesOpen = false; a.publishUI() })
}

func (a *application) notesFilterPill(t *ui.Theme, k palette, key, label string, count int, chosen bool, onClick func()) {
	lbl := lang.T(label)
	b := ui.ButtonBase().Key(key).Style(mygostyle.Height(26), mygostyle.Padding(0, 10, 0, 10), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(13), mygostyle.Cursor(mygostyle.CursorPointer)).Label(lbl)
	ink, cntCol := t.TextMuted, k.muted
	switch {
	case chosen:
		b.Style(mygostyle.Background(k.chosen), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.accent.Alpha(0.6)))
		ink, cntCol = k.accent, k.accent.Alpha(0.85)
	default:
		b.Group().Style(mygostyle.Hover(mygostyle.Background(k.hover)))

		b.Style(mygostyle.Background(k.field), mygostyle.BorderWidth(1), mygostyle.BorderColor(k.line))
	}
	b.Children(func() {
		ui.Row().Style(mygostyle.Gap(5), mygostyle.Align(mygostyle.Center)).Children(func() {
			fixedText(ui.Span{Text: lbl, Style: mygostyle.Of(mygostyle.FontSize(12), mygostyle.FontWeight(500), mygostyle.TextColor(ink))})
			if count > 0 {
				fixedText(ui.Span{Text: strconv.Itoa(count), Style: mygostyle.Of(mygostyle.FontSize(11), mygostyle.FontWeight(500), mygostyle.TextColor(cntCol), mygostyle.FontFeatures("tnum"))})
			}
		})
	}).OnClick(func() {
		onClick()
	})
}

func (a *application) noteRow(t *ui.Theme, k palette, e noteEntry) {
	id := strconv.FormatInt(e.note.ID, 10)
	ui.Column().Key("note-row-"+id).Style(mygostyle.Width(mygostyle.Fill), mygostyle.NoShrink(true), mygostyle.Padding(mygostyle.Pad(12, 16, 12, 20).Logical()), mygostyle.Gap(6), mygostyle.BorderColor(k.line.Alpha(0.6)), mygostyle.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Row().Style(mygostyle.Width(mygostyle.Fill), mygostyle.Gap(8), mygostyle.Align(mygostyle.Center)).Children(func() {
			if a.set.NotesAll {
				symBtn := ui.Row().Key("note-sym-"+id).Style(mygostyle.Height(24), mygostyle.Padding(0, 6, 0, 6), mygostyle.Gap(5), mygostyle.Radius(4), mygostyle.Align(mygostyle.Center), mygostyle.Cursor(mygostyle.CursorPointer), mygostyle.Background(k.field)).Label(lang.F("切换到 %s", a.alertName(e.sym)))
				symBtn.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
				symBtn.Children(func() {
					a.symIcon(e.sym, 14)
					ui.Text(a.alertName(e.sym)).Style(mygostyle.FontSize(12), mygostyle.FontWeight(600), mygostyle.TextColor(t.Text), mygostyle.SingleLine(true))
				}).OnClick(func() {
					sym := e.sym
					a.notesOpen = false
					if sym != a.symbol {
						a.openSynced(sym, a.interval)
					}
				})
			}
			ui.Text(a.noteTime(e.note.CreatedAt)).Style(mygostyle.FontSize(11.5), mygostyle.FontFeatures("tnum"), mygostyle.TextColor(t.TextMuted), mygostyle.SingleLine(true), mygostyle.NoShrink(true))
			if e.note.Interval != "" {
				ivLabel := e.note.Interval
				if iv, ok := intervalOf(e.note.Interval); ok {
					ivLabel = iv.name()
				}
				pill(ivLabel, t.TextMuted, 18)
			}
			if e.note.Price > 0 {
				pill("@ "+a.commaPrice(e.sym, e.note.Price), k.up, 18)
			}
			if e.note.Author == "agent" {
				pill("AI", k.accent, 18)
			}
			ui.Box().Style(mygostyle.Grow(1))
			del := ui.ButtonBase().Key("note-del-"+id).Style(mygostyle.Width(26), mygostyle.Height(26), mygostyle.NoShrink(true), mygostyle.Align(mygostyle.Center), mygostyle.Justify(mygostyle.Center), mygostyle.Radius(4), mygostyle.Cursor(mygostyle.CursorPointer)).
				Label(lang.T("删除笔记")).Tooltip(lang.T("删除笔记"))
			del.Style(mygostyle.Hover(mygostyle.Background(k.hover)))
			del.Children(func() {
				ui.Icon(trashIcon).Style(mygostyle.Width(14), mygostyle.Height(14), mygostyle.TextColor(t.TextMuted))
			}).OnClick(func() {
				sym, nid := e.sym, e.note.ID
				a.deleteNote(sym, nid)
			})
		})
		ui.Text(e.note.Text).Style(mygostyle.FontSize(13), mygostyle.TextColor(t.Text), mygostyle.Width(mygostyle.Fill))
	})
}
