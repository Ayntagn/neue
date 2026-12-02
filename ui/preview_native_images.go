package ui

import (
	"crypto/sha256"
	"io/fs"
	"strings"
	"sync"

	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/ui/markdown"
)

// A reader shares its completed loads with background scans. Only destinations
// requested by the current layout enter a scan.
type nativePreviewImages struct {
	vault   *workspace.Vault
	options *markdown.Options
	used    map[string]struct{} // UI thread only
	loads   sync.Map            // destination to *nativeImageLoad
}

type nativeImageLoad struct {
	files []nativeImageDependency
}

type nativeImageDependency struct {
	path string
	nativeImageVersion
}

type nativeImageVersion struct {
	previewImageVersion
	// Track unavailable files by metadata when reading cannot obtain bytes.
	mode     fs.FileMode
	modified int64
	size     int64
}

func nativeImageStatus(vault *workspace.Vault, relative string) nativeImageVersion {
	if vault.HasIndexedTextVersions() {
		if stamp := vault.PreviewImageStamp(relative); stamp != (workspace.IndexedNoteStamp{}) {
			return nativeImageVersion{previewImageVersion: previewImageVersion{stamp: stamp}}
		}
	}
	if info, err := vault.StatEntry(relative); err == nil && info.Mode().IsRegular() {
		return nativeImageVersion{mode: info.Mode(), modified: info.ModTime().UnixNano(), size: info.Size()}
	}
	return nativeImageVersion{}
}

func readNativePreviewImage(vault *workspace.Vault, relative string, track bool) ([]byte, string, nativeImageVersion, error) {
	var version nativeImageVersion
	if track {
		version = nativeImageStatus(vault, relative)
	}
	data, mime, err := vault.ReadWebPreviewImage(relative, 0)
	if err == nil && (track || mime == "image/svg+xml") {
		stamp := version.stamp
		if stamp != (workspace.IndexedNoteStamp{}) && vault.PreviewImageStamp(relative) != stamp {
			stamp = workspace.IndexedNoteStamp{}
		}
		version = nativeImageVersion{previewImageVersion: previewImageVersion{
			stamp: stamp, digest: sha256.Sum256(data), size: int64(len(data)),
		}}
	}
	return data, mime, version, err
}

func (images *nativePreviewImages) use(destination string) {
	if images.used == nil {
		images.used = make(map[string]struct{})
	}
	images.used[destination] = struct{}{}
}

func (images *nativePreviewImages) observe(app *workspaceWindow) {
	if images != nil {
		clear(images.used)
		if app != nil && images.vault == app.vault {
			app.nativeImageReaders = append(app.nativeImageReaders, images)
		}
	}
}

type nativeImageRequest struct {
	reader      *nativePreviewImages
	destination string
	load        *nativeImageLoad
}

func (app *workspaceWindow) nativeImageRequests() []nativeImageRequest {
	var requests []nativeImageRequest
	for _, reader := range app.nativeImageReaders {
		for destination := range reader.used {
			if load, ok := reader.loads.Load(destination); ok {
				requests = append(requests, nativeImageRequest{reader, destination, load.(*nativeImageLoad)})
			}
		}
	}
	return requests
}

func changedNativeImages(requests []nativeImageRequest, directories []string) []nativeImageRequest {
	type fileCheck struct {
		vault *workspace.Vault
		nativeImageDependency
	}
	checked := make(map[fileCheck]bool)
	var changed []nativeImageRequest
	for _, request := range requests {
		vault := request.reader.vault
		for _, file := range request.load.files {
			if !nativeImageInScope(file.path, directories) {
				continue
			}
			key := fileCheck{vault, file}
			stale, known := checked[key]
			if !known {
				if file.previewImageVersion.size > 0 {
					stale = file.previewImageVersion.changed(vault, file.path)
				} else {
					stale = file.nativeImageVersion != nativeImageStatus(vault, file.path)
				}
				checked[key] = stale
			}
			if stale {
				changed = append(changed, request)
				break
			}
		}
	}
	return changed
}

func nativeImageInScope(relative string, directories []string) bool {
	for _, directory := range directories {
		if strings.HasPrefix(relative, directory+"/") {
			return true
		}
	}
	return len(directories) == 0
}

func (request nativeImageRequest) invalidate() bool {
	if !request.reader.loads.CompareAndDelete(request.destination, request.load) {
		return false
	}
	request.reader.options.InvalidateImage(request.destination)
	_, used := request.reader.used[request.destination]
	return used
}
