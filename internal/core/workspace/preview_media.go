package workspace

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// IsPreviewMediaPath reports whether the preview can check this file's
// audio or video container signature before offering it to the WebView.
func IsPreviewMediaPath(relative string) bool {
	declared, _ := previewMediaTypes(relative)
	return declared != ""
}

func previewMediaTypes(relative string) (contentType, signature string) {
	switch strings.ToLower(path.Ext(relative)) {
	case ".wav":
		return "audio/wav", "audio/wave"
	case ".mp3":
		return "audio/mpeg", "audio/mpeg"
	case ".m4a":
		return "audio/mp4", "video/mp4"
	case ".ogg":
		return "audio/ogg", "application/ogg"
	case ".mp4", ".m4v":
		return "video/mp4", "video/mp4"
	case ".webm":
		return "video/webm", "video/webm"
	default:
		return "", ""
	}
}

// PreviewMediaInfo is the identity and observed version of a local asset.
type PreviewMediaInfo struct {
	File        os.FileInfo
	ContentType string
	stamp       IndexedNoteStamp
}

func (info PreviewMediaInfo) Same(other PreviewMediaInfo) bool {
	return info.File != nil && other.File != nil && info.ContentType == other.ContentType &&
		info.stamp == other.stamp && os.SameFile(info.File, other.File) &&
		info.File.Size() == other.File.Size() && info.File.ModTime().Equal(other.File.ModTime())
}

// OpenPreviewMedia opens a regular file without following unverified directory
// or file entries. Only the signature prefix is read before serving ranges.
func (v *Vault) OpenPreviewMedia(relative string) (*os.File, PreviewMediaInfo, error) {
	native, err := lifecyclePath(relative)
	contentType, signature := previewMediaTypes(relative)
	if err != nil || contentType == "" {
		return nil, PreviewMediaInfo{}, fmt.Errorf("invalid preview media path %q", relative)
	}
	dir, err := openVaultDirectory(v.root, filepath.Dir(native))
	if err != nil {
		return nil, PreviewMediaInfo{}, err
	}
	defer dir.Close()
	name := filepath.Base(native)
	observed, err := dir.Lstat(name)
	if err != nil {
		return nil, PreviewMediaInfo{}, err
	}
	file, info, err := openObservedRegularFile(dir, name, observed)
	if err != nil {
		return nil, PreviewMediaInfo{}, err
	}
	var prefix [512]byte
	n, err := file.ReadAt(prefix[:], 0)
	if err != nil && err != io.EOF {
		file.Close()
		return nil, PreviewMediaInfo{}, err
	}
	if http.DetectContentType(prefix[:n]) != signature {
		file.Close()
		return nil, PreviewMediaInfo{}, fmt.Errorf("%q does not match its media container", relative)
	}
	return file, PreviewMediaInfo{File: info, ContentType: contentType, stamp: v.indexedNoteStamp(info)}, nil
}
