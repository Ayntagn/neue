//go:build !darwin

package ui

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/egoist/mygo"
)

func (viewer *workspacePDFWindow) mount(data []byte) error {
	win := viewer.win
	page := win.Page()
	if page == nil {
		return errors.New("the PDF viewer has no page")
	}
	dir, err := os.MkdirTemp("", "cyberwriter-vault-pdf-")
	if err != nil {
		return err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	defer func() {
		if err != nil {
			cleanup()
		}
	}()

	filename := filepath.Join(dir, "attachment.html")
	err = writeWorkspacePDFFile(filename, win.Title(), data)
	if err != nil {
		return err
	}
	// Install the close handler and start navigation in one main-loop turn.
	// The caller prepares bytes on a worker and may close the window meanwhile.
	err = errors.New("the PDF viewer closed before loading")
	mygo.RunOnMain(func() {
		if win.IsDestroyed() {
			return
		}
		page.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })
		page.OnWillNavigate(func(e *mygo.NavigateEvent) { e.PreventDefault() })
		page.OnDOMReady(func() {
			viewer.jumpToPage = func(number int) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_, _ = page.EvalContext(ctx, fmt.Sprintf("window.attachmentPDFPage = %d; window.scrollAttachmentPDFPage?.()", number))
			}
			viewer.requestPage(viewer.requestedPage)
		})
		if err = page.LoadFile(filename); err == nil {
			win.OnClosed(cleanup)
			viewer.zoom = func(action workspacePDFZoom) {
				ctx, cancel := context.WithTimeout(context.Background(), time.Second)
				defer cancel()
				_, _ = page.EvalContext(ctx, fmt.Sprintf("window.adjustAttachmentPDFZoom?.(%q)", action))
			}
		}
	})
	return err
}

func writeWorkspacePDFFile(filename, title string, data []byte) error {
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(file)
	err = writeWorkspacePDF(w, title, data)
	return errors.Join(err, w.Flush(), file.Close())
}
