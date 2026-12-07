package ui

import (
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

type visualWikilinkSuggestion struct {
	target   string // note path without .md extension (or full relative path for non-md)
	title    string // display title (basename without extension)
	folder   string // parent directory subtitle
	fullPath string
}

type visualWikilinkPopup struct {
	open             bool
	openOffset       int // rune offset of opening "[["
	query            string
	selected         int
	dismissedAt      int
	dismissedVersion uint64
}

func (w *workspaceWYSIWYG) closeWikilinkPopup() {
	w.wikilink.open = false
	w.wikilink.selected = 0
}

// detectVisualWikilinkQuery checks whether the collapsed caret sits inside an
// unclosed "[[query" span in a plain prose paragraph.
func detectVisualWikilinkQuery(text richtext.Text, anchor, caret int) (openOffset int, query string, ok bool) {
	if anchor != caret || caret < 2 {
		return 0, "", false
	}
	paraStart, _ := text.ParagraphRange(caret)
	if text.ParagraphStyleAt(paraStart).CodeBlock {
		return 0, "", false
	}
	attrs := text.AttributesAt(caret - 1)
	if attrs.Code || attrs.Attachment != nil || attrs.Link != "" {
		return 0, "", false
	}
	before := text.Slice(paraStart, caret).String()
	idx := strings.LastIndex(before, "[[")
	if idx < 0 {
		return 0, "", false
	}
	tail := before[idx+2:]
	if strings.ContainsAny(tail, "[]\n\r|") {
		return 0, "", false
	}
	if idx > 0 && before[idx-1] == '\\' {
		return 0, "", false
	}
	return paraStart + utf8.RuneCountInString(before[:idx]), tail, true
}

func (w *workspaceWYSIWYG) wikilinkSuggestions(app *workspaceWindow, query string) []visualWikilinkSuggestion {
	q := strings.ToLower(strings.TrimSpace(query))
	seen := make(map[string]struct{})
	type scored struct {
		item  visualWikilinkSuggestion
		score int
	}
	var results []scored

	addPath := func(rel string) {
		if rel == "" {
			return
		}
		if _, dup := seen[rel]; dup {
			return
		}
		if !workspace.IsMarkdownPath(rel) && !workspace.IsPDFPath(rel) {
			return
		}
		seen[rel] = struct{}{}
		target := rel
		if workspace.IsMarkdownPath(rel) {
			target = strings.TrimSuffix(rel, path.Ext(rel))
		}
		title := path.Base(target)
		folder := path.Dir(rel)
		if folder == "." {
			folder = ""
		}
		if q != "" {
			lt := strings.ToLower(title)
			lp := strings.ToLower(target)
			switch {
			case lt == q:
				results = append(results, scored{visualWikilinkSuggestion{target, title, folder, rel}, 0})
			case strings.HasPrefix(lt, q):
				results = append(results, scored{visualWikilinkSuggestion{target, title, folder, rel}, 1})
			case strings.Contains(lt, q):
				results = append(results, scored{visualWikilinkSuggestion{target, title, folder, rel}, 2})
			case strings.Contains(lp, q):
				results = append(results, scored{visualWikilinkSuggestion{target, title, folder, rel}, 3})
			default:
				return
			}
		} else {
			results = append(results, scored{visualWikilinkSuggestion{target, title, folder, rel}, 4})
		}
	}

	var walkEntries func(entries []workspace.Entry)
	walkEntries = func(entries []workspace.Entry) {
		for _, entry := range entries {
			if entry.IsDir {
				walkEntries(entry.Children)
				continue
			}
			addPath(entry.Path)
		}
	}
	walkEntries(app.entries)
	if idx := app.index.data; idx != nil {
		for _, entry := range idx.Search(query) {
			if !entry.IsDir {
				addPath(entry.Path)
			}
		}
	}

	slices.SortFunc(results, func(a, b scored) int {
		if a.score != b.score {
			return a.score - b.score
		}
		return strings.Compare(strings.ToLower(a.item.title), strings.ToLower(b.item.title))
	})
	limit := min(len(results), 8)
	out := make([]visualWikilinkSuggestion, limit)
	for i := range limit {
		out[i] = results[i].item
	}
	return out
}

func (w *workspaceWYSIWYG) insertWikilinkSuggestion(app *workspaceWindow, item visualWikilinkSuggestion) bool {
	if !w.editable(app) {
		return false
	}
	doc := w.session.Document
	a, z := doc.Selection()
	openOffset, _, ok := detectVisualWikilinkQuery(doc.Text(), a, z)
	if !ok {
		w.closeWikilinkPopup()
		return false
	}
	text := doc.Text()
	end := z
	// Consume auto-paired closing brackets immediately after the caret.
	if end+2 <= text.Len() && text.Slice(end, end+2).String() == "]]" {
		end += 2
	} else if end+1 <= text.Len() && text.Slice(end, end+1).String() == "]" {
		end++
	}
	// Preserve leading "!" when completing an embed ![[...
	start := openOffset
	prefix := ""
	if start > 0 && text.RuneAt(start-1) == '!' {
		start--
		prefix = "!"
	}
	token := prefix + "[[" + item.target + "]]"
	if w.session.ReplaceInlineWikilink(start, end, token) {
		w.closeWikilinkPopup()
		w.sync(app)
		w.focus = true
		return true
	}
	return false
}

// drawWikilinkAutocomplete renders a Studio-styled floating suggestion list
// when typing `[[` in WYSIWYG mode, with Up/Down/Enter/Tab/Escape navigation.
func (w *workspaceWYSIWYG) drawWikilinkAutocomplete(c *mygoui.Context, app *workspaceWindow, edit mygoui.Element,
	padding float32, viewport mygoui.Rect, text richtext.Text, anchor, caret int, boxes []richtext.ParagraphBox) bool {
	if !w.editable(app) || !edit.Focused() || w.blockMenu.open || w.linkOpen {
		w.closeWikilinkPopup()
		return false
	}
	openOffset, query, ok := detectVisualWikilinkQuery(text, anchor, caret)
	if !ok {
		w.closeWikilinkPopup()
		return false
	}
	doc := w.session.Document
	if w.wikilink.dismissedVersion == doc.Version() && w.wikilink.dismissedAt == openOffset {
		w.wikilink.open = false
		return false
	}
	suggestions := w.wikilinkSuggestions(app, query)
	if len(suggestions) == 0 {
		w.closeWikilinkPopup()
		return false
	}
	if !w.wikilink.open || w.wikilink.openOffset != openOffset || w.wikilink.query != query {
		w.wikilink.open = true
		w.wikilink.openOffset = openOffset
		w.wikilink.query = query
		w.wikilink.selected = 0
	}
	if w.wikilink.selected >= len(suggestions) {
		w.wikilink.selected = len(suggestions) - 1
	}
	if w.wikilink.selected < 0 {
		w.wikilink.selected = 0
	}

	edit.OnShortcut(0, mygoui.KeyDown, func() {
		w.wikilink.selected = (w.wikilink.selected + 1) % len(suggestions)
	}).OnShortcut(0, mygoui.KeyUp, func() {
		w.wikilink.selected = (w.wikilink.selected - 1 + len(suggestions)) % len(suggestions)
	}).OnShortcut(0, mygoui.KeyEnter, func() {
		w.insertWikilinkSuggestion(app, suggestions[w.wikilink.selected])
	}).OnShortcut(0, mygoui.KeyTab, func() {
		w.insertWikilinkSuggestion(app, suggestions[w.wikilink.selected])
	}).OnShortcut(0, mygoui.KeyEscape, func() {
		w.wikilink.dismissedAt = openOffset
		w.wikilink.dismissedVersion = doc.Version()
		w.closeWikilinkPopup()
	})

	// Anchor popover below the active paragraph containing openOffset.
	paraStart, _ := text.ParagraphRange(openOffset)
	anchorY := float32(48)
	for _, box := range boxes {
		if box.Start == paraStart {
			anchorY = box.Top + box.Height + 6
			break
		}
	}
	const itemHeight = float32(34)
	panelW := min(float32(320), max(float32(200), viewport.W-2*padding))
	panelH := float32(len(suggestions))*itemHeight + 12
	if anchorY+panelH > viewport.H-12 {
		anchorY = max(12, anchorY-panelH-float32(w.fontSize())-16)
	}
	left := max(12, min(viewport.W-panelW-12, padding))

	p := app.studioPalette(c)
	mygoui.Column(c.Key("wysiwyg-wikilink-popup")).Absolute().Left(left).Top(anchorY).Width(panelW).
		Padding(6).Gap(2).Radius(10).Background(p.Elevated).Border(1, p.Hairline).
		Shadow(0, 8, 24, 0, mygoui.RGBA(0, 0, 0, 0.16)).Role(mygoui.RoleListBox).
		Label(app.tr("Link to note", "链接到笔记")).Children(func() {
		for i, item := range suggestions {
			active := i == w.wikilink.selected
			rowBg := mygoui.Transparent
			if active {
				rowBg = p.Selection
			}
			row := mygoui.ButtonBase(c.Key(item.fullPath)).FillWidth().Height(itemHeight).
				Padding(4, 10).Radius(6).Background(rowBg).KeepFocus().Cursor(mygoui.CursorPointer).
				Role(mygoui.RoleOption).AccessSelected(active).Label(item.title).
				OnClick(func() { w.insertWikilinkSuggestion(app, item) })
			row.Children(func() {
				mygoui.Column(c).FillWidth().Justify(mygoui.Center).Gap(1).Role(mygoui.RoleNone).IgnoreInput(true).Children(func() {
					mygoui.Text(c, item.title).FontSize(13).FontWeight(500).TextColor(p.TextPrimary).SingleLine().Role(mygoui.RoleNone)
					if item.folder != "" {
						mygoui.Text(c, item.folder).FontSize(10).TextColor(p.TextMuted).SingleLine().Role(mygoui.RoleNone)
					}
				})
			})
		}
	})
	return true
}
