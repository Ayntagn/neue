// spec: FEAT-001 / EV-UI-075 / EV-UI-076
package commandpalette

import (
	"slices"
	"testing"
)

func TestFrozenPaletteSearch(t *testing.T) {
	cases := []struct {
		query string
		want  []string
	}{
		{"preview", []string{"Preview Only", "Toggle PDF Preview", "Split View", "Custom Stylesheet", "Toggle Scroll Sync"}},
		{"view", []string{"Query Block", "API History", "Split View", "Preview Only", "Toggle PDF Preview", "Toggle WYSIWYG / Source", "Custom Stylesheet", "Toggle Scroll Sync"}},
		{"Strong emphasis", []string{"Bold", "Bold Italic"}},
		{"emphasis strong", []string{"Bold", "Bold Italic"}},
		{" spLiT ", []string{"Split View"}},
		{"heading", []string{"Heading 1", "Heading 2", "Heading 3", "Heading 4", "Heading 5", "Heading 6", "Table of Contents", "Toggle Outline", "Custom Stylesheet"}},
		{"glw", nil},
	}
	for _, test := range cases {
		t.Run(test.query, func(t *testing.T) {
			var names []string
			for _, command := range Search(test.query) {
				names = append(names, command.Name)
			}
			if !slices.Equal(names, test.want) {
				t.Errorf("Search(%q) = %q, want %q", test.query, names, test.want)
			}
		})
	}
}

func TestFrozenPaletteCatalog(t *testing.T) {
	commands := Search("")
	if len(commands) != 141 {
		t.Fatalf("default catalog has %d commands, want 141", len(commands))
	}
	var sections []string
	for _, match := range commands {
		if len(sections) == 0 || sections[len(sections)-1] != match.Section {
			sections = append(sections, match.Section)
		}
	}
	want := []string{
		"HEADINGS", "FORMATTING", "LISTS", "BLOCKS", "LINKS & MEDIA", "TABLES",
		"DIAGRAMS", "CSS STYLES", "INDENTATION", "TEMPLATES", "VIEW", "AI",
		"EXPORT", "SETTINGS", "HELP",
	}
	if !slices.Equal(sections, want) {
		t.Errorf("default sections = %q, want %q", sections, want)
	}
}

func TestPaletteFindsEditCodeBlockInLidelle(t *testing.T) {
	for _, query := range []string{"lidelle", "编辑代码块"} {
		matches := Search(query)
		if len(matches) != 1 || matches[0].Name != "Edit Code Block in Lidelle" || matches[0].Shortcut != "⌘⌥E" {
			t.Errorf("Search(%q) = %+v", query, matches)
		}
	}
}

func TestPaletteHeadingShortcutsAndMinimalistToggles(t *testing.T) {
	for _, want := range []struct{ query, name, shortcut string }{
		{"Heading 1", "Heading 1", "⌘⌃1"},
		{"Heading 2", "Heading 2", "⌘⌃2"},
		{"Heading 3", "Heading 3", "⌘⌃3"},
		{"Toggle Formatting Toolbar", "Toggle Formatting Toolbar", "⌘⌥T"},
		{"Toggle Vault Sidebar", "Toggle Vault Sidebar", "⌘⇧B"},
		{"Toggle Properties", "Toggle Properties", "⌘⌥I"},
		{"Toggle Status Bar", "Toggle Status Bar", ""},
		{"Toggle AI Panel", "Toggle AI Panel", "⌘⇧A"},
		{"Toggle WYSIWYG / Source", "Toggle WYSIWYG / Source", `⌘\`},
		{"Command Palette", "Command Palette", "⌘K"},
		{"Switch to Studio Dark", "Switch to Studio Dark", ""},
		{"Switch to Studio Light", "Switch to Studio Light", ""},
	} {
		matches := Search(want.query)
		if len(matches) == 0 || matches[0].Name != want.name || matches[0].Shortcut != want.shortcut {
			t.Errorf("Search(%q) = %+v, want %q (%q)", want.query, matches, want.name, want.shortcut)
		}
	}
}
