// spec: EV-UI-260 / EV-UI-262, Collapse Hex Colors.
package ui

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func TestSourceHexColorsKeepTextAndSelection(t *testing.T) {
	t.Setenv("CYBERWRITER_CONFIG_DIR", t.TempDir())
	const source = "# Colors\n\n中文🙂 #31ad70, #ab2 and #ADE018. Alpha #1234, #12345678 and #fff0. Invalid #12345, #1234567.\n"
	app, sourceView, filename := snippetsWorkspace(t, "Colors.md", source, splitMode)
	tokens := []struct {
		text  string
		color mygoui.Color
	}{
		{"#31ad70", mygoui.RGB(49, 173, 112)},
		{"#ab2", mygoui.RGB(170, 187, 34)},
		{"#ADE018", mygoui.RGB(173, 224, 24)},
		{"#1234", mygoui.Color{R: 17, G: 34, B: 51, A: 68}},
		{"#12345678", mygoui.Color{R: 18, G: 52, B: 86, A: 120}},
		{"#fff0", mygoui.Color{R: 255, G: 255, B: 255}},
	}
	checkSpans := func(collapsed bool) {
		t.Helper()
		var want []editor.TextBackground
		for _, token := range tokens {
			start := strings.Index(source, token.text)
			end := start + 1
			if collapsed {
				end = start + len(token.text)
			}
			want = append(want, editor.TextBackground{Start: start, End: end, Color: token.color})
		}
		if !slices.Equal(app.code.TextBackgrounds, want) {
			t.Fatalf("collapsed=%v, source swatches = %+v; want %+v", collapsed, app.code.TextBackgrounds, want)
		}
	}
	checkSpans(false)
	start := strings.Index(source, "#31ad70")
	app.code.Select(start+1, start+5)
	selection, version := app.code.Selection(), app.draft.Version()
	settings := mygoui.NewTester(app.generalSettings, 800, 560)
	if err := settings.Click("Collapse Hex Colors"); err != nil {
		t.Fatal(err)
	}
	sourceView.Frame()
	checkSpans(true)
	if app.code.Selection() != selection || app.draft.Version() != version || app.draft.String() != source || app.draft.Modified() {
		t.Fatal("switching swatches edited the source, moved the selection, or marked the note dirty")
	}
	if saved, err := os.ReadFile(filename); err != nil || string(saved) != source {
		t.Fatalf("switching swatches changed the source file: %v", err)
	}
	if prefs, err := loadWorkspacePreferences(); err != nil || !prefs.CollapseHexColors {
		t.Fatalf("the Collapse Hex Colors preference did not reload: %v", err)
	}
	if err := settings.Click("Collapse Hex Colors"); err != nil {
		t.Fatal(err)
	}
	sourceView.Frame()
	checkSpans(false)
}

func TestSourceHexIncrementalMatchesFullScan(t *testing.T) {
	tab := &workspaceTab{code: &editor.State{}}
	base := &editor.Theme{Background: mygoui.Hex("#102030")}
	check := func(language *editor.Language) {
		t.Helper()
		tab.code.Theme = base
		tab.applySourceHexColors(language)
		var want []editor.TextBackground
		if language == sourceMarkdownCollapsedHex || language == sourceMarkdownExpandedHex {
			want = sourceHexRanges(tab.draft.String(), language == sourceMarkdownCollapsedHex)
		}
		if !slices.Equal(tab.code.TextBackgrounds, want) {
			t.Fatalf("source %q\ngot %+v\nwant %+v", tab.draft.String(), tab.code.TextBackgrounds, want)
		}
	}
	for _, lang := range []*editor.Language{sourceMarkdownExpandedHex, sourceMarkdownCollapsedHex} {
		tab.draft = editor.NewBuffer("🙂 #aaa\n#bbb #12345\n#CCC #01234567\n")
		check(lang)
		replace := func(from, to string) {
			t.Helper()
			start := strings.Index(tab.draft.String(), from)
			if start < 0 {
				t.Fatalf("cannot find %q in %q", from, tab.draft.String())
			}
			tab.draft.Edit(editor.Edit{Start: start, End: start + len(from), Text: to})
			check(lang)
		}
		replace("#12345", "#1234")
		replace("#bbb", "#bbbz")
		replace("🙂 ", "#fffa\n字字")
		replace("#aaa\n#bbbz", "#aaa#bbb")
		replace("#CCC", "#C\nCC")
		replace("#C\nCC", "#abcd\n#0000\n#000fff")
		tab.draft.Edit(editor.Edit{Start: 0, End: tab.draft.Len()})
		check(lang)
		if !tab.draft.Undo() {
			t.Fatal("undo after deleting the document")
		}
		check(lang)
		if !tab.draft.Redo() {
			t.Fatal("redo after restoring the document")
		}
		check(lang)
		tab.draft.Edit(editor.Edit{Text: "#abc\n#def"})
		check(lang)
		tab.draft.Edit(editor.Edit{Start: 0, End: 1, Text: "$"}, editor.Edit{Start: 6, End: 8, Text: "ee"})
		check(lang)
		check(nil)
		check(lang)
	}
	// A new buffer can have the same version as the previous one.
	tab.draft = editor.NewBuffer("#aaa")
	check(sourceMarkdownCollapsedHex)
	tab.draft = editor.NewBuffer("new: #efefee")
	check(sourceMarkdownCollapsedHex)
	check(sourceMarkdownExpandedHex)
}

func TestSourceHexScannerMatchesMarkdownPattern(t *testing.T) {
	pattern := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	var input strings.Builder
	for digits := 0; digits <= 10; digits++ {
		for _, suffix := range []string{" ", "_", "z", "0", "#", "界", "🙂", "\u0301", "\n", ",", "-"} {
			input.WriteString("#" + "0aB1cD2eF30"[:digits] + suffix)
		}
	}
	input.WriteString("##abc")
	text := input.String()
	for _, collapsed := range []bool{true, false} {
		var want []editor.TextBackground
		for _, match := range pattern.FindAllStringIndex(text, -1) {
			start, end := match[0], match[1]
			switch end - start {
			case 4, 5, 7, 9:
				color := mygoui.Hex(text[start:end])
				if !collapsed {
					end = start + 1
				}
				want = append(want, editor.TextBackground{Start: start, End: end, Color: color})
			}
		}
		if got := sourceHexRanges(text, collapsed); !slices.Equal(got, want) {
			t.Fatalf("collapsed=%v: got %v, want %v", collapsed, got, want)
		}
	}
}
