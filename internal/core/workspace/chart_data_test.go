package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestChartDataChangedWhenBareNameBecomesAmbiguous(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"one", "two"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(dir string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(root, dir, "data.csv"), []byte("x\n1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("one")
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	original := vault.FindChartData("Note.md", "data.csv")
	if original.Path != "one/data.csv" {
		t.Fatalf("original binding = %+v", original)
	}
	write("two")
	if !vault.ChartDataChanged(original, "Note.md", "data.csv") {
		t.Fatal("a second data.csv did not invalidate the now-ambiguous lookup")
	}
}
