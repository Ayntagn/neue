package vaultindex

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"cyberwriter/internal/core/workspace"
)

func TestRefreshMetadataPathsMatchesFullAfterLinkAndPathChanges(t *testing.T) {
	vault := metadataVault(t, map[string]string{
		"A/Topic.md":     "[[Middle]] #earlier",
		"From/Origin.md": "[[Topic]] [[Topic.md]] [[A/Topic]] [[../A/Topic]] [[Future]] [one](../Future.md) [two](../Future)",
		"From/Peer.md":   "[[Origin]] [[Future]] [escaped path](../Future%20Note.md)",
		"Middle.md":      "[[Topic]] [[Origin]] #middle",
		"Z/Unrelated.md": "Some unrelated text. #other",
		"Z/Unique.md":    "[[Middle]]",
	})
	index := fullMetadata(t, vault, metadataEntries(t, vault))
	check := func(paths ...string) {
		t.Helper()
		entries := metadataEntries(t, vault)
		updated := refreshMetadataPaths(t, index, vault, entries, paths)
		assertSameMetadata(t, updated, fullMetadata(t, vault, entries))
		index = updated
	}
	const source = "From/Origin.md"
	if got := entryPaths(index.LinksFrom(source)); !slices.Equal(got, []string{"A/Topic.md"}) {
		t.Fatalf("initial links = %v", got)
	}
	before := index
	beforeCopy := fullMetadata(t, vault, metadataEntries(t, vault))
	writeMetadataFile(t, vault.RootPath(), source, "---\ntitle: Edited title\naliases: [Edited alias]\ntags: [edited]\n---\n# Edited heading\n\n[[Topic#section|label]] [[Future]] [relative](../Future)\n\n`[[Unique]]` #inline\n")
	check(source)
	rows, err := index.Query("TABLE title, aliases FROM #edited")
	if err != nil || len(rows.Rows) != 1 || !slices.Equal(rows.Rows[0].Cells, []string{"Edited title", "Edited alias"}) {
		t.Fatalf("edited properties = %+v, %v", rows, err)
	}
	if got := entryPaths(index.GraphTagFiles("edited")); !slices.Equal(got, []string{source}) {
		t.Fatalf("edited graph tag = %v", got)
	}
	if got := index.WikiLinksFrom(source); len(got) != 3 || got[2].Name != "unique" {
		t.Fatalf("raw graph link extraction = %v", got)
	}
	assertSameMetadata(t, before, beforeCopy)

	writeMetadataFile(t, vault.RootPath(), "Z/Topic.md", "[[Origin]] #later")
	check("Z/Topic.md")
	if got := entryPaths(index.LinksFrom(source)); len(got) != 0 {
		t.Fatalf("ambiguous bare name links = %v", got)
	}
	if got := index.WikiLinksFrom("A/Topic.md"); !slices.Equal(got, []WikiLinkTarget{{Name: "origin", Path: source}}) {
		t.Fatalf("duplicate graph source selection = %v", got)
	}
	writeMetadataFile(t, vault.RootPath(), "From/Topic.markdown", "[[Topic]]")
	check("From/Topic.markdown")
	if got := entryPaths(index.LinksFrom(source)); !slices.Equal(got, []string{"From/Topic.markdown"}) {
		t.Fatalf("local bare name links = %v", got)
	}
	writeMetadataFile(t, vault.RootPath(), "Z/Topic.md", "Content without links.")
	check("Z/Topic.md")
	removeMetadataFile(t, vault.RootPath(), "From/Topic.markdown")
	check("From/Topic.markdown")
	removeMetadataFile(t, vault.RootPath(), "Z/Topic.md")
	check("Z/Topic.md")
	if got := entryPaths(index.LinksFrom(source)); !slices.Equal(got, []string{"A/Topic.md"}) {
		t.Fatalf("links after duplicate removal = %v", got)
	}
	writeMetadataFile(t, vault.RootPath(), "Future.md", "[[From/Origin]] #new")
	writeMetadataFile(t, vault.RootPath(), "Future Note.md", "#new")
	check("Future.md", "Future Note.md")
	writeMetadataFile(t, vault.RootPath(), "Future.markdown", "")
	check("Future.markdown")
	if got := entryPaths(index.LinksFrom(source)); !slices.Equal(got, []string{"A/Topic.md"}) {
		t.Fatalf("links after adding a same-stem extension = %v", got)
	}
	const moved = "Z/Origin renamed.md"
	if err := os.Rename(filepath.Join(vault.RootPath(), source), filepath.Join(vault.RootPath(), moved)); err != nil {
		t.Fatal(err)
	}
	check(source, moved)
	if got := entryPaths(index.GraphTagFiles("edited")); !slices.Equal(got, []string{moved}) {
		t.Fatalf("tagged path after cross-directory rename = %v", got)
	}
}

func TestRefreshMetadataPathsReadsSameSizeRewriteWithOldListing(t *testing.T) {
	const name = "Writing.md"
	vault := metadataVault(t, map[string]string{name: "[[Other]] #copper", "Other.md": "[[Writing]]"})
	filename := filepath.Join(vault.RootPath(), name)
	stamp := time.Unix(1700000000, 123456000)
	if err := os.Chtimes(filename, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	entries := metadataEntries(t, vault)
	previous := fullMetadata(t, vault, entries)
	writeMetadataFile(t, vault.RootPath(), name, "[[Other]] #silver")
	if err := os.Chtimes(filename, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	updated := refreshMetadataPaths(t, previous, vault, entries, []string{name})
	assertSameMetadata(t, updated, fullMetadata(t, vault, entries))
	if !slices.Equal(previous.Tags(name), []string{"copper"}) || !slices.Equal(updated.Tags(name), []string{"silver"}) {
		t.Fatalf("tags before and after rewrite = %v, %v", previous.Tags(name), updated.Tags(name))
	}
}

func TestRefreshMetadataPathsFallsBackWhenScopeOrVersionsAreUncertain(t *testing.T) {
	for _, tc := range []struct {
		name, otherSource string
		hints             func() []string
	}{
		{name: "unknown scope", hints: func() []string { return nil }},
		{name: "dirty directory", hints: func() []string { return []string{"."} }},
		{name: "large change set", hints: func() []string {
			paths := make([]string, 1024)
			for i := range paths {
				paths[i] = fmt.Sprintf("Moved/%d.md", i)
			}
			return paths
		}},
		{name: "untrusted read version", otherSource: "\xff", hints: func() []string { return []string{"Broken.md"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vault := metadataVault(t, map[string]string{"Original.md": "#before", "Broken.md": tc.otherSource})
			entries := metadataEntries(t, vault)
			previous := fullMetadata(t, vault, entries)
			writeMetadataFile(t, vault.RootPath(), "Original.md", "#after")
			updated := refreshMetadataPaths(t, previous, vault, entries, tc.hints())
			assertSameMetadata(t, updated, fullMetadata(t, vault, entries))
			if !slices.Equal(updated.Tags("Original.md"), []string{"after"}) {
				t.Fatalf("fallback left the changed tags stale: %v", updated.Tags("Original.md"))
			}
		})
	}
}

func TestRefreshMetadataPathsReadsOnlyTheKnownChanges(t *testing.T) {
	const saved = "Saved.md"
	const later = "Later.md"
	vault := metadataVault(t, map[string]string{saved: "[[Later]] #copper", later: "[[Saved]] #far"})
	entries := metadataEntries(t, vault)
	previous := fullMetadata(t, vault, entries)
	if previous.metadata == nil {
		t.Skip("the fixture volume does not supply reusable note versions")
	}
	writeMetadataFile(t, vault.RootPath(), saved, "[[Later]] #silver")
	want := fullMetadata(t, vault, entries)
	// A second write after the listing belongs to the next refresh batch.
	writeMetadataFile(t, vault.RootPath(), later, "[[Saved]] #near")
	updated := refreshMetadataPaths(t, previous, vault, entries, []string{saved})
	assertSameMetadata(t, updated, want)
	updated = refreshMetadataPaths(t, updated, vault, entries, []string{later})
	assertSameMetadata(t, updated, fullMetadata(t, vault, entries))
}

func TestRefreshMetadataPathsFallsBackOnLargeLinkFanout(t *testing.T) {
	const changed = "Included in full scan.md"
	notes := map[string]string{changed: "#before"}
	for i := range maxMetadataDependents + 1 {
		notes[fmt.Sprintf("Folder/Source%d.md", i)] = "[[Late]]"
	}
	vault := metadataVault(t, notes)
	previous := fullMetadata(t, vault, metadataEntries(t, vault))
	if previous.metadata == nil {
		t.Skip("the fixture volume does not supply reusable note versions")
	}
	writeMetadataFile(t, vault.RootPath(), "Late.md", "A new target")
	entries := metadataEntries(t, vault)
	writeMetadataFile(t, vault.RootPath(), changed, "#after")
	updated := refreshMetadataPaths(t, previous, vault, entries, []string{"Late.md"})
	if !slices.Equal(updated.Tags(changed), []string{"after"}) {
		t.Fatalf("high fanout should include all changes via the full refresh: %v", updated.Tags(changed))
	}
	assertSameMetadata(t, updated, fullMetadata(t, vault, entries))
}

func TestRefreshMetadataPathsMatchesFullAcrossMixedChanges(t *testing.T) {
	paths := []string{"A/Dupe.md", "A/Second.md", "B/Dupe.MD", "B/Second.markdown", "C/Dupe.markdown", "Dupe.md", "Second.md"}
	contents := []string{
		"[[Dupe]] [[Second]] [[../Second.md]] #common",
		"`[[Second]]` #example",
		"[local](Second) [[A/Dupe]] [[Dupe.md]]",
		"[[Second#section|label]] [[../../Dupe]] #common",
		"---\ntitle: Title\naliases: [Second]\ntags: [common]\n---\n[[Dupe]]",
		"No links.",
	}
	notes := map[string]string{"Fixed.md": "[[Dupe]] [[Second]]"}
	vault := metadataVault(t, notes)
	index := fullMetadata(t, vault, metadataEntries(t, vault))
	if index.metadata == nil {
		t.Skip("the fixture volume does not supply reusable note versions")
	}
	rng := rand.New(rand.NewSource(2))
	for range 150 {
		dirty := make([]string, 0, 2)
		for range 1 + rng.Intn(2) {
			path := paths[rng.Intn(len(paths))]
			if _, present := notes[path]; present && rng.Intn(3) == 0 {
				removeMetadataFile(t, vault.RootPath(), path)
				delete(notes, path)
			} else {
				text := contents[rng.Intn(len(contents))]
				writeMetadataFile(t, vault.RootPath(), path, text)
				notes[path] = text
			}
			dirty = append(dirty, path)
		}
		entries := metadataEntries(t, vault)
		index = refreshMetadataPaths(t, index, vault, entries, dirty)
		assertSameMetadata(t, index, fullMetadata(t, vault, entries))
	}
}

func TestRefreshMetadataPathsKeepsPreviousSnapshotReadable(t *testing.T) {
	vault := metadataVault(t, map[string]string{
		"A/Topic.md": "[[Other]] #topic",
		"Other.md":   "[[Topic]] #other",
	})
	entries := metadataEntries(t, vault)
	previous := fullMetadata(t, vault, entries)
	before := fullMetadata(t, vault, entries)
	writeMetadataFile(t, vault.RootPath(), "Z/Topic.md", "[[New target]] #new")
	entries = metadataEntries(t, vault)
	after := fullMetadata(t, vault, entries)
	for i := range 4 {
		t.Run(fmt.Sprintf("reader%d", i), func(t *testing.T) {
			t.Parallel()
			for range 24 {
				assertSameMetadata(t, previous, before)
				updated := refreshMetadataPaths(t, previous, vault, entries, []string{"Z/Topic.md"})
				assertSameMetadata(t, updated, after)
			}
		})
	}
}

func BenchmarkMetadataRefresh4501(b *testing.B) {
	const changing = "Computation Notes.md"
	prose := strings.Repeat("A synthetic paragraph about memory, concurrent tasks, and persistent storage.\n\n", 1565)
	contents := []string{
		"---\ntitle: Computation notes\naliases: [Systems]\ntags: [first]\n---\n[[Reference 00000]]\n\n" + prose,
		"---\ntitle: Computer systems\naliases: [Computation]\ntags: [second]\n---\n[[Reference 00001]]\n\n" + prose,
	}
	notes := make(map[string]string, 4501)
	notes[changing] = contents[0]
	for i := range 4500 {
		notes[fmt.Sprintf("Reference %05d.md", i)] = fmt.Sprintf("# Reference %d\n\nA short synthetic reference. [[Reference %05d]] #reference\n", i, (i+1)%4500)
	}
	vault := metadataVault(b, notes)
	entries := metadataEntries(b, vault)
	for _, incremental := range []bool{false, true} {
		label := "Full"
		if incremental {
			label = "Paths"
		}
		b.Run(label, func(b *testing.B) {
			previous := fullMetadata(b, vault, entries)
			if incremental && previous.metadata == nil {
				b.Skip("the fixture volume does not supply reusable note versions")
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				b.StopTimer()
				i ^= 1
				writeMetadataFile(b, vault.RootPath(), changing, contents[i])
				b.StartTimer()
				if incremental {
					previous = refreshMetadataPaths(b, previous, vault, entries, []string{changing})
				} else {
					var err error
					previous, err = previous.RefreshMetadata(vault, entries)
					if err != nil {
						b.Fatal(err)
					}
				}
			}
			if got := previous.Tags(changing); len(got) != 1 || got[0] != []string{"first", "second"}[i] {
				b.Fatalf("benchmark did not refresh the changing note: %v", got)
			}
		})
	}
}

func metadataVault(t testing.TB, notes map[string]string) *workspace.Vault {
	t.Helper()
	root := t.TempDir()
	for path, content := range notes {
		writeMetadataFile(t, root, path, content)
	}
	vault, err := workspace.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { vault.Close() })
	return vault
}

func writeMetadataFile(t testing.TB, root, relative, text string) {
	t.Helper()
	filename := filepath.Join(root, filepath.FromSlash(relative))
	if err := os.MkdirAll(filepath.Dir(filename), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filename, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func removeMetadataFile(t *testing.T, root, relative string) {
	t.Helper()
	if err := os.Remove(filepath.Join(root, filepath.FromSlash(relative))); err != nil {
		t.Fatal(err)
	}
}

func metadataEntries(t testing.TB, vault *workspace.Vault) []workspace.Entry {
	t.Helper()
	entries, err := vault.SidebarEntries(true)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func fullMetadata(t testing.TB, vault *workspace.Vault, entries []workspace.Entry) *Index {
	t.Helper()
	var previous *Index
	index, err := previous.RefreshMetadata(vault, entries)
	if err != nil {
		t.Fatal(err)
	}
	return index
}

func refreshMetadataPaths(t testing.TB, previous *Index, vault *workspace.Vault, entries []workspace.Entry, paths []string) *Index {
	t.Helper()
	index, err := previous.RefreshMetadataPaths(vault, entries, paths)
	if err != nil {
		t.Fatal(err)
	}
	return index
}

func assertSameMetadata(t *testing.T, got, want *Index) {
	t.Helper()
	if !reflect.DeepEqual(got.notes, want.notes) {
		t.Fatalf("parsed notes differ from full refresh")
	}
	if !reflect.DeepEqual(got.Graph(), want.Graph()) {
		t.Fatalf("graph differs from full refresh\n got %+v\nwant %+v", got.Graph(), want.Graph())
	}
	if !reflect.DeepEqual(got.Edges(), want.Edges()) {
		t.Fatalf("edges differ from full refresh\n got %v\nwant %v", got.Edges(), want.Edges())
	}
	if !reflect.DeepEqual(got.wikiLinks, want.wikiLinks) ||
		!reflect.DeepEqual(got.wikiBacklinks, want.wikiBacklinks) || !reflect.DeepEqual(got.graphTagFiles, want.graphTagFiles) {
		t.Fatal("indexed links or tags differ from full refresh")
	}
	if (got.metadata == nil) != (want.metadata == nil) ||
		got.metadata != nil && !reflect.DeepEqual(got.metadata.dependents, want.metadata.dependents) {
		t.Fatal("link dependencies differ from full refresh")
	}
	for _, n := range want.notes {
		path := n.entry.Path
		for _, pair := range []struct {
			name string
			got  any
			want any
		}{
			{"outgoing", got.LinksFrom(path), want.LinksFrom(path)},
			{"incoming", got.Backlinks(path), want.Backlinks(path)},
			{"neighbors", got.Neighbors(path), want.Neighbors(path)},
			{"Wikilinks", got.WikiLinksFrom(path), want.WikiLinksFrom(path)},
			{"WikiBacklinks", got.WikiBacklinks(path), want.WikiBacklinks(path)},
			{"tags", got.Tags(path), want.Tags(path)},
		} {
			if !reflect.DeepEqual(pair.got, pair.want) {
				t.Errorf("%s for %s = %v, want %v", pair.name, path, pair.got, pair.want)
			}
		}
	}
	for _, tag := range want.Graph().Tags {
		if a, b := got.GraphTagFiles(tag.Name), want.GraphTagFiles(tag.Name); !reflect.DeepEqual(a, b) {
			t.Errorf("files for tag %s = %v, want %v", tag.Name, a, b)
		}
	}
}
