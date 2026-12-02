package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

type ChartDataFile struct {
	Path     string
	size     int64
	modified time.Time
}

// FindChartData accepts Vault paths and bare filenames, like a Wikilink.
func (v *Vault) FindChartData(note, reference string) ChartDataFile {
	if reference == "" || path.IsAbs(reference) {
		return ChartDataFile{}
	}
	first, second, bare := chartDataCandidates(note, reference)
	if file := v.firstChartData(first, second); file.Path != "" {
		return file
	}
	if !bare {
		return ChartDataFile{}
	}
	var match string
	err := fs.WalkDir(v.root.FS(), ".", func(relative string, entry fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if entry.IsDir() && strings.EqualFold(relative, TrashDirectory) {
			return fs.SkipDir
		}
		if entry.Type().IsRegular() && entry.Name() == reference {
			if match != "" {
				return fmt.Errorf("ambiguous chart data filename %q", reference)
			}
			match = relative
		}
		return nil
	})
	if err != nil || match == "" {
		return ChartDataFile{}
	}
	return v.statChartData(match)
}

func chartDataPath(relative string) (string, error) {
	native, err := filepath.Localize(relative)
	if err != nil || strings.EqualFold(strings.SplitN(relative, "/", 2)[0], TrashDirectory) {
		return "", fmt.Errorf("invalid chart data path %q", relative)
	}
	return native, nil
}

func (v *Vault) statChartData(relative string) ChartDataFile {
	native, err := chartDataPath(relative)
	if err != nil {
		return ChartDataFile{}
	}
	info, err := v.root.Lstat(native)
	if err != nil || !info.Mode().IsRegular() {
		return ChartDataFile{}
	}
	return ChartDataFile{Path: relative, size: info.Size(), modified: info.ModTime()}
}

func (v *Vault) ChartDataChanged(file ChartDataFile, note, reference string) bool {
	return v.FindChartData(note, reference) != file
}

// ChartDataVersionChanged checks direct candidates and a known binding.
// Only explicit watcher events need to redo a Vault-wide filename lookup.
func (v *Vault) ChartDataVersionChanged(file ChartDataFile, note, reference string) bool {
	first, second, _ := chartDataCandidates(note, reference)
	if candidate := v.firstChartData(first, second); candidate.Path != "" {
		return candidate != file
	}
	return file.Path != "" && v.statChartData(file.Path) != file
}

func (v *Vault) firstChartData(first, second string) ChartDataFile {
	for _, candidate := range [...]string{first, second} {
		if candidate != "" {
			if file := v.statChartData(candidate); file.Path != "" {
				return file
			}
		}
	}
	return ChartDataFile{}
}

func chartDataCandidates(note, reference string) (first, second string, bare bool) {
	local := path.Join(path.Dir(note), reference)
	switch {
	case strings.HasPrefix(reference, "./"), strings.HasPrefix(reference, "../"):
		return local, "", false
	case strings.Contains(reference, "/"):
		absolute := path.Clean(reference)
		if absolute == local {
			return absolute, "", false
		}
		return absolute, local, false
	default:
		return local, "", true
	}
}

// ChartDataWatchAliases projects direct candidates through any directory
// symlinks so events at the physical paths also reach the chart.
func (v *Vault) ChartDataWatchAliases(note, reference string) []string {
	first, second, _ := chartDataCandidates(note, reference)
	var aliases []string
	for _, candidate := range [...]string{first, second} {
		tail := path.Base(candidate)
		for parent := path.Dir(candidate); parent != "."; parent = path.Dir(parent) {
			native, err := chartDataPath(parent)
			if err != nil {
				break
			}
			info, err := v.root.Stat(native)
			if errors.Is(err, fs.ErrNotExist) {
				tail = path.Join(path.Base(parent), tail)
				continue
			}
			if err != nil || !info.IsDir() {
				break
			}
			absolute := filepath.Join(v.RootPath(), native)
			resolved, err := filepath.EvalSymlinks(absolute)
			if err != nil || resolved == absolute {
				break
			}
			root, err := filepath.EvalSymlinks(v.RootPath())
			if err != nil {
				break
			}
			relative, err := filepath.Rel(root, resolved)
			if err == nil && filepath.IsLocal(relative) {
				if alias := path.Join(filepath.ToSlash(relative), tail); alias != candidate {
					aliases = append(aliases, alias)
				}
			}
			break
		}
	}
	return aliases
}

// ChartDataAffected reports whether a change can affect a local reference.
// Directory changes can add or remove a candidate for a bare filename.
func ChartDataAffected(note, reference, resolved, changed string, directory bool, aliases ...string) bool {
	first, second, bare := chartDataCandidates(note, reference)
	if changed == "." || directory && bare {
		return true
	}
	matches := func(candidate string) bool {
		// An ancestor may be reported as a file when it is a symlink.
		return candidate != "" && (strings.EqualFold(candidate, changed) ||
			len(candidate) > len(changed) && candidate[len(changed)] == '/' &&
				strings.EqualFold(candidate[:len(changed)], changed))
	}
	for _, candidate := range [...]string{first, second, resolved} {
		if matches(candidate) {
			return true
		}
	}
	for _, alias := range aliases {
		if matches(alias) {
			return true
		}
	}
	return bare && strings.EqualFold(path.Base(changed), reference)
}

func (v *Vault) ReadChartData(file ChartDataFile, limit int64) (string, error) {
	native, err := chartDataPath(file.Path)
	if err != nil || limit <= 0 {
		return "", fmt.Errorf("unavailable chart data %q", file.Path)
	}
	data, _, err := readRegularFileLimit(v.root, native, limit)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", fmt.Errorf("chart data %q is not UTF-8", file.Path)
	}
	return strings.TrimPrefix(string(data), "\ufeff"), nil
}
