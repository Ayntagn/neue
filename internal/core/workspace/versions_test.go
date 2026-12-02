// spec: FEAT-001 / EV-UI-028, EV-UI-030, EV-ARCMD-020
package workspace

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNoteVersionsPersistByPathAndFollowMove(t *testing.T) {
	config := t.TempDir()
	root := t.TempDir()
	note := filepath.Join(root, "Note.md")
	other := filepath.Join(root, "Other", "Note.md")
	renamed := filepath.Join(root, "Renamed.md")
	store := VersionHistory{Directory: config}
	for _, entry := range []struct{ path, text string }{
		{note, "# 第一版\r\n😀\r\n"},
		{other, "# Other note\n"},
		{renamed, "# Stale history at destination\n"},
		{note, "# Second version\n"},
	} {
		if err := store.Record(entry.path, entry.text); err != nil {
			t.Fatal(err)
		}
	}

	reopened := VersionHistory{Directory: config}
	assertVersions := func(path string, want ...string) {
		t.Helper()
		versions, err := reopened.List(path)
		if err != nil {
			t.Fatal(err)
		}
		if len(versions) != len(want) {
			t.Fatalf("history for %s has %d versions, want %d", path, len(versions), len(want))
		}
		for i, version := range versions {
			got, err := reopened.Read(path, version)
			if err != nil || got != want[i] {
				t.Fatalf("history for %s version %d = %q, %v, want %q", path, i, got, err, want[i])
			}
		}
	}
	assertVersions(note, "# Second version\n", "# 第一版\r\n😀\r\n")
	assertVersions(other, "# Other note\n")
	if err := reopened.Move(note, renamed); err != nil {
		t.Fatal(err)
	}
	assertVersions(note)
	assertVersions(renamed, "# Second version\n", "# 第一版\r\n😀\r\n")
	if err := reopened.Retire(renamed); err != nil {
		t.Fatal(err)
	}
	assertVersions(renamed)

	archived, err := filepath.Glob(filepath.Join(config, "retired", "*", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	var contents []string
	for _, name := range archived {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		contents = append(contents, string(data))
	}
	slices.Sort(contents)
	if want := []string{"# Second version\n", "# Stale history at destination\n", "# 第一版\r\n😀\r\n"}; !slices.Equal(contents, want) {
		t.Fatalf("archived history = %q, want %q", contents, want)
	}
}

func TestNamedMilestoneSurvivesAutomaticRetentionAndFollowsNote(t *testing.T) {
	config := t.TempDir()
	vault := t.TempDir()
	note := filepath.Join(vault, "Draft.md")
	renamed := filepath.Join(vault, "Renamed.md")
	store := VersionHistory{Directory: config}
	const label = "定稿 👩‍💻"
	const original = "# 初稿\r\n\r\n包含 👨‍👩‍👧 的一行\r\n"
	if err := store.Record(note, original); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveMilestone(note, "  ", original); err == nil {
		t.Fatal("a blank name created a milestone")
	}
	if _, err := store.SaveMilestone(note, "two\nlines", original); err == nil {
		t.Fatal("a multi-line name created a milestone")
	}
	if _, err := store.SaveMilestone(note, "  "+label+"  ", original); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 22; i++ {
		if err := store.Record(note, fmt.Sprintf("Automatic version %d\n", i)); err != nil {
			t.Fatal(err)
		}
	}

	reopened := VersionHistory{Directory: config}
	assertMilestone := func(current string) {
		t.Helper()
		versions, err := reopened.List(current)
		if err != nil {
			t.Fatal(err)
		}
		if len(versions) != 21 || versions[0].Label != "" || versions[20].Label != label {
			t.Fatalf("expected 20 recent automatic versions and named milestone %q, got %+v", label, versions)
		}
		newest, err := reopened.Read(current, versions[0])
		if err != nil || newest != "Automatic version 22\n" {
			t.Fatalf("newest version = %q, %v", newest, err)
		}
		oldest, err := reopened.Read(current, versions[19])
		if err != nil || oldest != "Automatic version 3\n" {
			t.Fatalf("oldest automatic version = %q, %v", oldest, err)
		}
		body, err := reopened.Read(current, versions[20])
		if err != nil || body != original {
			t.Fatalf("milestone = %q, %v, want original bytes %q", body, err, original)
		}
	}
	assertMilestone(note)
	if err := reopened.Move(note, renamed); err != nil {
		t.Fatal(err)
	}
	assertMilestone(renamed)
	if versions, err := reopened.List(note); err != nil || len(versions) != 0 {
		t.Fatalf("old path versions = %+v, %v", versions, err)
	}
	if err := reopened.Retire(renamed); err != nil {
		t.Fatal(err)
	}
	if versions, err := reopened.List(renamed); err != nil || len(versions) != 0 {
		t.Fatalf("retired history is still active: %+v, %v", versions, err)
	}
	files, err := filepath.Glob(filepath.Join(config, "retired", "*", "*.milestone"))
	if err != nil || len(files) != 1 {
		t.Fatalf("archived milestones = %v, %v", files, err)
	}
	archive, err := os.ReadFile(files[0])
	if err != nil || string(archive) != label+"\n"+original {
		t.Fatalf("archived milestone = %q, %v", archive, err)
	}
}
