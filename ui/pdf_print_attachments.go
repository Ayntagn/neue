package ui

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"

	"cyberwriter/internal/core/workspace"
)

const pdfPrintAttachmentMarker = `data-cw-print-pdf="`

//go:embed pdf_print_attachments.js
var pdfPrintAttachmentScript string

type pdfPrintAttachmentKey struct {
	vault *workspace.Vault
	path  string
}

type pdfPrintAttachment struct {
	pdfPrintAttachmentKey
	id   string
	size int64
}

// One export stages each authorized file once, even when many clauses use it.
type pdfPrintAttachments struct {
	ids   map[pdfPrintAttachmentKey]string
	files []pdfPrintAttachment
	bytes int64
}

func (attachments *pdfPrintAttachments) add(vault *workspace.Vault, path string) string {
	if attachments == nil {
		return ""
	}
	key := pdfPrintAttachmentKey{vault: vault, path: path}
	if id := attachments.ids[key]; id != "" {
		return id
	}
	info, err := vault.StatEntry(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 1 || info.Size() > previewPDFEmbedBytes-attachments.bytes {
		return ""
	}
	id := "cw-print-pdf-" + strconv.Itoa(len(attachments.files))
	if attachments.ids == nil {
		attachments.ids = make(map[pdfPrintAttachmentKey]string)
	}
	attachments.ids[key] = id
	attachments.files = append(attachments.files, pdfPrintAttachment{key, id, info.Size()})
	attachments.bytes += info.Size()
	return id
}

func writePDFPrintDocument(ctx context.Context, filename, document string, attachments pdfPrintAttachments) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(attachments.files) == 0 {
		return os.WriteFile(filename, []byte(document), 0o600)
	}
	// The file is private to this export. Write the inert assets directly to it
	// so the renderer never sends a large attachment through a WebView call.
	const end = "</body>\n</html>"
	head, ok := strings.CutSuffix(document, end)
	if !ok {
		return errors.New("the PDF export document has no closing body")
	}
	file, err := os.OpenFile(filename, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	return errors.Join(attachments.writeDocument(ctx, file, head, end), file.Close())
}

func (attachments pdfPrintAttachments) writeDocument(ctx context.Context, w io.Writer, head, end string) error {
	if _, err := io.WriteString(w, head); err != nil {
		return err
	}
	if err := writePortablePDFModuleBlobs(ctx, w); err != nil {
		return err
	}
	for _, attachment := range attachments.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		data, err := attachment.vault.ReadVaultPDFLimit(attachment.path, attachment.size)
		if err != nil {
			continue // Its fallback label remains in the document.
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writePDFGridBlob(w, attachment.id, bytes.NewReader(data)); err != nil {
			return err
		}
	}
	_, err := io.WriteString(w, end)
	return err
}
