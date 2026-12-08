package templates

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode/utf8"
)

const untitled = "Untitled Template"

type Entry struct {
	Filename string
	Title    string
}

// Heading follows the template manager's line-based title extraction.
func Heading(markdown string) string {
	for line := range strings.SplitSeq(markdown, "\n") {
		if title, ok := strings.CutPrefix(line, "# "); ok {
			if title = strings.TrimSpace(title); title != "" {
				return title
			}
		}
	}
	return ""
}

// Save copies the current Markdown and returns the name used in the notice.
// It assigns a new filename even when the contents match an earlier template.
func Save(dir, markdown string) (string, error) {
	if strings.TrimSpace(markdown) == "" {
		return "", nil
	}
	name := strings.NewReplacer("/", "-", ":", "-", "\x00", "").Replace(Heading(markdown))
	if name == "" {
		name = untitled
	}
	if runtime.GOOS == "windows" {
		name = windowsFilenameStem(name)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for number := 1; ; number++ {
		filename := name + ".md"
		if number > 1 {
			filename = fmt.Sprintf("%s %d.md", name, number)
		}
		if err := createExclusive(root, filename, markdown); !errors.Is(err, fs.ErrExist) {
			return name, err
		}
	}
}

func createExclusive(root *os.Root, filename, content string) error {
	f, err := root.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, content)
	closeErr := f.Close()
	if writeErr != nil {
		_ = root.Remove(filename)
		return writeErr
	}
	return closeErr
}

func windowsFilenameStem(name string) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>"\|?*`, r) {
			return '-'
		}
		return r
	}, name)
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return untitled
	}
	stem, _, _ := strings.Cut(strings.ToUpper(name), ".")
	stem = strings.TrimRight(stem, " ")
	switch stem {
	case "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9",
		"COM¹", "COM²", "COM³", "LPT¹", "LPT²", "LPT³":
		return "_" + name
	}
	return name
}

func List(dir string) ([]Entry, error) {
	root, err := os.OpenRoot(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	files, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return nil, err
	}
	var entries []Entry
	for _, file := range files {
		if file.IsDir() || !strings.EqualFold(path.Ext(file.Name()), ".md") {
			continue
		}
		text, err := readUTF8File(root, file.Name())
		if err != nil {
			continue
		}
		title := Heading(text)
		if title == "" {
			title = stem(file.Name())
		}
		entries = append(entries, Entry{Filename: file.Name(), Title: title})
	}
	slices.SortFunc(entries, func(a, b Entry) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)), cmp.Compare(stem(a.Filename), stem(b.Filename)))
	})
	return entries, nil
}

// DefaultDir is the standard vault subdirectory discovered for user templates.
const DefaultDir = "_templates"

// Discover lists Markdown templates in the vault's _templates/ directory.
// Missing _templates/ directories return nil, nil.
func Discover(vaultRoot string) ([]Entry, error) {
	return List(filepath.Join(vaultRoot, DefaultDir))
}

func Load(dir, filename string) (string, error) {
	if path.Base(filename) != filename || !strings.EqualFold(path.Ext(filename), ".md") {
		return "", fmt.Errorf("invalid template filename %q", filename)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return readUTF8File(root, filename)
}

func readUTF8File(root *os.Root, filename string) (string, error) {
	info, err := root.Stat(filename)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("template %q is not a regular file", filename)
	}
	raw, err := root.ReadFile(filename)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("template %q is not valid UTF-8", filename)
	}
	return string(raw), nil
}

func stem(filename string) string {
	return strings.TrimSuffix(filename, path.Ext(filename))
}
