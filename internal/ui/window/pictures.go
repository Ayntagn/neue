package window

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/caelyreth/incipit/internal/app/storage"
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/ui/page"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Pages show the notebook's pictures, read from its Media folder by hash;
// a picture given to a page is kept there off the UI thread, then placed
// on the page that took it by one PlaceFigures intent.

// errNoNotebook reports pictures given to pages the notebook does not
// keep, as when it could not open and pages live in memory alone.
var errNoNotebook = errors.New("pictures need the notebook, which could not open")

// pictures is the notebook's pictures as pages draw them, shared by every
// page so a picture shown twice is decoded once.
func (a *AppState) pictures() *page.Pictures {
	if a.shownPictures == nil {
		a.shownPictures = &page.Pictures{Read: a.readPicture, Wake: a.wakeNonBlocking}
	}
	return a.shownPictures
}

// diskPictures returns the note-relative picture cache for a disk-backed sheet,
// resolving image references relative to the note's directory or vault root
// rather than querying SQLite notebook media (P2-6).
func (a *AppState) diskPictures(session *sheetSession) *page.Pictures {
	if session == nil {
		return a.pictures()
	}
	if session.pictures == nil {
		session.pictures = &page.Pictures{
			Read: func(ref string) ([]byte, error) {
				return a.readDiskPicture(session, ref)
			},
			Wake: a.wakeNonBlocking,
		}
	}
	return session.pictures
}

func (a *AppState) resolveDiskPicturePath(session *sheetSession, ref string) (string, bool) {
	if session == nil || session.diskPath == "" {
		return "", false
	}
	return a.resolveDiskPicturePathForNote(session.diskPath, ref)
}

func (a *AppState) resolveDiskPicturePathForNote(notePath, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" || notePath == "" {
		return "", false
	}
	low := strings.ToLower(ref)
	if strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "data:") {
		return "", false
	}
	if unesc, err := url.PathUnescape(ref); err == nil && unesc != "" {
		ref = unesc
	}
	slashRef := filepath.ToSlash(ref)
	relOS := filepath.FromSlash(strings.TrimPrefix(slashRef, "./"))
	noteDir := filepath.Dir(notePath)

	var candidates []string
	if filepath.IsAbs(relOS) {
		candidates = append(candidates, filepath.Clean(relOS))
	} else {
		candidates = append(candidates, filepath.Join(noteDir, relOS))
		if a.vault != nil {
			if v, ok := a.vault.mgr.VaultForPath(notePath); ok {
				candidates = append(candidates, filepath.Join(v.Root, relOS))
			}
		}
		base := filepath.Base(relOS)
		if base != "" && base != "." && base != string(filepath.Separator) {
			candidates = append(candidates, filepath.Join(noteDir, "assets", base))
			if a.vault != nil {
				if v, ok := a.vault.mgr.VaultForPath(notePath); ok {
					candidates = append(candidates, filepath.Join(v.Root, "assets", base))
				}
			}
		}
	}
	for _, cand := range candidates {
		info, err := os.Stat(cand)
		if err == nil && !info.IsDir() {
			return cand, true
		}
	}
	return "", false
}

func (a *AppState) readDiskPicture(session *sheetSession, ref string) ([]byte, error) {
	if p, ok := a.resolveDiskPicturePath(session, ref); ok {
		return os.ReadFile(p)
	}
	if a.notebook != nil {
		return a.readPicture(ref)
	}
	return nil, os.ErrNotExist
}

// keepDiskPictures writes pasted or inserted images for a disk-backed Markdown
// note into <noteDir>/assets/<slug>.<ext> and returns portable relative paths
// ("assets/<slug>.<ext>") instead of bare SQLite hashes (P2-6).
func (a *AppState) keepDiskPictures(session *sheetSession, pictures []page.Incoming, then func([]profile.Picture)) {
	if session == nil || session.diskPath == "" {
		a.keep(pictures, then)
		return
	}
	notePath := session.diskPath
	go func() {
		kept := make([]profile.Picture, len(pictures))
		var failed error
		for i, in := range pictures {
			pic, err := saveDiskAttachment(notePath, in)
			if err != nil {
				failed = err
				continue
			}
			kept[i] = pic
		}
		a.onUI(func() {
			then(kept)
			if failed != nil {
				a.fail(locales.CouldntAddPicture(), failed)
			}
		})
	}()
}

const (
	maxDiskMediaBytes  = 64 << 20
	maxDiskMediaPixels = 64 << 20
)

func saveDiskAttachment(notePath string, in page.Incoming) (profile.Picture, error) {
	data := in.Data
	if data == nil {
		read, err := os.ReadFile(in.Path)
		if err != nil {
			return profile.Picture{}, err
		}
		data = read
	}
	if len(data) > maxDiskMediaBytes {
		return profile.Picture{}, storage.ErrMediaSize
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return profile.Picture{}, fmt.Errorf("%w: %v", storage.ErrMediaFormat, err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return profile.Picture{}, storage.ErrMediaFormat
	}
	if cfg.Width*cfg.Height > maxDiskMediaPixels {
		return profile.Picture{}, storage.ErrMediaSize
	}
	kind, ok := storage.MediaDecoderFormat(format)
	if !ok {
		return profile.Picture{}, storage.ErrMediaFormat
	}
	ext := kind.StoredExtension
	if ext == "" {
		ext = "png"
	}
	sum := sha256.Sum256(data)
	slug := slugifyAttachmentName(in.Name)
	if slug == "" {
		slug = "image-" + hex.EncodeToString(sum[:4])
	}

	assetsDir := filepath.Join(filepath.Dir(notePath), "assets")
	if err := os.MkdirAll(assetsDir, 0o755); err != nil {
		return profile.Picture{}, err
	}
	fileName := slug + "." + ext
	dst := filepath.Join(assetsDir, fileName)
	for n := 2; ; n++ {
		existing, rerr := os.ReadFile(dst)
		if errors.Is(rerr, os.ErrNotExist) {
			break
		}
		if rerr == nil && sha256.Sum256(existing) == sum {
			// Identical bytes already saved under this name: reuse cleanly.
			return profile.Picture{
				Media:  "assets/" + fileName,
				Width:  cfg.Width,
				Height: cfg.Height,
			}, nil
		}
		fileName = fmt.Sprintf("%s-%d.%s", slug, n, ext)
		dst = filepath.Join(assetsDir, fileName)
	}
	if err := writeFileAtomic(dst, data, 0o644); err != nil {
		return profile.Picture{}, err
	}
	return profile.Picture{
		Media:  "assets/" + fileName,
		Width:  cfg.Width,
		Height: cfg.Height,
	}, nil
}

func slugifyAttachmentName(name string) string {
	base := strings.TrimSuffix(filepath.Base(strings.TrimSpace(name)), filepath.Ext(name))
	if base == "" || base == "." {
		return ""
	}
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(base) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			lastDash = false
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case !lastDash && b.Len() > 0:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// thumbnailSide is the most pixels across a card's picture is decoded
// at: its largest square, at twice the default size, on a Retina screen.
const thumbnailSide = 192

// thumbnail is a sheet's first picture as its card shows it, decoded
// small apart from the pages' pictures, so a field of cards never holds
// its photos whole.
func (a *AppState) thumbnail(media string, now time.Time) (*ui.Bitmap, bool) {
	if a.cardPictures == nil {
		a.cardPictures = &page.Pictures{Read: a.readPicture, MaxSide: thumbnailSide, Wake: a.wake}
	}
	bitmap, state := a.cardPictures.Picture(media, now)
	return bitmap, state != page.PictureMissing
}

// readPicture reads a picture's bytes from the notebook by its hash.
func (a *AppState) readPicture(hash string) ([]byte, error) {
	if a.notebook == nil {
		return nil, errNoNotebook
	}
	store := a.notebook.store
	m, ok := store.Media(hash)
	if !ok {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(store.MediaFile(m))
}

// keep keeps pictures in the notebook off the UI thread, then gives them
// kept to then on it, in order, one that could not be without media and
// said so.
func (a *AppState) keep(pictures []page.Incoming, then func([]profile.Picture)) {
	if a.notebook == nil {
		a.fail(locales.CouldntAddPicture(), errNoNotebook)
		then(make([]profile.Picture, len(pictures)))
		return
	}
	store := a.notebook.store
	go func() {
		kept := make([]profile.Picture, len(pictures))
		var failed error
		for i, in := range pictures {
			data := in.Data
			if data == nil {
				read, err := os.ReadFile(in.Path)
				if err != nil {
					failed = err
					continue
				}
				data = read
			}
			m, err := store.AddMedia(data, in.Name)
			if err != nil {
				failed = err
				continue
			}
			kept[i] = profile.Picture{Media: m.Hash, Width: m.Width, Height: m.Height}
		}
		a.onUI(func() {
			then(kept)
			if failed != nil {
				a.fail(locales.CouldntAddPicture(), failed)
			}
		})
	}()
}

// pictureAsked answers a page asking for pictures, or to use one of its
// figures' pictures.
func (a *AppState) pictureAsked(ed *page.Editor, ask profile.PictureAsk) {
	a.pictureAskedFor(nil, ed, ask)
}

func (a *AppState) pictureAskedFor(session *sheetSession, ed *page.Editor, ask profile.PictureAsk) {
	win := a.editorWindow(session, ed)
	switch ask.Use {
	case profile.PictureInsert:
		a.pickPictures(win, locales.InsertPicture(), true, func(pictures []page.Incoming) { ed.PlacePictures(pictures, nil) })
	case profile.PictureReplace:
		a.pickPictures(win, locales.ReplacePicture(), false, func(pictures []page.Incoming) {
			keepFn := a.keep
			if a.isDiskSession(session) {
				keepFn = func(in []page.Incoming, then func([]profile.Picture)) {
					a.keepDiskPictures(session, in, then)
				}
			}
			keepFn(pictures, func(kept []profile.Picture) {
				if kept[0].Media != "" {
					ed.Do(profile.ReplacePicture{ID: ask.Figure, Picture: kept[0]}, time.Now())
				}
			})
		})
	case profile.PictureEdit:
		a.openImageInspector(session, ed, ask.Figure)
	default:
		a.usePictureFor(win, session, ask)
	}
}

// pickPictures asks for picture files, Multiple or one, and gives those
// picked to then on the UI thread.
func (a *AppState) pickPictures(window *mygo.Window, title string, multiple bool, then func([]page.Incoming)) {
	exts := storage.MediaExtensions()
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: window, Title: title, Multiple: multiple,
			Filters: []mygo.FileFilter{{Name: locales.Pictures(), Extensions: exts}},
		})
		if err != nil {
			a.fail(locales.CouldntOpenDialog(), err)
			return
		}
		if len(paths) == 0 {
			return
		}
		pictures := make([]page.Incoming, len(paths))
		for i, p := range paths {
			pictures[i] = page.Incoming{Path: p, Name: filepath.Base(p)}
		}
		a.onUI(func() { then(pictures) })
	}()
}

// usePicture copies, saves or shows a figure's picture, off the UI thread.
func (a *AppState) usePicture(ask profile.PictureAsk) {
	a.usePictureFor(a.mainWindow, nil, ask)
}

func (a *AppState) usePictureFor(window *mygo.Window, session *sheetSession, ask profile.PictureAsk) {
	if a.isDiskSession(session) {
		if localPath, ok := a.resolveDiskPicturePath(session, ask.Media); ok {
			a.useDiskPicture(window, localPath, ask.Use)
			return
		}
	}
	if a.notebook == nil {
		a.fail(locales.CouldntUsePicture(), errNoNotebook)
		return
	}
	store := a.notebook.store
	m, ok := store.Media(ask.Media)
	if !ok {
		a.fail(locales.CouldntUsePicture(), os.ErrNotExist)
		return
	}
	var title string
	var do func() error
	switch ask.Use {
	case profile.PictureCopy:
		title = locales.CouldntCopyPicture()
		do = func() error {
			data, err := store.MediaPNG(m)
			if err != nil {
				return err
			}
			return mygo.Clipboard.WriteImage(data)
		}
	case profile.PictureSave:
		title = locales.CouldntSavePicture()
		do = func() error {
			path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent: window, Title: locales.SavePicture(), DefaultPath: m.FileName(),
				Filters: []mygo.FileFilter{{Name: locales.Picture(), Extensions: []string{storage.StoredMediaExtension(m.Type)}}},
			})
			if err != nil || path == "" {
				return err
			}
			data, err := os.ReadFile(store.MediaFile(m))
			if err != nil {
				return err
			}
			return os.WriteFile(path, data, 0o644)
		}
	case profile.PicturePreview:
		title = locales.CouldntShowPicture()
		do = func() error { return mygo.Shell.PreviewItem(store.MediaFile(m)) }
	default:
		return
	}
	go func() {
		if err := do(); err != nil {
			a.onUI(func() { a.fail(title, err) })
		}
	}()
}

func (a *AppState) useDiskPicture(win *mygo.Window, localPath string, use profile.PictureUse) {
	var title string
	var do func() error
	switch use {
	case profile.PictureCopy:
		title = locales.CouldntCopyPicture()
		do = func() error {
			raw, err := os.ReadFile(localPath)
			if err != nil {
				return err
			}
			img, format, err := image.Decode(bytes.NewReader(raw))
			if err != nil {
				return err
			}
			if format != "png" {
				var buf bytes.Buffer
				if err := png.Encode(&buf, img); err != nil {
					return err
				}
				raw = buf.Bytes()
			}
			return mygo.Clipboard.WriteImage(raw)
		}
	case profile.PictureSave:
		title = locales.CouldntSavePicture()
		do = func() error {
			ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(localPath)), ".")
			if ext == "" {
				ext = "png"
			}
			path, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      win,
				Title:       locales.SavePicture(),
				DefaultPath: filepath.Base(localPath),
				Filters:     []mygo.FileFilter{{Name: locales.Picture(), Extensions: []string{ext}}},
			})
			if err != nil || path == "" {
				return err
			}
			data, err := os.ReadFile(localPath)
			if err != nil {
				return err
			}
			return os.WriteFile(path, data, 0o644)
		}
	case profile.PicturePreview:
		title = locales.CouldntShowPicture()
		do = func() error { return mygo.Shell.PreviewItem(localPath) }
	default:
		return
	}
	go func() {
		if err := do(); err != nil {
			a.onUI(func() { a.fail(title, err) })
		}
	}()
}
