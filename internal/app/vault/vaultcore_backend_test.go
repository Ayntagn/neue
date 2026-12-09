package vault

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
	"unsafe"
)

func TestNativeFastBackendScanAndSearch(t *testing.T) {
	root := t.TempDir()
	notes := map[string]string{
		"Alpha.md":          "---\ntitle: Alpha Note\ntags: [research/2026]\n---\n\n# Alpha Note\n\nLinks to [[Beta|Beta Alias]] with 潮汐信号.\n",
		"Research/Beta.md":  "# Beta\n\nSecond note referencing [[Alpha]].\n",
		"Archive/Alpha.md":  "# Alpha Note\n\nDuplicate title in Archive.\n",
	}
	for rel, content := range notes {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()

	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)
	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault via NativeFastBackend: %v", err)
	}
	if got := len(idx.Notes(root)); got != 3 {
		t.Fatalf("indexed %d notes, want 3", got)
	}
	hits := idx.Search("潮汐信号", root, 10)
	if len(hits) != 1 || hits[0].RelPath != "Alpha.md" {
		t.Fatalf("Search(\"潮汐信号\") = %+v, want Alpha.md", hits)
	}
	fuzzy, err := backend.FuzzyPaths(root, "rbeta", 5)
	if err != nil || len(fuzzy) == 0 || fuzzy[0].RelPath != "Research/Beta.md" {
		t.Fatalf("FuzzyPaths(\"rbeta\") = %+v, err=%v", fuzzy, err)
	}
	backlinks := idx.Backlinks(filepath.Join(root, "Research", "Beta.md"))
	if len(backlinks) != 1 || backlinks[0].SourceRel != "Alpha.md" {
		t.Fatalf("Backlinks(Beta) = %+v, want Alpha.md", backlinks)
	}
}

func TestTOMLFrontmatterScanVaultAndIndexFileParity(t *testing.T) {
	root := t.TempDir()
	notePath := filepath.Join(root, "TomlDoc.md")
	content := strings.Join([]string{
		"+++",
		`title = "TOML Deep Dive"`,
		`aliases = ["Toml Alias", "Second Alias"]`,
		`tags = ["research/toml", "#vault/core"]`,
		`status = "draft"`,
		`rating = 5`,
		"+++",
		"",
		"# Overview",
		"",
		"Body mentions #body/tag and [[TargetNote]].",
		"",
	}, "\n")
	if err := os.WriteFile(notePath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}

	// 1. Scan via Rust native FastBackend (ScanVault)
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	nativeIdx := NewIndex(mgr)
	nativeIdx.SetFastBackend(backend)
	if err := nativeIdx.IndexVault(root); err != nil {
		t.Fatalf("native IndexVault: %v", err)
	}
	nativeMeta, ok := nativeIdx.Note(notePath)
	if !ok {
		t.Fatal("native note missing after IndexVault")
	}

	// 2. Scan via single-file Go refresh (IndexFile)
	goIdx := NewIndex(mgr)
	if err := goIdx.IndexFile(notePath); err != nil {
		t.Fatalf("go IndexFile: %v", err)
	}
	goMeta, ok := goIdx.Note(notePath)
	if !ok {
		t.Fatal("go note missing after IndexFile")
	}

	if len(nativeMeta.Properties) == 0 {
		t.Fatal("native ScanVault lost TOML frontmatter Properties")
	}
	if !reflect.DeepEqual(nativeMeta.Properties, goMeta.Properties) {
		t.Fatalf("Properties mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Properties, goMeta.Properties)
	}
	if !reflect.DeepEqual(nativeMeta.Aliases, goMeta.Aliases) {
		t.Fatalf("Aliases mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Aliases, goMeta.Aliases)
	}
	if !reflect.DeepEqual(nativeMeta.Tags, goMeta.Tags) {
		t.Fatalf("Tags mismatch:\nnative=%+v\ngo    =%+v", nativeMeta.Tags, goMeta.Tags)
	}
}

func TestSlimVaultIndexLRUCacheBacklinksAndCompactManager(t *testing.T) {
	// Verify internal compact struct sizes stay strictly smaller than public DTOs.
	if unsafe.Sizeof(indexedNote{}) >= unsafe.Sizeof(NoteMeta{}) {
		t.Fatalf("indexedNote (%d B) should be smaller than NoteMeta (%d B)",
			unsafe.Sizeof(indexedNote{}), unsafe.Sizeof(NoteMeta{}))
	}
	if unsafe.Sizeof(compactWikilink{}) >= unsafe.Sizeof(WikilinkRef{}) {
		t.Fatalf("compactWikilink (%d B) should be smaller than WikilinkRef (%d B)",
			unsafe.Sizeof(compactWikilink{}), unsafe.Sizeof(WikilinkRef{}))
	}

	root := t.TempDir()
	dataDir := t.TempDir()
	const totalNotes = 300
	for i := 0; i < totalNotes; i++ {
		rel := fmt.Sprintf("folder/note-%03d.md", i)
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		linkLine := ""
		if i == 1 || i == 2 {
			linkLine = fmt.Sprintf("Context line from note %03d referencing [[note-000|Zero]].\n", i)
		}
		mentionLine := ""
		if i == 3 {
			mentionLine = "Unlinked prose mentioning Special Zero Alias without brackets.\n"
		}
		fm := ""
		if i == 0 {
			fm = "---\nauthor: Ada\naliases: [Special Zero Alias]\ntags: [group/zero]\n---\n"
		}
		content := fmt.Sprintf("%s# Heading %03d\n\nExcerpt body for note %03d.\n%s%s", fm, i, i, linkLine, mentionLine)
		if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	mgr, err := NewManager(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)

	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}

	// 1. Manager state must serialize compact JSON and keep idToPath sparse!
	stateRaw, err := os.ReadFile(filepath.Join(dataDir, "vaults.json"))
	if err != nil {
		t.Fatalf("read vaults.json: %v", err)
	}
	if bytes.Contains(stateRaw, []byte("\n  \"")) {
		t.Fatalf("vaults.json should use compact JSON encoding, got indented output")
	}
	mgr.mu.RLock()
	idMapLen := len(mgr.idToPath)
	mgr.mu.RUnlock()
	if idMapLen != 0 {
		t.Fatalf("expected sparse lazy idToPath (len 0) after IndexVault, got %d", idMapLen)
	}
	note0 := filepath.Join(root, "folder", "note-000.md")
	note0ID := stableIDForNormalized(note0)
	if resolved, ok := mgr.PathForID(note0ID); !ok || resolved != note0 {
		t.Fatalf("lazy PathForID(%q) = %q, %v; want %q", note0ID, resolved, ok, note0)
	}

	// 2. Native-backed VaultIndex must keep fallback body map completely empty.
	idx.mu.RLock()
	fbLen := len(idx.fallback)
	idx.mu.RUnlock()
	if fbLen != 0 {
		t.Fatalf("expected 0 fallback bodies for native vault, got %d", fbLen)
	}

	// 3. On-demand hydration for Note / NoteExcerpt / NoteProperties / NoteHeadings.
	m0, ok := idx.Note(note0)
	if !ok {
		t.Fatal("Note(note-000) missing")
	}
	if m0.Excerpt != "Excerpt body for note 000." {
		t.Fatalf("Note(note-000).Excerpt = %q", m0.Excerpt)
	}
	if len(m0.Properties) == 0 || len(m0.Headings) != 1 || m0.Headings[0].Text != "Heading 000" {
		t.Fatalf("unexpected hydrated Note(note-000): props=%+v headings=%+v", m0.Properties, m0.Headings)
	}
	if got := idx.NoteExcerpt(note0); got != m0.Excerpt {
		t.Fatalf("NoteExcerpt = %q, want %q", got, m0.Excerpt)
	}
	if props := idx.NoteProperties(note0); len(props) != len(m0.Properties) {
		t.Fatalf("NoteProperties = %+v, want %+v", props, m0.Properties)
	}
	if hs := idx.NoteHeadings(note0); len(hs) != 1 || hs[0].Text != "Heading 000" {
		t.Fatalf("NoteHeadings = %+v", hs)
	}

	// 4. Backlinks must hydrate accurate Context on demand only for linking notes.
	bls := idx.Backlinks(note0)
	if len(bls) != 2 {
		t.Fatalf("Backlinks(note-000) = %d, want 2: %+v", len(bls), bls)
	}
	if !strings.Contains(bls[0].Context, "Context line from note 001 referencing [[note-000|Zero]].") {
		t.Fatalf("unexpected backlink 0 context: %q", bls[0].Context)
	}
	if !strings.Contains(bls[1].Context, "Context line from note 002 referencing [[note-000|Zero]].") {
		t.Fatalf("unexpected backlink 1 context: %q", bls[1].Context)
	}

	// 5. UnlinkedMentions must find note-003 without leaking bodies into VaultIndex!
	mentions := idx.UnlinkedMentions(note0)
	if len(mentions) != 1 || mentions[0].SourceRel != "folder/note-003.md" {
		t.Fatalf("UnlinkedMentions(note-000) = %+v, want folder/note-003.md", mentions)
	}
	idx.mu.RLock()
	fbLenAfter := len(idx.fallback)
	idx.mu.RUnlock()
	if fbLenAfter != 0 {
		t.Fatalf("UnlinkedMentions leaked %d bodies into fallback map", fbLenAfter)
	}

	// 6. Querying all 300 notes must stay bounded at defaultNoteDetailCacheCap (256).
	for i := 0; i < totalNotes; i++ {
		p := filepath.Join(root, "folder", fmt.Sprintf("note-%03d.md", i))
		if _, ok := idx.Note(p); !ok {
			t.Fatalf("missing note %d", i)
		}
	}
	if got := idx.details.len(); got > defaultNoteDetailCacheCap {
		t.Fatalf("detail LRU cache exceeded bound: len=%d > cap=%d", got, defaultNoteDetailCacheCap)
	}
}

func TestSlimScanYAMLInlineCommentWikilinkResolution(t *testing.T) {
	root := t.TempDir()
	docPath := filepath.Join(root, "doc.md")
	refPath := filepath.Join(root, "ref.md")
	if err := os.WriteFile(docPath, []byte("---\ntitle: \"Friendly Name\" # public label\naliases: [\"Alias One\" # comment]\n---\n\nBody.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refPath, []byte("Links to [[Friendly Name]] and [[Alias One]].\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)

	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}

	normDoc, _ := normalizeAbsPath(docPath)
	if resolved, ok := idx.ResolveWikilink(refPath, "Friendly Name"); !ok || resolved != normDoc {
		t.Fatalf("ResolveWikilink(\"Friendly Name\") = %q, %v; want %q", resolved, ok, normDoc)
	}
	if resolved, ok := idx.ResolveWikilink(refPath, "Alias One"); !ok || resolved != normDoc {
		t.Fatalf("ResolveWikilink(\"Alias One\") = %q, %v; want %q", resolved, ok, normDoc)
	}
}

func stringSubsliceOf(sub, host string) bool {
	if len(sub) == 0 || len(host) == 0 {
		return false
	}
	sp := uintptr(unsafe.Pointer(unsafe.StringData(sub)))
	hp := uintptr(unsafe.Pointer(unsafe.StringData(host)))
	return sp >= hp && sp < hp+uintptr(len(host))
}

func TestSlimMetadataDetachedFromFileBufferAndBoundedMentions(t *testing.T) {
	root := t.TempDir()
	targetPath := filepath.Join(root, "TargetTopic.md")
	hugePath := filepath.Join(root, "HugeNote.md")

	if err := os.WriteFile(targetPath, []byte("# TargetTopic\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build a >512 KiB note with a very long line containing an unlinked mention.
	var sb strings.Builder
	sb.WriteString("---\ntitle: \"Huge Note Title\"\naliases: [HugeAlias]\ntags: [scale/mem]\n---\n")
	sb.WriteString("# Primary Heading\n\n")
	sb.WriteString("Reference [[TargetTopic#Section|DisplayLabel]] and #inline/tag here.\n")
	sb.WriteString(strings.Repeat("padding-before ", 60))
	sb.WriteString("Unlinked mention of TargetTopic inside a very long paragraph. ")
	sb.WriteString(strings.Repeat("padding-after ", 60))
	sb.WriteByte('\n')
	sb.WriteString(strings.Repeat("filler line to inflate raw buffer size cleanly\n", 12000))
	if err := os.WriteFile(hugePath, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	meta, err := scanMarkdownFile(hugePath, root, 1)
	if err != nil {
		t.Fatalf("scanMarkdownFile: %v", err)
	}
	if len(meta.body) < 500_000 {
		t.Fatalf("expected large body, got %d bytes", len(meta.body))
	}

	// Verify no retained string in NoteMeta or indexedNote aliases meta.body's backing array.
	checkDetached := func(label, s string) {
		t.Helper()
		if stringSubsliceOf(s, meta.body) {
			t.Fatalf("%s (%q) aliases full note body buffer!", label, s)
		}
	}
	checkDetached("meta.Title", meta.Title)
	checkDetached("meta.Excerpt", meta.Excerpt)
	for _, a := range meta.Aliases {
		checkDetached("meta.Alias", a)
	}
	for _, tg := range meta.Tags {
		checkDetached("meta.Tag", tg)
	}
	for _, h := range meta.Headings {
		checkDetached("meta.Heading", h.Text)
	}
	for _, wl := range meta.Wikilinks {
		checkDetached("meta.Wikilink.Target", wl.Target)
		checkDetached("meta.Wikilink.Heading", wl.Heading)
		checkDetached("meta.Wikilink.Alias", wl.Alias)
		checkDetached("meta.Wikilink.Raw", wl.Raw)
		checkDetached("meta.Wikilink.Context", wl.Context)
	}

	cn := compactFromNoteMeta(&meta)
	checkDetached("indexedNote.title", cn.title)
	for _, a := range cn.aliases {
		checkDetached("indexedNote.alias", a)
	}
	for _, tg := range cn.tags {
		checkDetached("indexedNote.tag", tg)
	}
	for _, wl := range cn.wikilinks {
		checkDetached("compactWikilink.target", wl.target)
		checkDetached("compactWikilink.heading", wl.heading)
		checkDetached("compactWikilink.alias", wl.alias)
	}

	// Verify UnlinkedMentions bounds Context to maxLinkContextBytes and detaches from body.
	idx := NewIndex(nil)
	if err := idx.IndexFile(targetPath); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexFile(hugePath); err != nil {
		t.Fatal(err)
	}
	mentions := idx.UnlinkedMentions(targetPath)
	if len(mentions) != 1 {
		t.Fatalf("UnlinkedMentions = %d, want 1: %+v", len(mentions), mentions)
	}
	ctx := mentions[0].Context
	if !utf8.ValidString(ctx) {
		t.Fatalf("UnlinkedMention.Context is not valid UTF-8: %q", ctx)
	}
	if len(ctx) > maxLinkContextBytes {
		t.Fatalf("UnlinkedMention.Context exceeded %d bytes: len=%d", maxLinkContextBytes, len(ctx))
	}
	if !strings.Contains(ctx, "TargetTopic") {
		t.Fatalf("UnlinkedMention.Context %q missing matched term TargetTopic", ctx)
	}
	normHuge, _ := normalizeAbsPath(hugePath)
	idx.mu.RLock()
	fbBody := idx.fallback[normHuge].body
	idx.mu.RUnlock()
	if stringSubsliceOf(ctx, fbBody) {
		t.Fatalf("UnlinkedMention.Context aliases fallback body buffer!")
	}
}

func TestDirectNotesMetaZeroIOAndVaultIndexedLifecycle(t *testing.T) {
	root := t.TempDir()
	noteA := filepath.Join(root, "sub", "alpha.md")
	noteB := filepath.Join(root, "sub", "beta.md")
	if err := os.MkdirAll(filepath.Dir(noteA), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteA, []byte("# Alpha\nAlpha excerpt body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noteB, []byte("# Beta\nBeta excerpt body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)

	// Before IndexVault, VaultIndexed/HasIndexedVault must report false.
	if idx.VaultIndexed(root) || idx.HasIndexedVault(root) || idx.VaultIndexed("") {
		t.Fatal("expected VaultIndexed == false before IndexVault")
	}

	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}

	if !idx.VaultIndexed(root) || !idx.HasIndexedVault(root) || !idx.VaultIndexed("") {
		t.Fatal("expected VaultIndexed == true after IndexVault")
	}

	// DirectNotesMeta must do ZERO disk I/O, ZERO excerpt hydration, and ZERO detail LRU churn.
	if err := os.Remove(noteA); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(noteB); err != nil {
		t.Fatal(err)
	}
	direct := idx.DirectNotesMeta(root, "sub")
	if len(direct) != 2 || direct[0].RelPath != "sub/alpha.md" || direct[1].RelPath != "sub/beta.md" {
		t.Fatalf("DirectNotesMeta = %+v, want [sub/alpha.md sub/beta.md]", direct)
	}
	if direct[0].Excerpt != "" || direct[1].Excerpt != "" {
		t.Fatalf("DirectNotesMeta should not hydrate excerpts, got %q / %q", direct[0].Excerpt, direct[1].Excerpt)
	}
	if got := idx.details.len(); got != 0 {
		t.Fatalf("DirectNotesMeta touched detail LRU cache: len=%d, want 0", got)
	}

	// SetVaultIndexed toggle & UnmountRoot clearing.
	idx.SetVaultIndexed(root, false)
	if idx.VaultIndexed(root) {
		t.Fatal("expected VaultIndexed == false after SetVaultIndexed(false)")
	}
	idx.SetVaultIndexed(root, true)
	if !idx.VaultIndexed(root) {
		t.Fatal("expected VaultIndexed == true after SetVaultIndexed(true)")
	}
	idx.UnmountRoot(root)
	if idx.VaultIndexed(root) || idx.VaultIndexed("") {
		t.Fatal("expected VaultIndexed == false after UnmountRoot")
	}
}

func TestIncrementalIndexFileAvoidsFullRebuildAndInternsResolvedPaths(t *testing.T) {
	root := t.TempDir()
	alphaPath := filepath.Join(root, "Projects", "Alpha.md")
	betaPath := filepath.Join(root, "Projects", "Beta.md")
	gammaPath := filepath.Join(root, "Archive", "Gamma.md")
	for _, p := range []string{alphaPath, betaPath, gammaPath} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(alphaPath, []byte("---\naliases: [AlphaAlias]\ntags: [old/tag, shared]\n---\n\n# Alpha\n\nLinks to [[Beta]] one two three.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(betaPath, []byte("# Beta\n\nBeta body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gammaPath, []byte("# Gamma\n\nGamma body.\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(root); err != nil {
		t.Fatal(err)
	}
	backend := NewNativeFastBackend(mgr)
	defer backend.Close()
	idx := NewIndex(mgr)
	idx.SetFastBackend(backend)

	if err := idx.IndexVault(root); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}
	if err := idx.TrimMemory(); err != nil {
		t.Fatalf("TrimMemory: %v", err)
	}

	idx.mu.RLock()
	rebuildsBefore := idx.rebuildCount
	idx.mu.RUnlock()
	_, wordsBefore, _ := idx.VaultStats(root)
	subBefore := idx.ChildSubfolders(root, "")
	var projWordsBefore int
	for _, s := range subBefore {
		if s.RelPath == "Projects" {
			projWordsBefore = s.WordCount
		}
	}

	// Verify backlinks initially point to Beta, not Gamma.
	if bl := idx.Backlinks(betaPath); len(bl) != 1 || bl[0].SourceRel != "Projects/Alpha.md" {
		t.Fatalf("initial Backlinks(Beta) = %+v", bl)
	}
	if bl := idx.Backlinks(gammaPath); len(bl) != 0 {
		t.Fatalf("initial Backlinks(Gamma) = %+v, want 0", bl)
	}

	// Edit Alpha.md body, word count, tags, and wikilinks while keeping same title/aliases/path.
	updatedAlpha := "---\naliases: [AlphaAlias]\ntags: [new/tag, shared]\n---\n\n# Alpha\n\nUpdated body linking to [[Gamma]] with many extra words alpha bravo charlie delta echo foxtrot.\n"
	if err := os.WriteFile(alphaPath, []byte(updatedAlpha), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexFile(alphaPath); err != nil {
		t.Fatalf("IndexFile(Alpha): %v", err)
	}

	idx.mu.RLock()
	rebuildsAfter := idx.rebuildCount
	normAlpha, _ := normalizeAbsPath(alphaPath)
	normGamma, _ := normalizeAbsPath(gammaPath)
	alphaNote := idx.notes[normAlpha]
	gammaNote := idx.notes[normGamma]
	var resolvedPtr, gammaPtr *byte
	if alphaNote != nil && len(alphaNote.wikilinks) > 0 {
		resolvedPtr = unsafe.StringData(alphaNote.wikilinks[0].resolvedPath)
	}
	if gammaNote != nil {
		gammaPtr = unsafe.StringData(gammaNote.path)
	}
	idx.mu.RUnlock()

	if rebuildsAfter != rebuildsBefore {
		t.Fatalf("incremental IndexFile triggered full rebuild: rebuildCount went %d -> %d", rebuildsBefore, rebuildsAfter)
	}
	if resolvedPtr == nil || resolvedPtr != gammaPtr {
		t.Fatal("expected incremental wikilink resolvedPath to intern target note's existing path string")
	}

	// Verify word count delta updated both VaultStats and ChildSubfolders.
	_, wordsAfter, _ := idx.VaultStats(root)
	if wordsAfter <= wordsBefore {
		t.Fatalf("expected VaultStats wordCount to grow after edit: %d -> %d", wordsBefore, wordsAfter)
	}
	var projWordsAfter int
	for _, s := range idx.ChildSubfolders(root, "") {
		if s.RelPath == "Projects" {
			projWordsAfter = s.WordCount
		}
	}
	if projWordsAfter-projWordsBefore != wordsAfter-wordsBefore {
		t.Fatalf("ChildSubfolders word delta (%d) != VaultStats word delta (%d)", projWordsAfter-projWordsBefore, wordsAfter-wordsBefore)
	}

	// Verify backlinks patched incrementally.
	if bl := idx.Backlinks(betaPath); len(bl) != 0 {
		t.Fatalf("post-edit Backlinks(Beta) = %+v, want 0", bl)
	}
	if bl := idx.Backlinks(gammaPath); len(bl) != 1 || bl[0].SourceRel != "Projects/Alpha.md" {
		t.Fatalf("post-edit Backlinks(Gamma) = %+v, want Alpha.md", bl)
	}

	// Verify inverted tag search reflects added and removed tags.
	if hits := idx.Search("#new/tag", root, 10); len(hits) != 1 || hits[0].RelPath != "Projects/Alpha.md" {
		t.Fatalf("Search(#new/tag) = %+v, want Projects/Alpha.md", hits)
	}
	if hits := idx.Search("#old/tag", root, 10); len(hits) != 0 {
		t.Fatalf("Search(#old/tag) = %+v, want 0", hits)
	}
	if hits := idx.Search("AlphaAlias", root, 10); len(hits) != 1 || hits[0].RelPath != "Projects/Alpha.md" {
		t.Fatalf("Search(AlphaAlias) = %+v, want Projects/Alpha.md", hits)
	}

	// Verify hydrated detail (excerpt, headings, properties) populated cleanly via UpdateAbsPathMeta.
	meta, ok := idx.Note(alphaPath)
	if !ok || !strings.Contains(meta.Excerpt, "Updated body linking to Gamma") || len(meta.Properties) == 0 || len(meta.Headings) != 1 {
		t.Fatalf("unexpected hydrated Note(Alpha): %+v", meta)
	}

	// Changing aliases MUST fall back to full rebuildDerivedLocked so global wikilink resolution updates.
	aliasEdited := "---\naliases: [AlphaAlias, BrandNewAlias]\ntags: [new/tag, shared]\n---\n\n# Alpha\n\nUpdated body linking to [[Gamma]].\n"
	if err := os.WriteFile(alphaPath, []byte(aliasEdited), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := idx.IndexFile(alphaPath); err != nil {
		t.Fatalf("IndexFile(alias edit): %v", err)
	}
	idx.mu.RLock()
	rebuildsAfterAlias := idx.rebuildCount
	idx.mu.RUnlock()
	if rebuildsAfterAlias != rebuildsBefore+1 {
		t.Fatalf("alias edit should trigger full rebuild: rebuildCount=%d, want %d", rebuildsAfterAlias, rebuildsBefore+1)
	}
	if resolved, ok := idx.ResolveWikilink(betaPath, "BrandNewAlias"); !ok || resolved != normAlpha {
		t.Fatalf("ResolveWikilink(BrandNewAlias) = %q, %v; want %q", resolved, ok, normAlpha)
	}
}

func TestHintsOnlyWatcherReconcileWithVaultIndexAndFallback(t *testing.T) {
	root := t.TempDir()
	absRoot, err := normalizeAbsPath(root)
	if err != nil {
		t.Fatal(err)
	}
	subDir := filepath.Join(absRoot, "sub")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(subDir, "existing.md")
	if err := os.WriteFile(existing, []byte("# Existing\nv1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	mgr, err := NewManager(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.MountVault(absRoot); err != nil {
		t.Fatal(err)
	}
	idx := NewIndex(mgr)
	if err := idx.IndexVault(absRoot); err != nil {
		t.Fatalf("IndexVault: %v", err)
	}

	differ := newHintDiffer(mgr, absRoot)
	if differ.fallbackSnap != nil {
		t.Fatalf("expected nil fallbackSnap when attached VaultIndex is indexed, got %d entries", len(differ.fallbackSnap))
	}

	// 1. Create a new note inside sub/ and reconcile sub/.
	created := filepath.Join(subDir, "created.md")
	if err := os.WriteFile(created, []byte("# Created\nhello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deltas := differ.reconcile("sub")
	if len(deltas) != 1 || deltas[0].Op != DeltaCreate || deltas[0].Path != created {
		t.Fatalf("reconcile create = %+v, want [DeltaCreate %s]", deltas, created)
	}
	if err := idx.IndexFile(created); err != nil {
		t.Fatal(err)
	}

	// 2. Modify created.md (size changes) and reconcile sub/.
	if err := os.WriteFile(created, []byte("# Created\nhello modified with more bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	deltas = differ.reconcile("sub")
	if len(deltas) != 1 || deltas[0].Op != DeltaWrite || deltas[0].Path != created {
		t.Fatalf("reconcile write = %+v, want [DeltaWrite %s]", deltas, created)
	}
	if err := idx.IndexFile(created); err != nil {
		t.Fatal(err)
	}

	// 3. Ignored files must NOT produce deltas, while non-markdown attachments emit DeltaAttachment.
	for _, rel := range []string{".hidden.md", ".tmp-save.md", "backup.md~", ".git/ignored.md", "node_modules/pkg/ignored.md"} {
		full := filepath.Join(absRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("ignored"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if deltas := differ.reconcile("."); len(deltas) != 0 {
		t.Fatalf("ignored files produced deltas: %+v", deltas)
	}
	attachFile := filepath.Join(absRoot, "Report.pdf")
	if err := os.WriteFile(attachFile, []byte("%PDF-1.7"), 0o600); err != nil {
		t.Fatal(err)
	}
	if deltas := differ.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaAttachment {
		t.Fatalf("attachment create deltas = %+v, want [DeltaAttachment]", deltas)
	}
	if deltas := differ.reconcile("."); len(deltas) != 0 {
		t.Fatalf("unchanged attachment produced deltas: %+v", deltas)
	}
	if err := os.Remove(attachFile); err != nil {
		t.Fatal(err)
	}
	if deltas := differ.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaAttachment {
		t.Fatalf("attachment remove deltas = %+v, want [DeltaAttachment]", deltas)
	}

	// 4. Vault root theme file (.incipit-theme.json) create + remove.
	themeFile := filepath.Join(absRoot, vaultThemeFileName)
	if err := os.WriteFile(themeFile, []byte(`{"id":"custom"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if deltas := differ.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaCreate || deltas[0].Path != themeFile {
		t.Fatalf("theme create deltas = %+v, want [DeltaCreate %s]", deltas, themeFile)
	}
	if err := os.Remove(themeFile); err != nil {
		t.Fatal(err)
	}
	if deltas := differ.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaRemove || deltas[0].Path != themeFile {
		t.Fatalf("theme remove deltas = %+v, want [DeltaRemove %s]", deltas, themeFile)
	}

	// 5. Deleting the entire subfolder sub/ must emit DeltaRemove for both indexed notes inside sub/ plus sub/ itself.
	if err := os.RemoveAll(subDir); err != nil {
		t.Fatal(err)
	}
	deltas = differ.reconcile("sub")
	noteRemoves, dirRemoves := 0, 0
	for _, d := range deltas {
		if d.Op == DeltaRemove {
			if d.IsDir {
				dirRemoves++
			} else {
				noteRemoves++
			}
		}
	}
	if noteRemoves != 2 || dirRemoves != 1 {
		t.Fatalf("subfolder delete deltas = %+v, want 2 note DeltaRemove + 1 dir DeltaRemove", deltas)
	}

	// 6. Standalone hintDiffer without an attached VaultIndex falls back cleanly.
	standaloneDir := t.TempDir()
	absStandalone, _ := normalizeAbsPath(standaloneDir)
	fbDiffer := newHintDiffer(nil, absStandalone)
	solo := filepath.Join(absStandalone, "solo.md")
	if err := os.WriteFile(solo, []byte("# Solo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if deltas := fbDiffer.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaCreate || deltas[0].Path != solo {
		t.Fatalf("fallback create = %+v, want [DeltaCreate %s]", deltas, solo)
	}
	if err := os.Remove(solo); err != nil {
		t.Fatal(err)
	}
	if deltas := fbDiffer.reconcile("."); len(deltas) != 1 || deltas[0].Op != DeltaRemove || deltas[0].Path != solo {
		t.Fatalf("fallback remove = %+v, want [DeltaRemove %s]", deltas, solo)
	}
}
