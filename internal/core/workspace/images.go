package workspace

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	_ "golang.org/x/image/webp"
)

const maxImagePixels = 1 << 25

// ResolveImagePath resolves a Markdown image destination relative to the note.
// Native image readers support bitmap formats.
func ResolveImagePath(notePath, destination string) (string, bool) {
	return resolveImagePath(notePath, destination, false)
}

// ResolvePreviewImagePath also accepts SVG for the Markdown WebView and its exports.
func ResolvePreviewImagePath(notePath, destination string) (string, bool) {
	return resolveImagePath(notePath, destination, true)
}

func resolveImagePath(notePath, destination string, allowSVG bool) (string, bool) {
	if _, err := lifecyclePath(notePath); err != nil {
		return "", false
	}
	// URL parsing decodes percent-encoded path components once.
	link, err := url.Parse(destination)
	if err != nil || link.Scheme != "" || link.Host != "" || link.User != nil ||
		link.Path == "" || strings.HasPrefix(link.Path, "/") || strings.ContainsAny(link.Path, "\\\x00") {
		return "", false
	}
	relative := path.Join(path.Dir(notePath), link.Path)
	if _, err := lifecyclePath(relative); err != nil || !IsRasterImagePath(relative) && !(allowSVG && isSVGImagePath(relative)) {
		return "", false
	}
	return relative, true
}

// ReadPreviewImage reads a passive raster image from the Vault. A limit of
// zero reads the entire local file.
func (v *Vault) ReadPreviewImage(relative string, limit int64) ([]byte, string, error) {
	return v.readPreviewImage(relative, limit, false)
}

// ReadWebPreviewImage also accepts SVG for use in an img element. A limit of
// zero reads the entire local file.
func (v *Vault) ReadWebPreviewImage(relative string, limit int64) ([]byte, string, error) {
	return v.readPreviewImage(relative, limit, true)
}

// PreviewImageMatches checks the bytes of a previously authorized preview
// image without decoding it or keeping its contents in memory.
func (v *Vault) PreviewImageMatches(relative string, size int64, digest [sha256.Size]byte) bool {
	if size <= 0 || !IsPreviewImagePath(relative) {
		return false
	}
	native, err := lifecyclePath(relative)
	if err != nil {
		return false
	}
	dir, err := openVaultDirectory(v.root, filepath.Dir(native))
	if err != nil {
		return false
	}
	defer dir.Close()

	name := filepath.Base(native)
	observed, err := dir.Lstat(name)
	if err != nil || observed.Size() != size {
		return false
	}
	file, opened, err := openObservedRegularFile(dir, name, observed)
	if err != nil {
		return false
	}
	defer file.Close()
	stamp := v.indexedNoteStamp(opened)
	if opened.Size() != size || !opened.ModTime().Equal(observed.ModTime()) || stamp != v.indexedNoteStamp(observed) {
		return false
	}

	hash := sha256.New()
	if _, err := io.CopyN(hash, file, size); err != nil || !bytes.Equal(hash.Sum(nil), digest[:]) {
		return false
	}
	var extra [1]byte
	if n, err := file.Read(extra[:]); n != 0 || err != io.EOF {
		return false
	}

	// Recheck the path from the Vault root to catch replacements of the
	// opened file or any of its parent directories during the read.
	current, err := v.statEntry(native)
	return err == nil && os.SameFile(opened, current) && current.Size() == size &&
		current.ModTime().Equal(opened.ModTime()) && v.indexedNoteStamp(current) == stamp
}

func (v *Vault) readPreviewImage(relative string, limit int64, allowSVG bool) ([]byte, string, error) {
	native, err := lifecyclePath(relative)
	if err != nil || limit < 0 {
		return nil, "", fmt.Errorf("invalid preview image path %q", relative)
	}
	dir, err := openVaultDirectory(v.root, filepath.Dir(native))
	if err != nil {
		return nil, "", err
	}
	defer dir.Close()
	data, _, err := readRegularFileLimit(dir, filepath.Base(native), limit)
	if err != nil {
		return nil, "", err
	}
	if allowSVG && isSVGImagePath(relative) {
		var root struct {
			XMLName xml.Name `xml:"http://www.w3.org/2000/svg svg"`
		}
		if err := xml.Unmarshal(data, &root); err != nil {
			return nil, "", fmt.Errorf("invalid SVG %q: %w", relative, err)
		}
		return data, "image/svg+xml", nil
	}
	mime, err := checkImageData(relative, data)
	if err != nil {
		return nil, "", err
	}
	return data, mime, nil
}

// PreviewImageStamp identifies a reusable image read on volumes with a precise
// file change time. A zero stamp means callers must read the image again.
func (v *Vault) PreviewImageStamp(relative string) IndexedNoteStamp {
	info, err := v.StatEntry(relative)
	if err != nil {
		return IndexedNoteStamp{}
	}
	return v.indexedNoteStamp(info)
}

// ImportImage returns a portable Markdown destination for a selected image.
// It copies an external image beside a saved note and leaves both inputs intact.
func (v *Vault) ImportImage(notePath, pickedAbsolute string) (string, error) {
	note, err := lifecycleNotePath(notePath)
	if err != nil {
		return "", err
	}
	picked := filepath.Clean(pickedAbsolute)
	if !filepath.IsAbs(pickedAbsolute) || strings.ContainsRune(pickedAbsolute, 0) ||
		filepath.ToSlash(picked) != filepath.ToSlash(pickedAbsolute) || strings.ContainsRune(filepath.ToSlash(picked), '\\') {
		return "", fmt.Errorf("invalid picked image path %q", pickedAbsolute)
	}
	root := systemPickedPath(v.root.Name())
	picked = systemPickedPath(picked)
	name := filepath.Base(picked)
	if imageMIME(name) == "" {
		return "", fmt.Errorf("%q is not a supported raster image", name)
	}

	v.writes.Lock()
	defer v.writes.Unlock()
	noteDir, err := openVaultDirectory(v.root, filepath.Dir(note))
	if err != nil {
		return "", err
	}
	defer noteDir.Close()
	relative, err := filepath.Rel(root, picked)
	if err == nil && filepath.IsLocal(relative) {
		native, err := lifecyclePath(filepath.ToSlash(relative))
		if err != nil {
			return "", err
		}
		dir, err := openVaultDirectory(v.root, filepath.Dir(native))
		if err != nil {
			return "", err
		}
		defer dir.Close()
		if err := validateStoredImage(dir, filepath.Base(native), name); err != nil {
			return "", err
		}
		return noteFileDestination(note, relative)
	}

	file, _, err := openPickedFile(picked)
	if err != nil {
		return "", err
	}
	defer file.Close()
	return importNoteImage(noteDir, note, name, file)
}

// ImportPNG stores an image transferred without a local file beside a saved note.
func (v *Vault) ImportPNG(notePath string, data []byte) (string, error) {
	return v.importImageBytes(notePath, "image.png", data)
}

// ImportPastedPNG stores clipboard bytes using a local timestamp as the name.
func (v *Vault) ImportPastedPNG(notePath string, data []byte, at time.Time) (string, error) {
	return v.importImageBytes(notePath, "Pasted image "+at.Format("20060102150405")+".png", data)
}

// ImportPastedPNGNearestPicture mirrors Obsidian's nearest-picture plugin:
// it walks up from the note's folder to the vault root looking for an existing
// `picture` directory, falling back to `<noteDir>/picture`.
func (v *Vault) ImportPastedPNGNearestPicture(notePath string, data []byte, at time.Time) (string, error) {
	note, err := lifecycleNotePath(notePath)
	if err != nil {
		return "", err
	}
	name := "Pasted image " + at.Format("20060102150405") + ".png"
	v.writes.Lock()
	defer v.writes.Unlock()

	noteDir, err := openVaultDirectory(v.root, filepath.Dir(note))
	if err != nil {
		return "", err
	}
	defer noteDir.Close()
	info, err := noteDir.Lstat(filepath.Base(note))
	if err != nil {
		return "", fmt.Errorf("save the note before importing an image: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular note", note)
	}

	targetDir := v.nearestPictureDir(filepath.Dir(note))
	var picRoot *os.Root
	if targetDir == "picture" {
		if err := v.root.Mkdir("picture", 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
			return "", err
		}
		picRoot, err = openVaultDirectory(v.root, "picture")
	} else {
		parentDir := filepath.Dir(targetDir)
		parent, perr := openVaultDirectory(v.root, parentDir)
		if perr != nil {
			return "", perr
		}
		if mkerr := parent.Mkdir("picture", 0o755); mkerr != nil && !errors.Is(mkerr, fs.ErrExist) {
			parent.Close()
			return "", mkerr
		}
		picRoot, err = openVaultDirectory(parent, "picture")
		parent.Close()
	}
	if err != nil {
		return "", err
	}
	defer picRoot.Close()

	staged, err := stageLifecycleFile(picRoot, ".", bytes.NewReader(data), 0o600, time.Time{})
	if err != nil {
		return "", err
	}
	defer picRoot.Remove(staged)
	if err := validateStoredImage(picRoot, staged, name); err != nil {
		return "", err
	}
	published, err := publishNoteImport(picRoot, staged, name)
	if err != nil {
		return "", fmt.Errorf("import %q: %w", name, err)
	}
	return noteFileDestination(note, filepath.Join(targetDir, published))
}

func (v *Vault) nearestPictureDir(dir string) string {
	dir = filepath.Clean(dir)
	cur := dir
	for {
		var candidate string
		if cur == "." || cur == "" {
			candidate = "picture"
		} else {
			candidate = filepath.Join(cur, "picture")
		}
		if info, err := v.statEntry(candidate); err == nil && info.IsDir() {
			return candidate
		}
		if cur == "." || cur == "" {
			break
		}
		next := filepath.Dir(cur)
		if next == cur {
			break
		}
		cur = next
	}
	if dir == "." || dir == "" {
		return "picture"
	}
	return filepath.Join(dir, "picture")
}

// ImportDownloadedImage validates and stores downloaded image bytes unchanged
// in the saved note's images directory.
func (v *Vault) ImportDownloadedImage(notePath, address string, data []byte) (string, error) {
	source, err := url.Parse(address)
	if err != nil {
		return "", errInvalidImageURL
	}
	if err := validateImageURL(source); err != nil {
		return "", err
	}
	if len(data) > maxDownloadedImageBytes {
		return "", fmt.Errorf("downloaded image exceeds the %d MiB image limit", maxDownloadedImageBytes>>20)
	}
	var extension string
	switch http.DetectContentType(data) {
	case "image/png":
		extension = ".png"
	case "image/jpeg":
		extension = ".jpg"
	case "image/gif":
		extension = ".gif"
	case "image/webp":
		extension = ".webp"
	default:
		return "", errors.New("downloaded file is not a supported raster image")
	}
	return v.importImageBytes(notePath, downloadedImageName(source.Path, extension), data)
}

func downloadedImageName(urlPath, extension string) string {
	name := path.Base(urlPath)
	stem := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, strings.TrimSuffix(name, path.Ext(name)))
	if len(stem) > 120 {
		stem = strings.ToValidUTF8(stem[:120], "")
	}
	stem = strings.Trim(stem, " .")
	// Keep file names usable when a Vault is opened on Windows.
	portable, _, _ := strings.Cut(strings.ToUpper(stem), ".")
	portable = strings.TrimRight(portable, " ")
	switch portable {
	case "", "CON", "PRN", "AUX", "NUL", "CONIN$", "CONOUT$",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		stem = "image"
	}
	return stem + extension
}

func (v *Vault) importImageBytes(notePath, name string, data []byte) (string, error) {
	note, err := lifecycleNotePath(notePath)
	if err != nil {
		return "", err
	}
	v.writes.Lock()
	defer v.writes.Unlock()
	noteDir, err := openVaultDirectory(v.root, filepath.Dir(note))
	if err != nil {
		return "", err
	}
	defer noteDir.Close()
	return importNoteImage(noteDir, note, name, bytes.NewReader(data))
}

func importNoteImage(noteDir *os.Root, note, name string, source io.Reader) (string, error) {
	info, err := noteDir.Lstat(filepath.Base(note))
	if err != nil {
		return "", fmt.Errorf("save the note before importing an image: %w", err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%q is not a regular note", note)
	}
	// Picked files can change while being copied. Only read the observed
	// length and confirm the copy still represents that version.
	picked, _ := source.(*os.File)
	var observed fs.FileInfo
	if picked != nil {
		observed, err = picked.Stat()
		if err != nil {
			return "", err
		}
		source = io.LimitReader(picked, observed.Size())
	}
	const imageFolder = "images"
	if err := noteDir.Mkdir(imageFolder, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", err
	}
	images, err := openVaultDirectory(noteDir, imageFolder)
	if err != nil {
		return "", err
	}
	defer images.Close()
	staged, err := stageLifecycleFile(images, ".", source, 0o600, time.Time{})
	if err != nil {
		return "", err
	}
	defer images.Remove(staged)
	if picked != nil {
		current, err := picked.Stat()
		if err != nil {
			return "", err
		}
		copied, err := images.Stat(staged)
		if err != nil {
			return "", err
		}
		if current.Size() != observed.Size() || copied.Size() != observed.Size() || !current.ModTime().Equal(observed.ModTime()) {
			return "", errors.New("the picked image changed during import")
		}
	}
	// Verify the bytes to be published. A local file can be streamed into
	// the staging file without keeping its encoded contents in memory.
	if err := validateStoredImage(images, staged, name); err != nil {
		return "", err
	}
	name, err = publishNoteImport(images, staged, name)
	if err != nil {
		return "", fmt.Errorf("import %q: %w", name, err)
	}
	return noteFileDestination(note, filepath.Join(filepath.Dir(note), imageFolder, name))
}

func imageMIME(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return ""
}

// IsRasterImagePath reports whether the bundled raster decoder handles the extension.
func IsRasterImagePath(name string) bool {
	return imageMIME(name) != ""
}

// IsPreviewImagePath reports whether the Web preview can read this image extension.
func IsPreviewImagePath(name string) bool {
	return IsRasterImagePath(name) || isSVGImagePath(name)
}

func isSVGImagePath(name string) bool {
	return strings.EqualFold(path.Ext(name), ".svg")
}

func checkImageData(name string, data []byte) (string, error) {
	return checkImage(name, http.DetectContentType(data), bytes.NewReader(data))
}

func checkImage(name, mime string, reader io.Reader) (string, error) {
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		config, _, err := image.DecodeConfig(reader)
		if err == nil && config.Width > 0 && config.Height > 0 &&
			uint64(config.Width)*uint64(config.Height) <= maxImagePixels {
			return mime, nil
		}
		return "", fmt.Errorf("%q has invalid or oversized image dimensions", name)
	default:
		return "", fmt.Errorf("%q is not a supported raster image", name)
	}
}

func validateStoredImage(dir *os.Root, fileName, name string) error {
	info, err := dir.Lstat(fileName)
	if err != nil {
		return err
	}
	file, _, err := openObservedRegularFile(dir, fileName, info)
	if err != nil {
		return err
	}
	defer file.Close()
	var prefix bytes.Buffer
	reader := bufio.NewReader(io.TeeReader(file, &prefix))
	head, err := reader.Peek(512)
	if err != nil && err != io.EOF {
		return err
	}
	mime, err := checkImage(name, http.DetectContentType(head), reader)
	if err != nil {
		return err
	}
	if mime != imageMIME(name) {
		return fmt.Errorf("%q does not match its image extension", name)
	}
	// Replay the inspected header so a change to the file between the two
	// decode passes cannot replace the dimensions already checked.
	if _, _, err := image.Decode(io.MultiReader(bytes.NewReader(prefix.Bytes()), file)); err != nil {
		return fmt.Errorf("decode %q: %w", name, err)
	}
	return nil
}

// systemPickedPath handles the macOS path spellings used by file dialogs and
// temporary folders. All remaining components are checked without symlinks.
func systemPickedPath(name string) string {
	name = filepath.Clean(name)
	if runtime.GOOS == "darwin" {
		for _, prefix := range []string{"/var", "/tmp"} {
			if name == prefix || strings.HasPrefix(name, prefix+"/") {
				if target, err := os.Readlink(prefix); err == nil && target == "private"+prefix {
					return "/private" + name
				}
			}
		}
	}
	return name
}

// Open each checked directory relative to its pinned parent. Comparing the
// opened directory to its lstat result also detects replacements during open.
func openVaultDirectory(root *os.Root, directory string) (*os.Root, error) {
	if directory == "." {
		return root.OpenRoot(".")
	}
	parent := root
	for _, part := range strings.Split(filepath.ToSlash(directory), "/") {
		next, err := openVaultDirectoryEntry(parent, part)
		if parent != root {
			parent.Close()
		}
		if err != nil {
			return nil, err
		}
		parent = next
	}
	return parent, nil
}

func openVaultDirectoryEntry(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%q is not a regular directory", name)
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := dir.Stat(".")
	if err == nil && os.SameFile(info, opened) {
		return dir, nil
	}
	dir.Close()
	if err != nil {
		return nil, err
	}
	return nil, ErrChangedOnDisk
}
