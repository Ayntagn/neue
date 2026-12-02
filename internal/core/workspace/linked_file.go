package workspace

import (
	"fmt"
	"io/fs"
	"net/url"
	"path"
	"path/filepath"
	"strings"
)

// ResolveLinkedFile resolves a relative Markdown URL to an existing regular
// file in the note's Vault. URL parsing decodes filename escapes once.
func (v *Vault) ResolveLinkedFile(note, destination string) (relative, fragment string, ok bool) {
	if v == nil {
		return "", "", false
	}
	if _, err := lifecyclePath(note); err != nil {
		return "", "", false
	}
	link, err := url.Parse(strings.TrimSpace(destination))
	if err != nil || link.IsAbs() || link.Host != "" || link.User != nil || link.Path == "" ||
		path.IsAbs(link.Path) || strings.HasSuffix(link.Path, "/") || strings.ContainsAny(link.Path, "\\\x00\r\n") {
		return "", "", false
	}
	relative = path.Join(path.Dir(note), link.Path)
	if _, err := v.StatLinkedFile(relative); err != nil {
		return "", "", false
	}
	return relative, link.Fragment, true
}

// StatLinkedFile checks the linked name relative to its pinned parent,
// excluding directory links and symbolic links.
func (v *Vault) StatLinkedFile(relative string) (fs.FileInfo, error) {
	native, err := lifecyclePath(relative)
	if err != nil {
		return nil, err
	}
	dir, err := openVaultDirectory(v.root, filepath.Dir(native))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	info, err := dir.Lstat(filepath.Base(native))
	if err == nil && !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular Vault file", relative)
	}
	return info, err
}
