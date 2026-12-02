package shortsearch

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReaderTracksChangedVersionsAndPostings(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "index #100%.sqlite3")
	writer := openStore(t, filename)
	documents := []Document{
		{"matching.md", "1", "潮汐观测"},
		{"fresh.md", "1", "风速观测"},
		{"stale.md", "1", "海岸测量"},
		{"unknown.md", "", "风速观测"},
		{"outside.md", "1", "潮汐观测"},
	}
	if err := writer.Update(ctx, documents, nil); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReader(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	lookup := func(query string, want ...string) CandidateSnapshot {
		t.Helper()
		got, err := reader.Lookup(ctx, query)
		if err != nil || !maps.Equal(got.Matches, pathSet(want...)) {
			t.Fatalf("Lookup(%q) = %v, %v; want %v", query, got.Matches, err, want)
		}
		return got
	}
	first := lookup("潮汐", "matching.md", "outside.md")
	if first.Version("matching.md") != "1" || first.Version("missing.md") != "" || first.Version("unknown.md") != "" {
		t.Fatalf("wrong initial versions: %v", first.versions)
	}
	if err := writer.Update(ctx, []Document{{"stale.md", "2", "涨潮记录"}}, []string{"matching.md"}); err != nil {
		t.Fatal(err)
	}
	lookup("潮汐", "outside.md")
	updated := lookup("涨潮", "stale.md")
	if updated.Version("matching.md") != "" || updated.Version("fresh.md") != "1" || updated.Version("stale.md") != "2" {
		t.Fatalf("wrong versions after the writer committed: %v", updated.versions)
	}
	if first.Version("matching.md") != "1" || first.Version("stale.md") != "1" {
		t.Fatalf("writer changed a previous view: %v", first.versions)
	}
}

func TestOpenReaderDoesNotCreateDatabase(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "missing.sqlite3")
	reader, err := OpenReader(t.Context(), filename)
	if reader != nil {
		_ = reader.Close()
	}
	if _, statErr := os.Stat(filename); !errors.Is(statErr, os.ErrNotExist) || err == nil {
		t.Fatalf("OpenReader returned %v; stat returned %v, want absent database", err, statErr)
	}
}

func TestReaderRebuildsVersionsAfterChangeHistoryExpires(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "search.sqlite")
	writer := openStore(t, filename)
	if err := writer.Update(ctx, []Document{{"edited.md", "before", "潮汐观测"}}, nil); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReader(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	before, err := reader.Lookup(ctx, "潮汐")
	if err != nil || before.Version("edited.md") != "before" {
		t.Fatalf("initial Lookup: %+v, %v", before, err)
	}
	changed := []Document{{"edited.md", "after", "风速观测"}}
	for i := range lookupChangeHistory {
		changed = append(changed, Document{fmt.Sprintf("note%03d.md", i), "new", "海岸测量"})
	}
	if err := writer.Update(ctx, changed, nil); err != nil {
		t.Fatal(err)
	}
	after, err := reader.Lookup(ctx, "潮汐")
	if err != nil || after.Version("edited.md") != "after" || len(after.Matches) != 0 {
		t.Fatalf("Lookup after journal prune: version %q, matches %v, error %v", after.Version("edited.md"), after.Matches, err)
	}
}

func TestReaderRebuildsVersionsAfterCacheReplacement(t *testing.T) {
	ctx := t.Context()
	directory := t.TempDir()
	filename := filepath.Join(directory, "search.sqlite")
	build := func(name, path, version string) {
		t.Helper()
		writer := openStore(t, name)
		if err := writer.Update(ctx, []Document{{path, version, "潮汐观测"}}, nil); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
	}
	build(filename, "first.md", "v1")
	reader, err := OpenReader(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	// Force the connection to reopen while the reader retains a snapshot.
	reader.db.SetMaxIdleConns(0)
	before, err := reader.Lookup(ctx, "潮汐")
	if err != nil || before.Version("first.md") != "v1" {
		t.Fatalf("initial Lookup: %+v, %v", before, err)
	}
	replacement := filepath.Join(directory, "replacement.sqlite")
	build(replacement, "second.md", "v2")
	if err := os.Rename(replacement, filename); err != nil {
		t.Fatal(err)
	}
	after, err := reader.Lookup(ctx, "潮汐")
	if err != nil || after.Version("first.md") != "" || after.Version("second.md") != "v2" || !maps.Equal(after.Matches, pathSet("second.md")) {
		t.Fatalf("Lookup after replacing the cache: %+v, %v", after, err)
	}
}

func TestReaderLookupCancelsOnWriterLockAndRecovers(t *testing.T) {
	ctx := t.Context()
	filename := filepath.Join(t.TempDir(), "search.sqlite")
	writer := openStore(t, filename)
	if err := writer.Update(ctx, []Document{{"note.md", "v1", "潮汐观测"}}, nil); err != nil {
		t.Fatal(err)
	}
	reader, err := OpenReader(ctx, filename)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	if _, err := reader.Lookup(ctx, "潮汐"); err != nil {
		t.Fatal(err)
	}
	connection, err := writer.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = connection.Close() })
	if _, err := connection.ExecContext(ctx, `BEGIN EXCLUSIVE`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = connection.ExecContext(context.Background(), `ROLLBACK`) })
	limited, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	if got, err := reader.Lookup(limited, "潮汐"); err == nil || got.Version("note.md") != "" {
		t.Fatalf("Lookup while locked returned a proof: %+v, %v", got, err)
	}
	if _, err := connection.ExecContext(ctx, `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	got, err := reader.Lookup(ctx, "潮汐")
	if err != nil || got.Version("note.md") != "v1" || !maps.Equal(got.Matches, pathSet("note.md")) {
		t.Fatalf("Lookup after unlock: %+v, %v", got, err)
	}
}
