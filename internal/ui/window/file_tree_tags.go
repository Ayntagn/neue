package window

import (
	"slices"
	"strings"

	"github.com/caelyreth/incipit/internal/app/vault"
	"github.com/caelyreth/incipit/internal/text/tags"
	"github.com/caelyreth/incipit/internal/ui/components"
	"github.com/caelyreth/incipit/internal/ui/theme"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

// --- Floating File Tree: [Files | Tags] Segmented Switcher & Tag Aggregation ---

func (a *AppState) setFileTreeMode(mode fileTreeMode) {
	if a == nil || a.fileTree.mode == mode {
		return
	}
	a.finishFileTreeEdit(false)
	a.cancelFileTreeDrag()
	a.setFileTreeTrashConfirmation(nil)
	a.fileTree.mode = mode
	a.fileTree.focusList = true
	a.fileTree.focusSearch = false
	a.markMenuDirty()
	a.redraw()
}

func (a *AppState) toggleFileTreeTagExpanded(key string) {
	if a == nil || key == "" {
		return
	}
	ft := &a.fileTree
	if strings.TrimSpace(ft.tagFilterInput) != "" {
		if ft.tagFilterCollapsed == nil {
			ft.tagFilterCollapsed = map[string]bool{}
		}
		if ft.tagFilterCollapsed[key] {
			delete(ft.tagFilterCollapsed, key)
		} else {
			ft.tagFilterCollapsed[key] = true
		}
		ft.tagExpandedRev++
		return
	}
	if ft.tagExpanded == nil {
		ft.tagExpanded = map[string]bool{}
	}
	if ft.tagExpanded[key] {
		delete(ft.tagExpanded, key)
	} else {
		ft.tagExpanded[key] = true
	}
	ft.tagExpandedRev++
}

func (a *AppState) setFileTreeTagExpanded(key string, expanded bool) {
	if a == nil || key == "" {
		return
	}
	if a.fileTree.tagExpanded == nil {
		a.fileTree.tagExpanded = map[string]bool{}
	}
	if a.fileTree.tagExpanded[key] == expanded {
		return
	}
	if expanded {
		a.fileTree.tagExpanded[key] = true
	} else {
		delete(a.fileTree.tagExpanded, key)
	}
	a.fileTree.tagExpandedRev++
}

func (a *AppState) fileTreeTagLabel(key string) string {
	if a != nil && a.vault != nil && a.vault.index != nil {
		return a.vault.index.Tags().LabelFor(key)
	}
	return key
}

func (a *AppState) fileTreeTagUntaggedCount() int {
	if a == nil || a.vault == nil || a.vault.index == nil {
		return 0
	}
	rev := a.vaultRev()
	ft := &a.fileTree
	if ft.tagUntaggedRev != rev {
		ft.tagUntaggedCount = len(a.vault.index.UntaggedNotes())
		ft.tagUntaggedRev = rev
	}
	return ft.tagUntaggedCount
}

func (a *AppState) fileTreeTagFacetKey() string {
	ft := &a.fileTree
	var b strings.Builder
	if ft.tagFacetMode {
		b.WriteByte('F')
	}
	if ft.tagUntaggedActive {
		b.WriteByte('U')
	}
	b.WriteByte('|')
	b.WriteString(strings.Join(ft.tagSelectedAND, ","))
	b.WriteByte('|')
	b.WriteString(strings.Join(ft.tagSelectedNOT, ","))
	return b.String()
}

func (a *AppState) selectFileTreeTagSingle(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = []string{key}
	ft.tagSelectedNOT = nil
	ft.tagUntaggedActive = false
	ft.tagFacetMode = false
	ft.tagOtherExpanded = false
	a.followTagClick(key, false)
}

func (a *AppState) addFileTreeTagAND(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagUntaggedActive = false
	ft.tagSelectedNOT = slices.DeleteFunc(ft.tagSelectedNOT, func(k string) bool { return k == key })
	if !slices.Contains(ft.tagSelectedAND, key) {
		ft.tagSelectedAND = append(ft.tagSelectedAND, key)
	}
	ft.tagFacetMode = true
	ft.tagScroll.Y = 0
	a.applyFileTreeTagQuery()
}

func (a *AppState) addFileTreeTagNOT(rawTag string) {
	if a == nil {
		return
	}
	key, ok := tags.Canon(rawTag)
	if !ok {
		return
	}
	ft := &a.fileTree
	ft.tagUntaggedActive = false
	ft.tagSelectedAND = slices.DeleteFunc(ft.tagSelectedAND, func(k string) bool { return k == key })
	if len(ft.tagSelectedAND) == 0 {
		ft.tagFacetMode = false
	}
	if !slices.Contains(ft.tagSelectedNOT, key) {
		ft.tagSelectedNOT = append(ft.tagSelectedNOT, key)
	}
	a.applyFileTreeTagQuery()
}

func (a *AppState) removeFileTreeTagAND(key string) {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = slices.DeleteFunc(ft.tagSelectedAND, func(k string) bool { return k == key })
	if len(ft.tagSelectedAND) == 0 {
		ft.tagFacetMode = false
		ft.tagOtherExpanded = false
	}
	a.applyFileTreeTagQuery()
}

func (a *AppState) removeFileTreeTagNOT(key string) {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedNOT = slices.DeleteFunc(ft.tagSelectedNOT, func(k string) bool { return k == key })
	a.applyFileTreeTagQuery()
}

func (a *AppState) selectFileTreeTagUntagged() {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = nil
	ft.tagSelectedNOT = nil
	ft.tagFacetMode = false
	ft.tagOtherExpanded = false
	ft.tagUntaggedActive = true
	a.followTagClick("$tag:none", false)
}

func (a *AppState) clearFileTreeTagSelection() {
	if a == nil {
		return
	}
	ft := &a.fileTree
	ft.tagSelectedAND = nil
	ft.tagSelectedNOT = nil
	ft.tagFacetMode = false
	ft.tagUntaggedActive = false
	ft.tagOtherExpanded = false
	a.applyFileTreeTagQuery()
}

func (a *AppState) applyFileTreeTagQuery() {
	if a == nil || a.Shell == nil {
		return
	}
	ft := &a.fileTree
	if ft.tagUntaggedActive {
		a.followTagClick("$tag:none", false)
		return
	}
	if len(ft.tagSelectedAND) == 1 && len(ft.tagSelectedNOT) == 0 {
		a.followTagClick(ft.tagSelectedAND[0], false)
		return
	}
	var parts []string
	for _, k := range ft.tagSelectedAND {
		if tok, ok := formatTagQueryToken(k); ok {
			parts = append(parts, tok)
		}
	}
	for _, k := range ft.tagSelectedNOT {
		if tok, ok := formatTagQueryToken("-" + k); ok {
			parts = append(parts, tok)
		}
	}
	q := strings.Join(parts, " ")
	if a.Shell.GraphShown() {
		a.Shell.CloseGraph()
	}
	if a.Shell.InfoShown() {
		a.Shell.ToggleInfo()
	}
	a.Shell.SetFieldQuery(q)
	a.Shell.ShowField()
	a.ensureMainWindowVisible()
	a.redraw()
}

func fuzzyMatchTagPath(key, label, filterLower string) bool {
	if filterLower == "" {
		return true
	}
	kLow := strings.ToLower(key)
	lLow := strings.ToLower(label)
	if strings.Contains(kLow, filterLower) || strings.Contains(lLow, filterLower) {
		return true
	}
	// Ordered rune subsequence match over full canonical tag path.
	needle := []rune(filterLower)
	ni := 0
	for _, r := range kLow {
		if r == needle[ni] {
			ni++
			if ni == len(needle) {
				return true
			}
		}
	}
	return false
}

func sortVaultTagNodes(nodes []*vault.TagNode, sortByName bool) []*vault.TagNode {
	if len(nodes) <= 1 {
		return nodes
	}
	out := slices.Clone(nodes)
	slices.SortFunc(out, func(x, y *vault.TagNode) int {
		if sortByName {
			return strings.Compare(x.Key, y.Key)
		}
		if x.Total != y.Total {
			return y.Total - x.Total
		}
		return strings.Compare(x.Key, y.Key)
	})
	return out
}

// materializeFileTreeTagRows builds (and caches) the flat virtualized rows for
// the Floating File Tree Tags view, supporting hierarchical expansion, filter
// ancestor auto-expansion, count/name sorting, and AND co-occurrence facet mode.
func (a *AppState) materializeFileTreeTagRows() []fileTreeTagRow {
	if a == nil || a.vault == nil || a.vault.index == nil {
		return nil
	}
	ft := &a.fileTree
	rev := a.vaultRev()
	filter := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(ft.tagFilterInput)), "#")
	facetKey := a.fileTreeTagFacetKey()

	if ft.tagRowsVaultRev == rev &&
		ft.tagRowsExpRev == ft.tagExpandedRev &&
		ft.tagRowsFilter == filter &&
		ft.tagRowsSortName == ft.tagSortByName &&
		ft.tagRowsFacetKey == facetKey &&
		ft.tagRowsOtherExp == ft.tagOtherExpanded &&
		ft.tagRows != nil {
		return ft.tagRows
	}

	if ft.tagRowsFilter != filter {
		clear(ft.tagFilterCollapsed)
	}
	ft.tagRowsVaultRev = rev
	ft.tagRowsExpRev = ft.tagExpandedRev
	ft.tagRowsFilter = filter
	ft.tagRowsSortName = ft.tagSortByName
	ft.tagRowsFacetKey = facetKey
	ft.tagRowsOtherExp = ft.tagOtherExpanded

	if ft.tagFacetMode && len(ft.tagSelectedAND) > 0 && !ft.tagUntaggedActive {
		ft.tagRows = a.buildFileTreeTagFacetRows(filter)
	} else {
		ft.tagRows = a.buildFileTreeTagTreeRows(filter)
	}
	if ft.tagRows == nil {
		ft.tagRows = []fileTreeTagRow{}
	}
	if ft.tagSelectedIdx >= len(ft.tagRows) {
		ft.tagSelectedIdx = max(0, len(ft.tagRows)-1)
	}
	return ft.tagRows
}

func (a *AppState) buildFileTreeTagTreeRows(filterLower string) []fileTreeTagRow {
	ft := &a.fileTree
	roots := a.vault.index.TagTree()
	if len(roots) == 0 {
		return nil
	}
	andSet := make(map[string]bool, len(ft.tagSelectedAND))
	for _, k := range ft.tagSelectedAND {
		andSet[k] = true
	}
	notSet := make(map[string]bool, len(ft.tagSelectedNOT))
	for _, k := range ft.tagSelectedNOT {
		notSet[k] = true
	}

	var rows []fileTreeTagRow
	if filterLower != "" {
		var collectFiltered func(nodes []*vault.TagNode, depth int) bool
		collectFiltered = func(nodes []*vault.TagNode, depth int) bool {
			anyMatched := false
			for _, n := range sortVaultTagNodes(nodes, ft.tagSortByName) {
				selfMatch := fuzzyMatchTagPath(n.Key, n.Label, filterLower)
				startIdx := len(rows)
				collapsed := ft.tagFilterCollapsed[n.Key]
				row := fileTreeTagRow{
					Kind:        fileTreeTagRowNode,
					Key:         n.Key,
					Label:       n.Label,
					Segment:     n.Segment,
					Depth:       depth,
					Count:       n.Total,
					Total:       n.Total,
					Direct:      n.Direct,
					HasChildren: len(n.Children) > 0,
					Expanded:    len(n.Children) > 0 && !collapsed,
					SelectedAND: andSet[n.Key],
					SelectedNOT: notSet[n.Key],
				}
				rows = append(rows, row)
				childStart := len(rows)
				childMatched := collectFiltered(n.Children, depth+1)
				if selfMatch || childMatched {
					if collapsed {
						rows = rows[:childStart]
						rows[startIdx].Expanded = false
					} else if !childMatched {
						rows[startIdx].Expanded = ft.tagExpanded[n.Key]
					}
					anyMatched = true
				} else {
					rows = rows[:startIdx]
				}
			}
			return anyMatched
		}
		collectFiltered(roots, 0)
		return rows
	}

	var walk func(nodes []*vault.TagNode, depth int)
	walk = func(nodes []*vault.TagNode, depth int) {
		for _, n := range sortVaultTagNodes(nodes, ft.tagSortByName) {
			exp := ft.tagExpanded[n.Key]
			rows = append(rows, fileTreeTagRow{
				Kind:        fileTreeTagRowNode,
				Key:         n.Key,
				Label:       n.Label,
				Segment:     n.Segment,
				Depth:       depth,
				Count:       n.Total,
				Total:       n.Total,
				Direct:      n.Direct,
				HasChildren: len(n.Children) > 0,
				Expanded:    exp,
				SelectedAND: andSet[n.Key],
				SelectedNOT: notSet[n.Key],
			})
			if exp && len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(roots, 0)
	return rows
}

func (a *AppState) buildFileTreeTagFacetRows(filterLower string) []fileTreeTagRow {
	ft := &a.fileTree
	facets := a.vault.index.CoOccurringTagsFiltered(ft.tagSelectedAND, ft.tagSelectedNOT, 200)
	if ft.tagSortByName && len(facets) > 1 {
		facets = slices.Clone(facets)
		slices.SortFunc(facets, func(x, y vault.TagFacet) int {
			return strings.Compare(x.Key, y.Key)
		})
	}
	andSet := make(map[string]bool, len(ft.tagSelectedAND))
	for _, k := range ft.tagSelectedAND {
		andSet[k] = true
	}
	notSet := make(map[string]bool, len(ft.tagSelectedNOT))
	for _, k := range ft.tagSelectedNOT {
		notSet[k] = true
	}
	coSet := make(map[string]bool, len(facets))
	var rows []fileTreeTagRow
	for _, f := range facets {
		coSet[f.Key] = true
		if filterLower != "" && !fuzzyMatchTagPath(f.Key, f.Label, filterLower) {
			continue
		}
		rows = append(rows, fileTreeTagRow{
			Kind:        fileTreeTagRowFacet,
			Key:         f.Key,
			Label:       f.Label,
			Segment:     f.Label,
			Depth:       0,
			Count:       f.Count,
			Total:       f.Total,
			SelectedNOT: notSet[f.Key],
		})
	}

	allTags := a.vault.index.TagList(vault.TagListOpts{SortByName: ft.tagSortByName})
	var others []vault.TagSummary
	for _, ts := range allTags {
		if andSet[ts.Key] || coSet[ts.Key] {
			continue
		}
		if filterLower != "" && !fuzzyMatchTagPath(ts.Key, ts.Label, filterLower) {
			continue
		}
		others = append(others, ts)
	}
	if len(others) > 0 {
		expanded := ft.tagOtherExpanded || filterLower != ""
		rows = append(rows, fileTreeTagRow{
			Kind:        fileTreeTagRowOtherHeader,
			Label:       locales.FileTreeTagsOther(),
			Segment:     locales.FileTreeTagsOther(),
			Depth:       0,
			Count:       len(others),
			HasChildren: true,
			Expanded:    expanded,
			Dimmed:      true,
		})
		if expanded {
			for _, ts := range others {
				rows = append(rows, fileTreeTagRow{
					Kind:        fileTreeTagRowFacet,
					Key:         ts.Key,
					Label:       ts.Label,
					Segment:     ts.Label,
					Depth:       1,
					Count:       ts.Total,
					Total:       ts.Total,
					Direct:      ts.Direct,
					SelectedNOT: notSet[ts.Key],
					Dimmed:      true,
				})
			}
		}
	}
	return rows
}

func (a *AppState) activateFileTreeTagRow(row fileTreeTagRow, mods ui.Modifiers) {
	ft := &a.fileTree
	if row.Kind == fileTreeTagRowOtherHeader {
		ft.tagOtherExpanded = !ft.tagOtherExpanded
		return
	}
	switch {
	case mods&(ui.Cmd|ui.Super) != 0:
		a.addFileTreeTagAND(row.Key)
	case mods&ui.Alt != 0:
		a.addFileTreeTagNOT(row.Key)
	default:
		a.selectFileTreeTagSingle(row.Key)
	}
}

func (a *AppState) handleFileTreeTagShortcuts(c *ui.Context, rows []fileTreeTagRow, k float32) {
	ft := &a.fileTree
	if c.Shortcut(0, ui.KeyEscape) {
		if ft.tagFilterInput != "" {
			ft.tagFilterInput = ""
			ft.tagSelectedIdx = 0
			ft.tagScroll.Y = 0
			return
		}
		if len(ft.tagSelectedAND) > 0 || len(ft.tagSelectedNOT) > 0 || ft.tagUntaggedActive {
			a.clearFileTreeTagSelection()
			return
		}
		a.revealMainWindow(true)
		return
	}
	if len(rows) == 0 {
		return
	}
	switch {
	case c.Shortcut(fileTreePrimaryModifier(), ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], ui.Cmd)
		return
	case c.Shortcut(ui.Alt, ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], ui.Alt)
		return
	case c.Shortcut(0, ui.KeyEnter):
		a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], 0)
		return
	}

	switch {
	case c.Shortcut(0, ui.KeyDown):
		moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), 1, k)
	case c.Shortcut(0, ui.KeyUp):
		moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), -1, k)
	case c.Shortcut(0, ui.KeyRight):
		row := rows[ft.tagSelectedIdx]
		if row.Kind == fileTreeTagRowOtherHeader {
			ft.tagOtherExpanded = true
		} else if row.HasChildren {
			if !row.Expanded {
				a.setFileTreeTagExpanded(row.Key, true)
			} else if ft.tagSelectedIdx+1 < len(rows) && rows[ft.tagSelectedIdx+1].Depth > row.Depth {
				moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), 1, k)
			}
		}
	case c.Shortcut(0, ui.KeyLeft):
		row := rows[ft.tagSelectedIdx]
		if row.Kind == fileTreeTagRowOtherHeader && row.Expanded {
			ft.tagOtherExpanded = false
		} else if row.HasChildren && row.Expanded {
			a.setFileTreeTagExpanded(row.Key, false)
		} else if row.Depth > 0 {
			for i := ft.tagSelectedIdx - 1; i >= 0; i-- {
				if rows[i].Depth < row.Depth {
					moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), i-ft.tagSelectedIdx, k)
					break
				}
			}
		}
	}
}

func (a *AppState) fileTreeModeBar(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	ui.Box(c.Key("ft-mode-wrap")).WidthPercent(100).Shrink(0).
		Padding(2*k, 10*k, 6*k, 10*k).Children(func() {
		ui.Row(c.Key("ft-mode-seg")).WidthPercent(100).Height(26*k).
			Padding(2*k).Gap(2*k).Radius(7*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).
			AlignItems(ui.Center).Children(func() {
			tabBtn := func(key, label string, active bool, onClick func()) {
				btn := ui.ButtonBase(c.Key(key)).Grow(1).HeightPercent(100).Radius(5 * k).
					AlignItems(ui.Center).Justify(ui.Center).FocusRing(false).KeepFocus().
					Selected(active).Label(label)
				hover := components.HoverAmount(btn, btn.Hovered(), animate)
				if active {
					btn.Background(semantic.Surface.Elevated)
				} else {
					btn.Background(components.Blend(ui.Transparent, semantic.GhostElement.Hover, hover))
				}
				if btn.Clicked() {
					onClick()
				}
				btn.Children(func() {
					txtColor := semantic.Text.Muted
					weight := 500
					if active {
						txtColor = semantic.Text.Heading
						weight = 600
					}
					ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12 * k).
						FontWeight(weight).TextColor(txtColor).SingleLine()
				})
			}
			tabBtn("ft-mode-files", locales.FileTreeTabFiles(), ft.mode == fileTreeModeFiles, func() {
				a.setFileTreeMode(fileTreeModeFiles)
			})
			tabBtn("ft-mode-tags", locales.FileTreeTabTags(), ft.mode == fileTreeModeTags, func() {
				a.setFileTreeMode(fileTreeModeTags)
			})
		})
	})
}

func (a *AppState) fileTreeTagFilterBar(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	before := ft.tagFilterInput

	ui.Row(c.Key("ft-tag-filter-wrap")).WidthPercent(100).Shrink(0).
		Padding(2*k, 10*k, 8*k, 10*k).Gap(6 * k).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("ft-tag-filter-box")).Grow(1).MinWidth(0).Height(30*k).
			PaddingX(8*k).Gap(6*k).AlignItems(ui.Center).Radius(7*k).
			Background(semantic.Surface.Inset).Border(1, semantic.Border.Variant).Children(func() {
			ui.Icon(c, components.IconSearch.SVG()).FontSize(13 * k).
				TextColor(semantic.Icon.Muted).Shrink(0)
			input := ui.TextInputBase(c.Key("ft-tag-filter-input"), &ft.tagFilterInput).
				Grow(1).MinWidth(0).Font(theme.UIFontFamily).FontSize(12.5 * k).
				TextColor(semantic.Text.Default).
				Placeholder(locales.FileTreeTagsFilterPlaceholder()).
				Label(locales.FileTreeTagsFilterPlaceholder()).Bind(&ft.filterField)
			input.OnTextKey(func(key ui.TextKey) bool {
				switch key.Key {
				case ui.KeyEscape:
					if key.Text() != "" {
						key.SetText("")
						ft.tagSelectedIdx, ft.tagScroll.Y = 0, 0
					} else {
						ft.focusList = true
					}
				case ui.KeyEnter, ui.KeyDown, ui.KeyUp:
					if value := key.Text(); value != ft.tagFilterInput {
						ft.tagFilterInput = value
						ft.tagSelectedIdx, ft.tagScroll.Y = 0, 0
					}
					rows := a.materializeFileTreeTagRows()
					if key.Key == ui.KeyEnter {
						if len(rows) > 0 {
							a.activateFileTreeTagRow(rows[ft.tagSelectedIdx], key.Mods)
						}
					} else {
						step := 1
						if key.Key == ui.KeyUp {
							step = -1
						}
						moveFileTreeSelection(c, &ft.tagScroll, &ft.tagSelectedIdx, len(rows), step, k)
					}
				default:
					return false
				}
				return true
			})
			if ft.focusSearch {
				ft.focusSearch = false
				input.Focus()
			}
			if ft.tagFilterInput != "" {
				clr := ui.ButtonBase(c.Key("ft-tag-filter-clear")).Size(18*k, 18*k).
					Radius(4 * k).AlignItems(ui.Center).Justify(ui.Center).
					FocusRing(false).KeepFocus().Label(locales.Clear())
				if clr.Clicked() {
					ft.tagFilterInput = ""
					ft.tagSelectedIdx = 0
					ft.tagScroll.Y = 0
				}
				clr.Children(func() {
					ui.Icon(c, components.IconClose.SVG()).FontSize(11 * k).
						TextColor(semantic.Icon.Muted)
				})
			}
		})

		sortLabel := locales.FileTreeTagsSortCount()
		if ft.tagSortByName {
			sortLabel = locales.FileTreeTagsSortName()
		}
		sortBtn := ui.ButtonBase(c.Key("ft-tag-sort-btn")).Height(30*k).PaddingX(8*k).
			Radius(7*k).Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
			FocusRing(false).KeepFocus().Label(sortLabel).
			Border(1, semantic.Border.Variant)
		sh := components.HoverAmount(sortBtn, sortBtn.Hovered(), animate)
		sortBtn.Background(components.Blend(semantic.Surface.Inset, semantic.Element.Hover, sh))
		if sortBtn.Clicked() {
			ft.tagSortByName = !ft.tagSortByName
			ft.tagScroll.Y = 0
		}
		sortBtn.Children(func() {
			ui.Text(c, sortLabel).Font(theme.UIFontFamily).FontSize(11 * k).
				FontWeight(500).TextColor(semantic.Text.Muted).SingleLine()
		})
	})

	if ft.tagFilterInput != before {
		ft.tagSelectedIdx = 0
		ft.tagScroll.Y = 0
	}
}

func (a *AppState) fileTreeTagFacetStrip(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	if len(ft.tagSelectedAND) == 0 && len(ft.tagSelectedNOT) == 0 && !ft.tagUntaggedActive {
		return
	}
	ui.Row(c.Key("ft-tag-facets")).WidthPercent(100).MinWidth(0).Shrink(0).Wrap().
		Padding(0, 10*k, 8*k, 10*k).Gap(4 * k).AlignItems(ui.Center).Children(func() {
		chip := func(key, text string, bg, fg ui.Color, onRemove func()) {
			btn := ui.ButtonBase(c.Key(key)).Height(22 * k).PaddingX(7 * k).Radius(11 * k).
				AlignItems(ui.Center).FocusRing(false).KeepFocus().Label(text)
			h := components.HoverAmount(btn, btn.Hovered(), animate)
			btn.Background(components.Blend(bg, semantic.Element.Hover, h*0.35))
			if btn.Clicked() {
				onRemove()
			}
			btn.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4 * k).Children(func() {
					ui.Text(c, text).Font(theme.UIFontFamily).FontSize(11.5 * k).
						FontWeight(500).TextColor(fg).SingleLine()
					ui.Text(c, "×").Font(theme.UIFontFamily).FontSize(11.5 * k).
						TextColor(fg.Alpha(0.75)).SingleLine()
				})
			})
		}

		if ft.tagUntaggedActive {
			chip("ft-chip-untagged", locales.FileTreeTagsUntagged(), semantic.Tag.Background, semantic.Tag.Foreground, func() {
				a.clearFileTreeTagSelection()
			})
		}
		for _, tagKey := range slices.Clone(ft.tagSelectedAND) {
			tk := tagKey
			label := "#" + a.fileTreeTagLabel(tk)
			chip("ft-chip-and-"+tk, label, semantic.Tag.Background, semantic.Tag.Foreground, func() {
				a.removeFileTreeTagAND(tk)
			})
		}
		for _, tagKey := range slices.Clone(ft.tagSelectedNOT) {
			tk := tagKey
			label := "−#" + a.fileTreeTagLabel(tk)
			chip("ft-chip-not-"+tk, label, semantic.Status.Danger.Background, semantic.Status.Danger.Foreground, func() {
				a.removeFileTreeTagNOT(tk)
			})
		}

		clrBtn := ui.ButtonBase(c.Key("ft-tag-facets-clear")).Height(22 * k).PaddingX(6 * k).
			Radius(5 * k).AlignItems(ui.Center).FocusRing(false).KeepFocus().
			Label(locales.FileTreeTagsClear())
		ch := components.HoverAmount(clrBtn, clrBtn.Hovered(), animate)
		clrBtn.Background(components.Blend(ui.Transparent, semantic.GhostElement.Hover, ch))
		if clrBtn.Clicked() {
			a.clearFileTreeTagSelection()
		}
		clrBtn.Children(func() {
			ui.Text(c, locales.FileTreeTagsClear()).Font(theme.UIFontFamily).FontSize(11.5 * k).
				TextColor(semantic.Text.Muted).SingleLine()
		})
	})
}

func (a *AppState) fileTreeTagList(c *ui.Context, semantic theme.Theme, rows []fileTreeTagRow, k float32, animate bool) {
	ft := &a.fileTree
	rowH := fileTreeRowHeight * k
	scroll := ui.Scroll(c.Key("ft-tag-scroll")).WidthPercent(100).Grow(1).MinHeight(0).
		TrackScroll(&ft.tagScroll).Focusable().TextCaret(ui.Rect{}).InputMethod(false).
		HandleInput(a.fileTreeListInput)
	if ft.focusList {
		ft.focusList = false
		scroll.Focus(ui.FocusOptions{PreventScroll: true})
	} else {
		scroll.AutoFocus(ui.FocusOptions{PreventScroll: true})
	}
	viewH := ft.tagScroll.Bounds(c).H
	if viewH <= 0 {
		_, winH := c.Size()
		viewH = max(winH-160*k, 220*k)
	}
	first := max(0, int(ft.tagScroll.Y/rowH)-fileTreeOverscanRows)
	last := min(len(rows), int((ft.tagScroll.Y+viewH)/rowH)+fileTreeOverscanRows+1)

	selectedBg := ui.Color{R: 0xEA, G: 0xEC, B: 0xF2, A: 0xFF}
	if semantic.Dark {
		selectedBg = ui.Color{R: 0x34, G: 0x37, B: 0x41, A: 0xFF}
	}

	scroll.Children(func() {
		if len(rows) == 0 {
			ui.Column(c.Key("ft-tag-empty")).WidthPercent(100).MinHeight(viewH).
				AlignItems(ui.Center).Justify(ui.Center).Padding(20 * k).Children(func() {
				ui.Text(c, locales.FileTreeTagsEmpty()).Font(theme.UIFontFamily).FontSize(13 * k).
					TextColor(semantic.Text.Muted)
			})
			return
		}
		ui.Column(c.Key("ft-tag-rows")).WidthPercent(100).PaddingY(4 * k).Children(func() {
			if first > 0 {
				ui.Box(c.Key("ft-tag-spacer-top")).WidthPercent(100).
					Height(float32(first) * rowH).Shrink(0)
			}
			for i := first; i < last; i++ {
				a.fileTreeTagRowView(c, semantic, i, rows[i], rowH, k, animate, selectedBg)
			}
			if last < len(rows) {
				ui.Box(c.Key("ft-tag-spacer-bot")).WidthPercent(100).
					Height(float32(len(rows)-last) * rowH).Shrink(0)
			}
		})
	})
}

func (a *AppState) fileTreeTagRowView(
	c *ui.Context,
	semantic theme.Theme,
	idx int,
	row fileTreeTagRow,
	rowH, k float32,
	animate bool,
	selectedBg ui.Color,
) {
	ft := &a.fileTree
	isFocused := idx == ft.tagSelectedIdx

	if row.Kind == fileTreeTagRowOtherHeader {
		btn := ui.ButtonBase(c.Key("ft-tag-other-hdr")).WidthPercent(100).Height(rowH).Shrink(0).
			FocusRing(false).KeepFocus().Label(row.Label)
		h := components.HoverAmount(btn, btn.Hovered(), animate)
		bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, h)
		if isFocused {
			bg = selectedBg
		}
		btn.Background(bg)
		if btn.Clicked() {
			ft.tagSelectedIdx = idx
			ft.tagOtherExpanded = !ft.tagOtherExpanded
		}
		btn.Children(func() {
			ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).
				Padding(0, 10*k, 0, 8*k).Gap(4 * k).Children(func() {
				chev := components.IconChevronRight.SVG()
				if row.Expanded {
					chev = components.IconChevronDown.SVG()
				}
				ui.Icon(c, chev).FontSize(12 * k).TextColor(semantic.Icon.Muted).Shrink(0)
				ui.Text(c, row.Label).Font(theme.UIFontFamily).FontSize(12 * k).
					FontWeight(500).TextColor(semantic.Text.Muted).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, components.Thousands(row.Count)).Font(theme.UIFontFamily).
					FontSize(11 * k).TextColor(semantic.Text.Muted).FontFeatures("tnum").Shrink(0)
			})
		})
		return
	}

	rowKey := "ft-tag-row-" + row.Key
	if row.Dimmed {
		rowKey = "ft-tag-other-" + row.Key
	}

	container := ui.Row(c.Key(rowKey)).WidthPercent(100).Height(rowH).Shrink(0).
		AlignItems(ui.Center).Padding(0, 6*k, 0, 8*k+float32(row.Depth)*fileTreeIndentPerLevel*k)
	rowHovered := container.Hovered()
	hover := components.HoverAmount(container, rowHovered, animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, hover)
	if isFocused || row.SelectedAND {
		bg = selectedBg
	}
	container.Background(bg)

	container.Children(func() {
		if row.SelectedAND {
			ui.Box(c).Absolute().Left(0).Top(2 * k).Bottom(2 * k).Width(2 * k).
				Background(semantic.Accent.Foreground).IgnoreInput(true)
		}

		if row.HasChildren {
			chevBtn := ui.ButtonBase(c.Key(rowKey+"-chev")).Size(18*k, 18*k).Radius(4 * k).
				Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label(row.Segment)
			ch := components.HoverAmount(chevBtn, chevBtn.Hovered(), animate)
			chevBtn.Background(components.Blend(ui.Transparent, semantic.Element.Hover, ch))
			if chevBtn.Clicked() {
				a.toggleFileTreeTagExpanded(row.Key)
			}
			chevBtn.Children(func() {
				chev := components.IconChevronRight.SVG()
				if row.Expanded {
					chev = components.IconChevronDown.SVG()
				}
				ui.Icon(c, chev).FontSize(12 * k).TextColor(semantic.Icon.Muted)
			})
		} else if row.Kind == fileTreeTagRowNode {
			ui.Box(c).Width(18 * k).Shrink(0)
		}

		displayText := "#" + row.Segment
		if row.SelectedNOT {
			displayText = "−#" + row.Segment
		}
		mainBtn := ui.ButtonBase(c.Key(rowKey+"-btn")).Grow(1).MinWidth(0).Height(rowH).
			Padding(0, 4*k, 0, 2*k).AlignItems(ui.Center).FocusRing(false).KeepFocus().
			Background(ui.Transparent).Label(displayText)
		if mainBtn.Clicked() {
			ft.tagSelectedIdx = idx
			a.activateFileTreeTagRow(row, mainBtn.ClickModifiers())
		}
		mainBtn.Children(func() {
			ui.Row(c).WidthPercent(100).Height(rowH).AlignItems(ui.Center).Gap(6 * k).Children(func() {
				txtColor := semantic.Text.Default
				if row.Dimmed {
					txtColor = semantic.Text.Muted
				} else if row.SelectedAND {
					txtColor = semantic.Accent.Foreground
				} else if row.SelectedNOT {
					txtColor = semantic.Status.Danger.Foreground
				}
				weight := 400
				if row.SelectedAND {
					weight = 600
				}
				ui.Text(c, displayText).Font(theme.UIFontFamily).FontSize(13 * k).
					FontWeight(weight).TextColor(txtColor).SingleLine().Grow(1).MinWidth(0)
				ui.Text(c, components.Thousands(row.Count)).Font(theme.UIFontFamily).
					FontSize(11 * k).TextColor(semantic.Text.Muted).
					FontFeatures("tnum").Shrink(0)
			})
		})

		if rowHovered && !row.SelectedAND {
			addBtn := ui.ButtonBase(c.Key(rowKey+"-add")).Size(18*k, 18*k).Radius(4 * k).
				Shrink(0).AlignItems(ui.Center).Justify(ui.Center).
				FocusRing(false).KeepFocus().Label("+")
			ah := components.HoverAmount(addBtn, addBtn.Hovered(), animate)
			addBtn.Background(components.Blend(ui.Transparent, semantic.Element.Hover, ah))
			if addBtn.Clicked() {
				ft.tagSelectedIdx = idx
				a.addFileTreeTagAND(row.Key)
			}
			addBtn.Children(func() {
				ui.Icon(c, components.IconPlus.SVG()).FontSize(11 * k).TextColor(semantic.Icon.Muted)
			})
		}
	})
}

func (a *AppState) fileTreeTagUntaggedRow(c *ui.Context, semantic theme.Theme, k float32, animate bool) {
	ft := &a.fileTree
	count := a.fileTreeTagUntaggedCount()
	label := locales.FileTreeTagsUntagged()

	btn := ui.ButtonBase(c.Key("ft-tag-untagged")).WidthPercent(100).Height(32 * k).Shrink(0).
		FocusRing(false).KeepFocus().Label(label)
	hover := components.HoverAmount(btn, btn.Hovered(), animate)
	bg := components.Blend(semantic.GhostElement.Background, semantic.Surface.Inset, hover)
	if ft.tagUntaggedActive {
		bg = semantic.Tag.Background
	}
	btn.Background(bg)
	if btn.Clicked() {
		a.selectFileTreeTagUntagged()
	}
	btn.Children(func() {
		ui.Row(c).WidthPercent(100).Height(32 * k).AlignItems(ui.Center).
			PaddingX(12 * k).Gap(6 * k).Children(func() {
			txtColor := semantic.Text.Muted
			if ft.tagUntaggedActive {
				txtColor = semantic.Tag.Foreground
			}
			ui.Text(c, label).Font(theme.UIFontFamily).FontSize(12.5 * k).
				FontWeight(500).TextColor(txtColor).SingleLine().Grow(1).MinWidth(0)
			ui.Text(c, components.Thousands(count)).Font(theme.UIFontFamily).
				FontSize(11 * k).TextColor(semantic.Text.Muted).
				FontFeatures("tnum").Shrink(0)
		})
	})
}
