package ui

import (
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"cyberwriter/internal/core/markdowndetails"
	"cyberwriter/internal/core/vaultindex"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// Coalesce edits before submitting a snapshot to the system spell checker.
const sourceSpellPause = 300 * time.Millisecond

type sourceSpellCheck struct {
	owner    *workspaceWindow
	draft    *editor.Buffer
	version  uint64
	markdown bool
	due      time.Time
}

type sourceSpellingRange struct{ Location, Length uint }

func (app *workspaceWindow) sourceSpellSettings(c *mygoui.Context) {
	label := app.tr("Spell Check", "拼写检查")
	if sourceSpellAvailable {
		app.settingsSwitch(c, label, app.tr("Check as you type", "输入时检查拼写"), "", 60, &app.preferences.SpellCheckEnabled)
		return
	}
	settingsRow(c, label, app.tr("Unavailable on this platform", "当前平台不可用"), "", 60, func() {
		var off bool
		mygoui.Switch(c, &off).Label(label).Size(36, 20).Disabled(true).Shrink(0)
	})
}

func (app *workspaceWindow) applySourceSpellCheck(c *mygoui.Context, tab *workspaceTab) {
	version := tab.draft.Version()
	check := tab.sourceSpell
	if !sourceSpellAvailable || !app.preferences.SpellCheckEnabled {
		if check != nil {
			tab.sourceSpell = nil
			tab.code.SetDiagnostics(version, nil)
		}
		return
	}
	markdown := tab.draft.Language() != nil
	now := c.Now()
	if check == nil || check.owner != app || check.draft != tab.draft || check.version != version || check.markdown != markdown {
		check = &sourceSpellCheck{owner: app, draft: tab.draft, version: version, markdown: markdown, due: now.Add(sourceSpellPause)}
		tab.sourceSpell = check
		tab.code.SetDiagnostics(version, nil)
	}
	if check.due.IsZero() {
		return
	}
	if remaining := check.due.Sub(now); remaining > 0 {
		c.After(remaining)
		return
	}
	check.due = time.Time{}
	win := app.win
	if win == nil || win.IsDestroyed() || check.draft.Len() == 0 {
		return
	}
	snapshot := check.draft.Snapshot()
	if snapshot.Version() != check.version {
		return
	}
	go func() {
		text := snapshot.String()
		input := text
		if markdown {
			input = sourceSpellingInput(text)
		}
		if strings.TrimSpace(input) == "" {
			return
		}
		mygo.RunOnMain(func() {
			if win.IsDestroyed() || !app.sourceSpellingCurrent(tab, check) {
				return
			}
			requestSystemSourceSpelling(input, func(ranges []sourceSpellingRange) {
				diagnostics := sourceSpellingDiagnostics(text, ranges)
				win.Update(func() {
					if !win.IsDestroyed() {
						app.publishSourceSpelling(tab, check, diagnostics)
					}
				})
			})
		})
	}()
}

func (app *workspaceWindow) sourceSpellingCurrent(tab *workspaceTab, check *sourceSpellCheck) bool {
	return app.preferences.SpellCheckEnabled && tab.sourceSpell == check && check.owner == app &&
		slices.Contains(app.tabs, tab) && tab.draft == check.draft && check.version == tab.draft.Version()
}

func (app *workspaceWindow) publishSourceSpelling(tab *workspaceTab, check *sourceSpellCheck, diagnostics []editor.Diagnostic) {
	if app.sourceSpellingCurrent(tab, check) {
		tab.code.SetDiagnostics(check.version, diagnostics)
	}
}

// Give the spell checker whitespace in place of Markdown code, math and image paths.
// Preserve line endings and UTF-16 offsets into the original source.
func sourceSpellingInput(text string) string {
	prefix, _, body := workspace.SplitFrontmatter(text)
	// Code and math need a delimiter or at least four columns of indent.
	parse := strings.ContainsAny(body, "`~$\\\t") || strings.Contains(body, "    ")
	var links []vaultindex.Wikilink
	if strings.Contains(body, "![[") {
		links = vaultindex.Wikilinks(body)
	}
	if !parse && len(links) == 0 {
		return text
	}
	var input strings.Builder
	next := 0
	mask := func(start, end int) {
		start = max(start, next)
		if start >= end {
			return
		}
		if next == 0 {
			input.Grow(len(text))
		}
		input.WriteString(text[next:start])
		for _, r := range text[start:end] {
			switch {
			case r == '\r' || r == '\n':
				input.WriteByte(byte(r))
			case r > '\uffff':
				input.WriteString("  ")
			default:
				input.WriteByte(' ')
			}
		}
		next = end
	}
	maskEmbedsBefore := func(end int) {
		for len(links) != 0 && len(prefix)+links[0].Start < end {
			link := links[0]
			links = links[1:]
			if link.Embed && workspace.IsPreviewImagePath(link.Target) {
				end := link.End
				if caption := strings.IndexByte(body[link.Start:link.End], '|'); caption >= 0 {
					end = link.Start + caption
				}
				mask(len(prefix)+link.Start, len(prefix)+end)
			}
		}
	}
	if parse {
		doc := parser.New(parser.Default | parser.ExtDollarMath)
		projected, _ := markdowndetails.Project(body, doc.Extensions())
		inserted := setPreviewDocument(doc, projected)
		authoredOffset := func(at int) int {
			// Each earlier escape also shifts the next insertion in the parsed copy.
			prior := sort.Search(len(inserted), func(i int) bool { return inserted[i]+i >= at })
			return len(prefix) + at - prior
		}
		maskParsed := func(start, end int) {
			start = authoredOffset(start)
			maskEmbedsBefore(start)
			mask(start, authoredOffset(end))
		}
		for i := 1; i < doc.Len(); i++ {
			block := doc.Block(i)
			switch block.Kind {
			case parser.CodeBlock, parser.MathBlock:
				maskParsed(block.Start, block.End)
			case parser.Paragraph, parser.Heading, parser.TableCell:
				if !strings.ContainsAny(doc.Source()[block.Start:block.End], "`$\\") {
					continue
				}
				for _, span := range doc.Inlines(i) {
					if span.Kind == parser.Code || span.Kind == parser.Math {
						maskParsed(span.Start, span.End)
					}
				}
			}
		}
	}
	maskEmbedsBefore(len(text))
	if next == 0 {
		return text
	}
	input.WriteString(text[next:])
	return input.String()
}

// Map ordered UTF-16 results to the committed byte offsets for MyGo.
func sourceSpellingDiagnostics(text string, ranges []sourceSpellingRange) []editor.Diagnostic {
	var diagnostics []editor.Diagnostic
	var byteOffset int
	var units uint
	// Each UTF-16 unit needs at least one UTF-8 byte. Use that cheap upper
	// bound here and validate the exact lengths as each range is decoded.
	limit := uint(len(text))
	for _, span := range ranges {
		if span.Length == 0 || span.Location < units || span.Location >= limit || span.Length > limit-span.Location {
			continue
		}
		start := byteOffset + mygoui.UTF16ByteOffset(text[byteOffset:], int(span.Location-units))
		end := start + mygoui.UTF16ByteOffset(text[start:], int(span.Length))
		if uint(mygoui.UTF16Len(text[byteOffset:start])) != span.Location-units ||
			uint(mygoui.UTF16Len(text[start:end])) != span.Length {
			continue
		}
		// A rejected range can still contain a later, valid word result.
		byteOffset, units = start, span.Location
		if !sourceSpellingWord(text, start, end) {
			continue
		}
		diagnostics = append(diagnostics, editor.Diagnostic{
			Start: start, End: end, Severity: editor.SeverityError, Message: "Misspelled word", Source: "Spelling",
		})
		byteOffset, units = end, span.Location+span.Length
	}
	return diagnostics
}

func sourceSpellingWord(text string, start, end int) bool {
	word := text[start:end]
	if strings.EqualFold(word, "goroutine") || strings.EqualFold(word, "goroutines") {
		return false
	}
	letters, needsLetter := 0, true
	for _, r := range word {
		switch {
		case unicode.IsLetter(r):
			// Uppercase letters within a word are common in acronyms and identifiers.
			if letters > 0 && (unicode.IsUpper(r) || unicode.IsTitle(r)) {
				return false
			}
			letters++
			needsLetter = false
		case needsLetter:
			return false
		case r == '\'' || r == '’':
			needsLetter = true
		case !unicode.IsMark(r):
			return false
		}
	}
	if letters < 2 || needsLetter {
		return false
	}
	left, leftSize := utf8.DecodeLastRuneInString(text[:start])
	right, rightSize := utf8.DecodeRuneInString(text[end:])
	// A dot joins parts of a filename or identifier when there is no intervening space.
	if left == '.' {
		left, _ = utf8.DecodeLastRuneInString(text[:start-leftSize])
	}
	if right == '.' {
		right, _ = utf8.DecodeRuneInString(text[end+rightSize:])
	}
	return !sourceSpellingTokenContinues(left) && !sourceSpellingTokenContinues(right)
}

func sourceSpellingTokenContinues(r rune) bool {
	// Uncased scripts such as Han may border an English word without spaces.
	return unicode.IsLower(r) || unicode.IsUpper(r) || unicode.IsTitle(r) ||
		unicode.IsNumber(r) || unicode.IsMark(r) || strings.ContainsRune("_/\\@$", r)
}
