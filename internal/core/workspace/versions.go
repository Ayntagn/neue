package workspace

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxNoteVersions        = 20
	noteVersionTimestamp   = "20060102T150405.000000000Z"
	noteMilestoneExtension = ".milestone"
	maxMilestoneLabelBytes = 512
)

// VersionHistory stores the previous saved Markdown at an application-owned
// location, keyed by the absolute path of the note.
type VersionHistory struct {
	Directory string
}

type NoteVersion struct {
	RecordedAt time.Time
	Label      string
	name       string
}

func (h VersionHistory) Record(absolutePath, text string) error {
	dir, err := h.openNote(absolutePath, true)
	if err != nil {
		return err
	}
	defer dir.Close()

	if _, err := publishNoteVersion(dir, "", text); err != nil {
		return err
	}
	versions, err := readNoteVersions(dir, false)
	if err != nil {
		return err
	}
	var pruneErr error
	for _, version := range versions[min(len(versions), maxNoteVersions):] {
		if err := dir.Remove(version.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			pruneErr = errors.Join(pruneErr, err)
		}
	}
	return pruneErr
}

// SaveMilestone keeps a named snapshot outside automatic version retention.
func (h VersionHistory) SaveMilestone(absolutePath, label, text string) (NoteVersion, error) {
	label, err := validateMilestoneLabel(label)
	if err != nil {
		return NoteVersion{}, err
	}
	if !utf8.ValidString(text) {
		return NoteVersion{}, errors.New("the version is not UTF-8 text")
	}
	dir, err := h.openNote(absolutePath, true)
	if err != nil {
		return NoteVersion{}, err
	}
	defer dir.Close()
	return publishNoteVersion(dir, label, text)
}

func publishNoteVersion(dir *os.Root, label, text string) (NoteVersion, error) {
	id := rand.Text()
	staged := ".pending-" + id
	file, err := dir.OpenFile(staged, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return NoteVersion{}, err
	}
	defer dir.Remove(staged)
	extension := ".md"
	var writeErr error
	if label != "" {
		extension = noteMilestoneExtension
		_, writeErr = io.WriteString(file, label+"\n")
	}
	if writeErr == nil {
		_, writeErr = io.WriteString(file, text)
	}
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return NoteVersion{}, err
	}
	recordedAt := time.Now().UTC()
	name := recordedAt.Format(noteVersionTimestamp) + "-" + id + extension
	if err := dir.Rename(staged, name); err != nil {
		return NoteVersion{}, err
	}
	return NoteVersion{RecordedAt: recordedAt, Label: label, name: name}, nil
}

// List returns the newest versions first. Text is loaded when a version is read.
func (h VersionHistory) List(absolutePath string) ([]NoteVersion, error) {
	dir, err := h.openNote(absolutePath, false)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return readNoteVersions(dir, true)
}

func (h VersionHistory) Read(absolutePath string, version NoteVersion) (string, error) {
	dir, err := h.openNote(absolutePath, false)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	var data []byte
	if filepath.Ext(version.name) == noteMilestoneExtension {
		_, data, err = readMilestone(dir, version.name, 0)
	} else {
		data, _, err = readRegularFile(dir, version.name)
	}
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New("the version is not UTF-8 Markdown")
	}
	return string(data), nil
}

func validateMilestoneLabel(label string) (string, error) {
	if !utf8.ValidString(label) || strings.ContainsAny(label, "\u2028\u2029") || strings.IndexFunc(label, unicode.IsControl) >= 0 {
		return "", errors.New("enter a single-line milestone name without control characters")
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return "", errors.New("enter a milestone name")
	}
	if len(label) > maxMilestoneLabelBytes {
		return "", errors.New("the milestone name is too long")
	}
	return label, nil
}

func readMilestone(dir *os.Root, name string, maximum int64) (string, []byte, error) {
	data, _, err := readRegularFilePrefix(dir, name, maximum)
	if err != nil {
		return "", nil, err
	}
	header, body, found := bytes.Cut(data, []byte{'\n'})
	if !found {
		return "", nil, fmt.Errorf("milestone %q is missing its name", name)
	}
	label, err := validateMilestoneLabel(string(header))
	if err != nil {
		return "", nil, fmt.Errorf("milestone %q has an invalid name: %w", name, err)
	}
	return label, body, nil
}

// Move transfers history, including histories recorded through old aliases,
// and preserves previous history at a reused destination separately.
func (h VersionHistory) Move(from, to string, aliases ...string) error {
	if filepath.Clean(from) == filepath.Clean(to) {
		return nil
	}
	root, err := os.OpenRoot(h.Directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return moveNoteVersions(root, from, to, aliases...)
}

// MoveEntry transfers version histories for a moved file or folder.
func (h VersionHistory) MoveEntry(move EntryMove) error {
	return h.MoveEntryWithAliases(move, nil)
}

// MoveEntryWithAliases also transfers history recorded under the absolute
// aliases for each original path in the move.
func (h VersionHistory) MoveEntryWithAliases(move EntryMove, aliases map[string][]string) error {
	if move.vault == nil || move.from == move.to {
		return nil
	}
	absolute := func(relative string) string {
		return filepath.Join(move.vault.RootPath(), filepath.FromSlash(relative))
	}
	if !move.folder {
		return h.Move(absolute(move.from), absolute(move.to), aliases[move.from]...)
	}
	root, err := os.OpenRoot(h.Directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return fs.WalkDir(move.vault.root.FS(), move.to, func(relative string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.Type().IsRegular() && CanBrowseVaultVersions(relative) {
			from := move.from + strings.TrimPrefix(relative, move.to)
			return moveNoteVersions(root, absolute(from), absolute(relative), aliases[from]...)
		}
		return nil
	})
}

func moveNoteVersions(root *os.Root, from, to string, aliases ...string) error {
	source, destination := noteVersionKey(from), noteVersionKey(to)
	if err := retireNoteVersions(root, destination); err != nil {
		return err
	}
	if err := root.Rename(source, destination); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var mergeErr error
	for _, alias := range aliases {
		key := noteVersionKey(alias)
		if key != source && key != destination {
			mergeErr = errors.Join(mergeErr, mergeNoteVersions(root, key, destination))
		}
	}
	return mergeErr
}

func mergeNoteVersions(root *os.Root, source, destination string) error {
	if _, err := root.Lstat(destination); errors.Is(err, fs.ErrNotExist) {
		err = root.Rename(source, destination)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	} else if err != nil {
		return err
	}
	dir, err := root.OpenRoot(source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err := errors.Join(err, dir.Close()); err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		extension := filepath.Ext(name)
		if !entry.Type().IsRegular() || extension != ".md" && extension != noteMilestoneExtension {
			continue
		}
		oldPath, newPath := filepath.Join(source, name), filepath.Join(destination, name)
		if err := root.Link(oldPath, newPath); err != nil {
			return err
		}
		if err := root.Remove(oldPath); err != nil {
			return err
		}
	}
	return nil
}

// Retire preserves history off the active path after the note is trashed.
func (h VersionHistory) Retire(absolutePath string) error {
	root, err := os.OpenRoot(h.Directory)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	return retireNoteVersions(root, noteVersionKey(absolutePath))
}

func retireNoteVersions(root *os.Root, name string) error {
	if _, err := root.Lstat(name); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	const retired = "retired"
	if err := root.Mkdir(retired, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return root.Rename(name, filepath.Join(retired, name+"-"+rand.Text()))
}

func noteVersionKey(absolutePath string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(filepath.Clean(absolutePath))))
}

func (h VersionHistory) openNote(absolutePath string, create bool) (*os.Root, error) {
	if create {
		if err := os.MkdirAll(h.Directory, 0o700); err != nil {
			return nil, err
		}
	}
	root, err := os.OpenRoot(h.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := noteVersionKey(absolutePath)
	if create {
		if err := root.Mkdir(name, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, err
		}
	}
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("history folder %q is not a directory", name)
	}
	return root.OpenRoot(name)
}

// Listing all versions reads only each milestone's small name prefix. Pruning
// lists only automatic versions and leaves every milestone file in place.
func readNoteVersions(dir *os.Root, includeMilestones bool) ([]NoteVersion, error) {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, err
	}
	var versions []NoteVersion
	var listErr error
	automaticCount := 0
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		extension := filepath.Ext(entry.Name())
		if !entry.Type().IsRegular() || (extension != ".md" && !(includeMilestones && extension == noteMilestoneExtension)) {
			continue
		}
		stamp, _, _ := strings.Cut(entry.Name(), "-")
		date, err := time.Parse(noteVersionTimestamp, stamp)
		if err != nil {
			continue
		}
		version := NoteVersion{RecordedAt: date, name: entry.Name()}
		if extension == noteMilestoneExtension {
			version.Label, _, err = readMilestone(dir, entry.Name(), maxMilestoneLabelBytes+1)
			if err != nil {
				listErr = errors.Join(listErr, err)
				continue
			}
		} else {
			if includeMilestones && automaticCount == maxNoteVersions {
				continue
			}
			automaticCount++
		}
		versions = append(versions, version)
	}
	return versions, listErr
}
