package templates

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDiscoverVaultTemplatesDir(t *testing.T) {
	vault := t.TempDir()
	// Missing _templates directory returns nil, nil.
	if entries, err := Discover(vault); err != nil || len(entries) != 0 {
		t.Fatalf("Discover(empty) = %v, %v", entries, err)
	}
	tplDir := filepath.Join(vault, DefaultDir)
	if err := os.MkdirAll(tplDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tplDir, "daily.md"), []byte("# Daily Log\n\nDate: {{date}}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tplDir, "ignore.txt"), []byte("not markdown"), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, err := Discover(vault)
	want := []Entry{{Filename: "daily.md", Title: "Daily Log"}}
	if err != nil || !reflect.DeepEqual(entries, want) {
		t.Fatalf("Discover = %#v, %v; want %#v", entries, err, want)
	}
}

func TestExpandVariablesAndTabStops(t *testing.T) {
	now := time.Date(2026, time.December, 7, 9, 45, 30, 0, time.UTC)
	src := "---\ntitle: {{title}}\ndate: {{date}}\ntime: {{time}}\n---\n# {{title}} ({{date:YYYY/MM/DD}})\n\nAuthor: ${1:Anonymous}\nSummary: ${2:TODO}\n\n{{cursor}}\nLiteral: \\$1"
	got := Expand(src, Vars{Title: "Studio Notes", Now: now})

	wantText := "---\ntitle: Studio Notes\ndate: 2026-12-07\ntime: 09:45\n---\n# Studio Notes (2026/12/07)\n\nAuthor: Anonymous\nSummary: TODO\n\n\nLiteral: $1"
	if got.Text != wantText {
		t.Fatalf("Expanded.Text =\n%q\nwant:\n%q", got.Text, wantText)
	}
	if !got.HasCursor {
		t.Fatal("expected HasCursor=true")
	}
	if len(got.TabStops) != 3 {
		t.Fatalf("TabStops = %#v, want 3 stops", got.TabStops)
	}
	// Ordered 1, 2, then 0 (cursor).
	if got.TabStops[0].Index != 1 || got.TabStops[0].Default != "Anonymous" || got.Text[got.TabStops[0].Offset:got.TabStops[0].Offset+got.TabStops[0].Length] != "Anonymous" {
		t.Fatalf("stop[0] = %+v", got.TabStops[0])
	}
	if got.TabStops[1].Index != 2 || got.TabStops[1].Default != "TODO" || got.Text[got.TabStops[1].Offset:got.TabStops[1].Offset+got.TabStops[1].Length] != "TODO" {
		t.Fatalf("stop[1] = %+v", got.TabStops[1])
	}
	if got.TabStops[2].Index != 0 || got.Cursor != got.TabStops[2].Offset {
		t.Fatalf("cursor stop = %+v, Cursor = %d", got.TabStops[2], got.Cursor)
	}
}
