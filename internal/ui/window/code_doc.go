package window

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	codeHistoryLimit       = 500
	codeTypingGroupWindow  = 750 * time.Millisecond
	codeExternalPollPeriod = 1500 * time.Millisecond
	codeMaxDirectFileBytes = 8 << 20 // 8 MiB safety guard
)

type codeHistEntry struct {
	snap ui.TextSnapshot
	sel  [2]int
	at   time.Time
}

type codeHistory struct {
	undo   []codeHistEntry
	redo   []codeHistEntry
	typing bool
	lastAt time.Time
}

func (h *codeHistory) clear() {
	h.undo = h.undo[:0]
	h.redo = h.redo[:0]
	h.typing = false
	h.lastAt = time.Time{}
}

func (h *codeHistory) push(snap ui.TextSnapshot, sel [2]int, now time.Time, groupTyping bool) {
	h.redo = h.redo[:0]
	if groupTyping && h.typing && len(h.undo) > 0 && now.Sub(h.lastAt) <= codeTypingGroupWindow {
		h.lastAt = now
		return
	}
	if len(h.undo) >= codeHistoryLimit {
		copy(h.undo, h.undo[1:])
		h.undo = h.undo[:codeHistoryLimit-1]
	}
	h.undo = append(h.undo, codeHistEntry{snap: snap, sel: sel, at: now})
	h.typing = groupTyping
	h.lastAt = now
}

func (h *codeHistory) breakTyping() {
	h.typing = false
}

func (h *codeHistory) doUndo(buf *ui.TextBuffer, curSel [2]int) ([2]int, bool) {
	if len(h.undo) == 0 || buf == nil {
		return curSel, false
	}
	last := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	h.redo = append(h.redo, codeHistEntry{snap: buf.Snapshot(), sel: curSel, at: time.Now()})
	h.typing = false
	buf.Restore(last.snap)
	return last.sel, true
}

func (h *codeHistory) doRedo(buf *ui.TextBuffer, curSel [2]int) ([2]int, bool) {
	if len(h.redo) == 0 || buf == nil {
		return curSel, false
	}
	next := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	h.undo = append(h.undo, codeHistEntry{snap: buf.Snapshot(), sel: curSel, at: time.Now()})
	h.typing = false
	buf.Restore(next.snap)
	return next.sel, true
}

// codeDoc owns the editable UTF-8 text buffer, manual-save dirty state,
// external-change tracking, indentation settings, and undo history for a
// minimalist code file page.
type codeDoc struct {
	mu sync.Mutex

	path        string
	buf         *ui.TextBuffer
	language    string
	displayLang string
	crlf        bool
	useTabs     bool
	tabSize     int
	readOnly    bool

	fileExists       bool
	fileMode         os.FileMode
	savedVersion     uint64
	diskModTime      time.Time
	diskSize         int64
	diskHash         [32]byte
	lastDiskCheck    time.Time
	externalConflict bool
	saveErr          error
	savedAt          time.Time

	lastSnap    ui.TextSnapshot
	lastVersion uint64
	lastSel     [2]int
	hist        codeHistory
}

func loadCodeDoc(path string, readOnly bool) (*codeDoc, error) {
	clean := filepath.Clean(path)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = filepath.Clean(abs)
	}
	doc := &codeDoc{
		path:     clean,
		buf:      ui.NewTextBuffer(""),
		tabSize:  4,
		fileMode: 0o644,
		readOnly: readOnly,
	}

	info, err := os.Stat(clean)
	switch {
	case err == nil:
		if info.IsDir() {
			return nil, fmt.Errorf("code: %s is a directory", clean)
		}
		if info.Size() > codeMaxDirectFileBytes {
			return nil, fmt.Errorf("code: %s is too large (%d bytes, max %d)", clean, info.Size(), codeMaxDirectFileBytes)
		}
		raw, rerr := os.ReadFile(clean)
		if rerr != nil {
			return nil, fmt.Errorf("code: read %s: %w", clean, rerr)
		}
		doc.applyLoadedBytes(raw, info)
	case errors.Is(err, os.ErrNotExist):
		doc.fileExists = false
		doc.savedVersion = doc.buf.Version()
		doc.language, doc.displayLang = codeLanguageForPath(clean, "")
		doc.useTabs, doc.tabSize = defaultIndentForLanguage(doc.language)
	default:
		return nil, fmt.Errorf("code: stat %s: %w", clean, err)
	}

	doc.lastSnap = doc.buf.Snapshot()
	doc.lastVersion = doc.buf.Version()
	doc.lastDiskCheck = time.Now()
	return doc, nil
}

func (d *codeDoc) applyLoadedBytes(raw []byte, info os.FileInfo) {
	d.diskHash = sha256.Sum256(raw)
	d.fileExists = true
	if info != nil {
		d.diskModTime = info.ModTime()
		d.diskSize = info.Size()
		if perm := info.Mode().Perm(); perm != 0 {
			d.fileMode = perm
		}
	}
	text := string(raw)
	d.crlf = strings.Contains(text, "\r\n")
	if d.crlf {
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	// Strip UTF-8 BOM if present for clean editing.
	text = strings.TrimPrefix(text, "\uFEFF")
	d.buf.Set(text)
	d.savedVersion = d.buf.Version()
	d.externalConflict = false
	d.saveErr = nil
	d.language, d.displayLang = codeLanguageForPath(d.path, text)
	d.useTabs, d.tabSize = detectCodeIndent(text, d.language)
}

func (d *codeDoc) dirty() bool {
	if d == nil || d.buf == nil {
		return false
	}
	if !d.fileExists {
		return d.buf.Len() > 0 || d.buf.Version() != d.savedVersion
	}
	return d.buf.Version() != d.savedVersion
}

func (d *codeDoc) baseName() string {
	if d == nil || d.path == "" {
		return ""
	}
	return filepath.Base(d.path)
}

// save writes the current buffer atomically to disk (manual ⌘S save).
func (d *codeDoc) save() error {
	if d == nil || d.buf == nil {
		return errors.New("code: nil document")
	}
	if d.readOnly {
		return errors.New("code: file is read-only")
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	content := d.buf.String()
	if d.crlf {
		content = strings.ReplaceAll(content, "\n", "\r\n")
	}
	raw := []byte(content)

	dir := filepath.Dir(d.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		d.saveErr = err
		return err
	}
	tmp, err := os.CreateTemp(dir, ".neue-code-*.tmp")
	if err != nil {
		d.saveErr = err
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		d.saveErr = err
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		d.saveErr = err
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		d.saveErr = err
		return err
	}
	mode := d.fileMode
	if mode == 0 {
		mode = 0o644
	}
	_ = os.Chmod(tmpName, mode)
	if err := os.Rename(tmpName, d.path); err != nil {
		_ = os.Remove(tmpName)
		d.saveErr = err
		return err
	}

	if info, serr := os.Stat(d.path); serr == nil {
		d.diskModTime = info.ModTime()
		d.diskSize = info.Size()
	}
	d.fileExists = true
	d.diskHash = sha256.Sum256(raw)
	d.savedVersion = d.buf.Version()
	d.externalConflict = false
	d.saveErr = nil
	d.savedAt = time.Now()
	d.lastDiskCheck = d.savedAt
	return nil
}

// reloadFromDisk replaces the buffer with the latest file contents on disk,
// clearing dirty and conflict flags while recording a snapshot for undo.
func (d *codeDoc) reloadFromDisk() error {
	if d == nil {
		return errors.New("code: nil document")
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	info, err := os.Stat(d.path)
	if err != nil {
		return err
	}
	if info.Size() > codeMaxDirectFileBytes {
		return fmt.Errorf("code: file too large (%d bytes)", info.Size())
	}
	raw, err := os.ReadFile(d.path)
	if err != nil {
		return err
	}
	d.hist.push(d.buf.Snapshot(), d.lastSel, time.Now(), false)
	d.applyLoadedBytes(raw, info)
	d.lastSnap = d.buf.Snapshot()
	d.lastVersion = d.buf.Version()
	d.lastDiskCheck = time.Now()
	return nil
}

// keepMine acknowledges an external disk change while preserving the user's
// unsaved in-memory buffer so the conflict banner dismisses cleanly.
func (d *codeDoc) keepMine() {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if info, err := os.Stat(d.path); err == nil {
		d.diskModTime = info.ModTime()
		d.diskSize = info.Size()
		if raw, rerr := os.ReadFile(d.path); rerr == nil {
			d.diskHash = sha256.Sum256(raw)
		}
	}
	d.externalConflict = false
	d.lastDiskCheck = time.Now()
}

// checkExternalChange inspects disk metadata (throttled unless force is true).
// When the file changed on disk:
//   - clean buffer -> silently reloads in place and returns reloaded=true.
//   - dirty buffer -> flags externalConflict and returns conflict=true.
func (d *codeDoc) checkExternalChange(force bool) (reloaded, conflict bool) {
	if d == nil || d.path == "" {
		return false, false
	}
	now := time.Now()
	if !force && now.Sub(d.lastDiskCheck) < codeExternalPollPeriod {
		return false, false
	}
	d.lastDiskCheck = now

	info, err := os.Stat(d.path)
	if err != nil {
		return false, false
	}
	if d.fileExists && info.ModTime().Equal(d.diskModTime) && info.Size() == d.diskSize {
		return false, false
	}
	if info.Size() > codeMaxDirectFileBytes {
		return false, false
	}
	raw, err := os.ReadFile(d.path)
	if err != nil {
		return false, false
	}
	sum := sha256.Sum256(raw)
	if d.fileExists && sum == d.diskHash {
		d.diskModTime = info.ModTime()
		d.diskSize = info.Size()
		return false, false
	}
	if !d.dirty() {
		d.applyLoadedBytes(raw, info)
		d.lastSnap = d.buf.Snapshot()
		d.lastVersion = d.buf.Version()
		return true, false
	}
	d.externalConflict = true
	return false, true
}

// detectCodeIndent inspects up to the first 200 lines to match the file's
// existing tab vs space indentation style.
func detectCodeIndent(text, language string) (useTabs bool, tabSize int) {
	defTabs, defSize := defaultIndentForLanguage(language)
	tabLines, space2, space4 := 0, 0, 0
	lines := 0
	for line := range strings.SplitSeq(text, "\n") {
		if lines >= 200 {
			break
		}
		lines++
		if len(line) == 0 {
			continue
		}
		if line[0] == '\t' {
			tabLines++
			continue
		}
		if line[0] == ' ' {
			n := 0
			for n < len(line) && line[n] == ' ' {
				n++
			}
			if n < len(line) {
				switch {
				case n == 2:
					space2++
				case n%4 == 0:
					space4++
				case n%2 == 0:
					space2++
				}
			}
		}
	}
	if tabLines > 0 && tabLines >= space2+space4 {
		return true, defSize
	}
	if space2+space4 > 0 {
		if space2 > space4 {
			return false, 2
		}
		return false, 4
	}
	return defTabs, defSize
}

func defaultIndentForLanguage(language string) (useTabs bool, tabSize int) {
	switch strings.ToLower(language) {
	case "go", "make":
		return true, 4
	case "js", "jsx", "ts", "tsx", "json", "yaml", "html", "css", "scss", "vue", "svelte", "ruby", "elixir", "lua", "nix":
		return false, 2
	default:
		return false, 4
	}
}
