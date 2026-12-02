package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConcurrentDocumentSavesAcrossVaultHandles(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "Folder")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	individual, err := Open(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = individual.Close() })
	history := VersionHistory{Directory: t.TempDir()}
	original := strings.Repeat("Original revision.\r\n", 20000)
	whole, err := vault.CreateDocument("Folder/Note.md", original)
	if err != nil {
		t.Fatal(err)
	}
	part, err := individual.ReadDocument("Note.md")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		saved Document
		err   error
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	for _, write := range []struct {
		vault *Vault
		doc   Document
		text  string
	}{{vault, whole, "Vault version\r\n"}, {individual, part, "Individual version\r\n"}} {
		go func() {
			<-start
			saved, saveErr, historyErr := write.vault.SaveDocumentWithHistory(write.doc, write.text, history)
			results <- result{saved: saved, err: errors.Join(saveErr, historyErr)}
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !errors.Is(second.err, ErrChangedOnDisk) {
		t.Fatalf("expected one commit and one conflict, got %v and %v", first.err, second.err)
	}
	disk, err := individual.ReadDocument(part.Path)
	if err != nil || disk.Text != first.saved.Text {
		t.Fatalf("disk does not match the committed revision: %q (%v)", disk.Text, err)
	}
	filename := filepath.Join(folder, part.Path)
	versions, err := history.List(filename)
	if err != nil || len(versions) != 1 {
		t.Fatalf("expected one prior revision: %v (%v)", versions, err)
	}
	if text, err := history.Read(filename, versions[0]); err != nil || text != original {
		t.Fatal("the history entry does not match the text that was replaced")
	}
}

func TestHistoryWriteErrorKeepsCommittedDocument(t *testing.T) {
	vault, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = vault.Close() })
	before, err := vault.CreateDocument("Note.md", "# Before\n")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	after, saveErr, historyErr := vault.SaveDocumentWithHistory(before, "# After\n", VersionHistory{Directory: file})
	if saveErr != nil || historyErr == nil || after.Text != "# After\n" {
		t.Fatalf("the history error changed the commit result: %v, %v", saveErr, historyErr)
	}
	disk, err := vault.ReadDocument(before.Path)
	if err != nil || disk.Text != "# After\n" {
		t.Fatalf("disk content after the history error is %q (%v)", disk.Text, err)
	}
}
