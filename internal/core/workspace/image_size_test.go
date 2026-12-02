// regression: EV-IMAGE-228-001 / FEAT-NOTE-DROP
package workspace

import (
	"bytes"
	"crypto/sha256"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLocalImageImportAcceptsPNGAboveFourMiB(t *testing.T) {
	var buffer bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&buffer, image.NewGray(image.Rect(0, 0, 2200, 2000))); err != nil {
		t.Fatal(err)
	}
	original := buffer.Bytes()
	if len(original) <= 4<<20 {
		t.Fatalf("PNG fixture is only %d bytes", len(original))
	}
	root := t.TempDir()
	vault, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	const note = "note.md"
	if err := os.WriteFile(filepath.Join(root, note), []byte("An image."), 0o600); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "Large screenshot.png")
	local := filepath.Join(root, "existing.png")
	for _, filename := range []string{external, local} {
		if err := os.WriteFile(filename, original, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, relative string
		importImage    func() (string, error)
	}{
		{"file", "images/Large screenshot.png", func() (string, error) { return vault.ImportImage(note, external) }},
		{"existing", "existing.png", func() (string, error) { return vault.ImportImage(note, local) }},
		{"clipboard", "images/Pasted image 20261201174143.png", func() (string, error) {
			return vault.ImportPastedPNG(note, original, time.Date(2026, 12, 1, 17, 41, 43, 0, time.UTC))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			destination, err := tc.importImage()
			if err != nil {
				t.Fatal(err)
			}
			relative, ok := ResolveImagePath(note, destination)
			if !ok || relative != tc.relative {
				t.Fatalf("imported image target = %q", destination)
			}
			data, mime, err := vault.ReadPreviewImage(relative, 0)
			if err != nil || mime != "image/png" || !bytes.Equal(data, original) {
				t.Fatalf("preview PNG changed or could not be read: mime=%q bytes=%d error=%v", mime, len(data), err)
			}
			if !vault.PreviewImageMatches(relative, int64(len(original)), sha256.Sum256(original)) {
				t.Fatal("preview digest did not match the saved image")
			}
		})
	}
	if _, err := vault.ImportDownloadedImage(note, "https://example.test/image.png", original); err == nil || !strings.Contains(err.Error(), "4 MiB") {
		t.Fatalf("HTTP attachment import accepted a response above its limit: %v", err)
	}
}
