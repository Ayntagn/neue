package workspace

import (
	"context"
	"io/fs"
	"sync"

	"object-na.local/shortsearch"
)

type sidebarBodyReader struct {
	mu       sync.Mutex
	filename string
	reader   *shortsearch.Reader
	closed   bool
}

// SidebarBodyReader returns the Vault's reusable read-only candidate index.
func (v *Vault) SidebarBodyReader(ctx context.Context, filename string) (*shortsearch.Reader, error) {
	state := &v.sidebarBody
	state.mu.Lock()
	defer state.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if state.closed {
		return nil, fs.ErrClosed
	}
	if state.reader != nil && state.filename == filename {
		return state.reader, nil
	}
	reader, err := shortsearch.OpenReader(ctx, filename)
	if err != nil {
		return nil, err
	}
	if state.reader != nil {
		_ = state.reader.Close()
	}
	state.filename, state.reader = filename, reader
	return reader, nil
}

func (state *sidebarBodyReader) close() error {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.closed = true
	if state.reader == nil {
		return nil
	}
	err := state.reader.Close()
	state.reader = nil
	return err
}
