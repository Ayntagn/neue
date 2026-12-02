package workspace

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRefreshSidebarFilesMatchesFullListingAfterSave(t *testing.T) {
	root := t.TempDir()
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	if err := os.Mkdir(filepath.Join(root, "Folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	paths := []string{"Root.md", "Folder/Nested.md"}
	for _, relative := range paths {
		if _, err := vault.CreateDocument(relative, "before"); err != nil {
			t.Fatal(err)
		}
	}
	previous, err := vault.SidebarEntries(false)
	if err != nil {
		t.Fatal(err)
	}
	for _, relative := range paths {
		doc, err := vault.ReadDocument(relative)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := vault.SaveDocument(doc, "after an atomic save"); err != nil {
			t.Fatal(err)
		}
	}
	updated, exact := vault.RefreshSidebarFiles(previous, paths)
	if !exact {
		t.Fatal("regular file saves needed directory reconciliation")
	}
	full, err := vault.SidebarEntries(false)
	if err != nil || !reflect.DeepEqual(updated, full) {
		t.Fatalf("updated listing differs from full read: %v", err)
	}
	if previous[1].Size() != 6 || previous[0].Children[0].Size() != 6 {
		t.Fatal("refresh modified the published listing")
	}
	if err := os.Rename(filepath.Join(root, "Root.md"), filepath.Join(root, "Renamed.md")); err != nil {
		t.Fatal(err)
	}
	if _, exact := vault.RefreshSidebarFiles(updated, []string{"Root.md", "Renamed.md"}); exact {
		t.Fatal("a rename must reconcile directory membership")
	}
}
