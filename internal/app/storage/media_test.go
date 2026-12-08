package storage

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/image/tiff"
)

func picture(t *testing.T, width, height int, shade uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := range width {
		img.Set(x, 0, color.RGBA{R: shade, A: 255})
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, img); err != nil {
		t.Fatal(err)
	}
	return encoded.Bytes()
}

func TestAPictureIsKeptOnceUnderItsHash(t *testing.T) {
	store := openStore(t, t.TempDir())
	defer store.Close()
	data := picture(t, 3, 2, 10)
	first, err := store.AddMedia(data, "shot.png")
	if err != nil {
		t.Fatal(err)
	}
	if first.Width != 3 || first.Height != 2 || first.Type != "image/png" || first.Name != "shot.png" {
		t.Fatalf("kept %+v", first)
	}
	again, err := store.AddMedia(data, "copy.png")
	if err != nil {
		t.Fatal(err)
	}
	if again != first {
		t.Fatalf("the same bytes were kept again as %+v", again)
	}
	written, err := os.ReadFile(store.MediaFile(first))
	if err != nil || !bytes.Equal(written, data) {
		t.Fatalf("the file holds %d bytes (%v), want the picture's %d", len(written), err, len(data))
	}
	if filepath.Base(filepath.Dir(store.MediaFile(first))) != first.Hash[:2] {
		t.Fatalf("filed at %s", store.MediaFile(first))
	}
	if _, err := store.AddMedia([]byte("not a picture"), ""); !errors.Is(err, ErrMediaFormat) {
		t.Fatalf("text was taken as a picture: %v", err)
	}
}

func TestATIFFIsKeptAsAPNG(t *testing.T) {
	store := openStore(t, t.TempDir())
	defer store.Close()
	var encoded bytes.Buffer
	if err := tiff.Encode(&encoded, image.NewGray(image.Rect(0, 0, 4, 4)), nil); err != nil {
		t.Fatal(err)
	}
	media, err := store.AddMedia(encoded.Bytes(), "scan.tiff")
	if err != nil {
		t.Fatal(err)
	}
	if media.Type != "image/png" || media.Name != "scan.png" || filepath.Ext(store.MediaFile(media)) != ".png" {
		t.Fatalf("kept %+v at %s", media, store.MediaFile(media))
	}
	written, err := os.ReadFile(store.MediaFile(media))
	if err != nil {
		t.Fatal(err)
	}
	if _, format, err := image.Decode(bytes.NewReader(written)); err != nil || format != "png" {
		t.Fatalf("stored format = %q, error = %v; want PNG", format, err)
	}
}

// What a crash leaves, a half-written file and a whole one whose row was
// never written, is swept at the next launch; a picture with its row stays.
func TestFilesWithoutARowAreSweptAtTheNextLaunch(t *testing.T) {
	root := t.TempDir()
	store := openStore(t, root)
	kept, err := store.AddMedia(picture(t, 2, 2, 1), "")
	if err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(filepath.Dir(store.MediaFile(kept)), ".1.partial")
	if err := os.WriteFile(stray, []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(root, mediaDir, "ff", "ff00.png")
	if err := os.MkdirAll(filepath.Dir(orphan), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphan, picture(t, 1, 1, 3), 0o644); err != nil {
		t.Fatal(err)
	}
	store.Close()

	store = openStore(t, root)
	defer store.Close()
	if _, ok := store.Media(kept.Hash); !ok {
		t.Fatal("a picture with its row was swept")
	}
	if _, err := os.Stat(store.MediaFile(kept)); err != nil {
		t.Fatalf("the kept picture's file went: %v", err)
	}
	for _, path := range []string{stray, orphan} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is still there (%v)", path, err)
		}
	}
}

// A picture goes out as it came, under the name it came with or one of its
// type, and to the clipboard as a PNG.
func TestAPictureGoesOutAsAFileOrAPNG(t *testing.T) {
	store := openStore(t, t.TempDir())
	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, image.NewGray(image.Rect(0, 0, 3, 2)), nil); err != nil {
		t.Fatal(err)
	}
	m, err := store.AddMedia(encoded.Bytes(), "")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.FileName(); got != "Picture.jpg" {
		t.Fatalf("file name %q", got)
	}
	if named, _ := store.AddMedia(picture(t, 2, 2, 9), "Bay.png"); named.FileName() != "Bay.png" {
		t.Fatalf("file name %q", named.FileName())
	}
	data, err := store.MediaPNG(m)
	if err != nil {
		t.Fatal(err)
	}
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width != 3 || config.Height != 2 {
		t.Fatalf("PNG %+v, %v", config, err)
	}
}

func makeOrientedJPEG(t *testing.T, width, height, orientation int) []byte {
	t.Helper()
	// Distinct quadrant colors so rotation/reflection mistakes fail pixel checks.
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			var c color.NRGBA
			switch {
			case x < width/2 && y < height/2:
				c = color.NRGBA{R: 240, A: 255}
			case x >= width/2 && y < height/2:
				c = color.NRGBA{G: 240, A: 255}
			case x < width/2 && y >= height/2:
				c = color.NRGBA{B: 240, A: 255}
			default:
				c = color.NRGBA{R: 240, G: 240, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	b := raw.Bytes()

	var tiffHdr bytes.Buffer
	tiffHdr.WriteString("II")
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(42))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(8))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(1))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(0x0112))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(3))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(1))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(orientation))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint16(0))
	_ = binary.Write(&tiffHdr, binary.LittleEndian, uint32(0))

	var app1 bytes.Buffer
	app1.Write([]byte{0xff, 0xe1})
	_ = binary.Write(&app1, binary.BigEndian, uint16(2+6+tiffHdr.Len()))
	app1.WriteString("Exif\x00\x00")
	app1.Write(tiffHdr.Bytes())

	var out bytes.Buffer
	out.Write(b[:2])
	out.Write(app1.Bytes())
	out.Write(b[2:])
	return out.Bytes()
}

func makeOrientedTIFF(t *testing.T, width, height, orientation int) []byte {
	t.Helper()
	pix := make([]byte, 0, width*height*3)
	for y := range height {
		for x := range width {
			if x == 0 && y == 0 {
				pix = append(pix, 255, 0, 0)
			} else {
				pix = append(pix, 0, 0, 255)
			}
		}
	}
	// Layout: 8-byte header -> IFD (2 + 12*10 + 4 = 126 bytes) -> BitsPerSample (6) -> pixels.
	const (
		ifdOffset  = 8
		numEntries = 10
		bpsOffset  = ifdOffset + 2 + numEntries*12 + 4
		dataOffset = bpsOffset + 6
	)
	var out bytes.Buffer
	out.WriteString("II")
	_ = binary.Write(&out, binary.LittleEndian, uint16(42))
	_ = binary.Write(&out, binary.LittleEndian, uint32(ifdOffset))
	_ = binary.Write(&out, binary.LittleEndian, uint16(numEntries))
	entry := func(tag, typ uint16, count, val uint32) {
		_ = binary.Write(&out, binary.LittleEndian, tag)
		_ = binary.Write(&out, binary.LittleEndian, typ)
		_ = binary.Write(&out, binary.LittleEndian, count)
		if typ == 3 && count == 1 {
			_ = binary.Write(&out, binary.LittleEndian, uint16(val))
			_ = binary.Write(&out, binary.LittleEndian, uint16(0))
		} else {
			_ = binary.Write(&out, binary.LittleEndian, val)
		}
	}
	entry(256, 4, 1, uint32(width))
	entry(257, 4, 1, uint32(height))
	entry(258, 3, 3, bpsOffset)
	entry(259, 3, 1, 1) // no compression
	entry(262, 3, 1, 2) // RGB
	entry(273, 4, 1, dataOffset)
	entry(0x0112, 3, 1, uint32(orientation))
	entry(277, 3, 1, 3) // SamplesPerPixel = 3
	entry(278, 4, 1, uint32(height))
	entry(279, 4, 1, uint32(len(pix)))
	_ = binary.Write(&out, binary.LittleEndian, uint32(0))
	for range 3 {
		_ = binary.Write(&out, binary.LittleEndian, uint16(8))
	}
	out.Write(pix)
	return out.Bytes()
}

func TestAddMediaAndPNGHonorEXIFOrientation(t *testing.T) {
	store := openStore(t, t.TempDir())
	defer store.Close()

	// Orientations 1..8 on a 16x8 raw JPEG: 5..8 swap display dimensions to 8x16.
	for _, tc := range []struct {
		o       int
		wantW   int
		wantH   int
		topLeft string // dominant channel expected near (1, 1) of upright PNG
	}{
		{1, 16, 8, "R"},
		{2, 16, 8, "G"},
		{3, 16, 8, "RG"},
		{4, 16, 8, "B"},
		{5, 8, 16, "R"},
		{6, 8, 16, "B"},  // 90 CW: bottom-left (B) rotates to top-left
		{7, 8, 16, "RG"}, // transverse
		{8, 8, 16, "G"},  // 270 CW: top-right (G) rotates to top-left
	} {
		jpg := makeOrientedJPEG(t, 16, 8, tc.o)
		m, err := store.AddMedia(jpg, "photo.jpg")
		if err != nil {
			t.Fatalf("orientation %d AddMedia: %v", tc.o, err)
		}
		if m.Width != tc.wantW || m.Height != tc.wantH {
			t.Fatalf("orientation %d size = %dx%d, want %dx%d", tc.o, m.Width, m.Height, tc.wantW, tc.wantH)
		}
		pngData, err := store.MediaPNG(m)
		if err != nil {
			t.Fatalf("orientation %d MediaPNG: %v", tc.o, err)
		}
		decoded, err := png.Decode(bytes.NewReader(pngData))
		if err != nil {
			t.Fatalf("orientation %d png.Decode: %v", tc.o, err)
		}
		if b := decoded.Bounds(); b.Dx() != tc.wantW || b.Dy() != tc.wantH {
			t.Fatalf("orientation %d PNG size = %dx%d, want %dx%d", tc.o, b.Dx(), b.Dy(), tc.wantW, tc.wantH)
		}
		r, g, b, _ := decoded.At(1, 1).RGBA()
		switch tc.topLeft {
		case "R":
			if !(r > g && r > b) {
				t.Fatalf("orientation %d top-left RGB=(%d,%d,%d), want R", tc.o, r>>8, g>>8, b>>8)
			}
		case "G":
			if !(g > r && g > b) {
				t.Fatalf("orientation %d top-left RGB=(%d,%d,%d), want G", tc.o, r>>8, g>>8, b>>8)
			}
		case "B":
			if !(b > r && b > g) {
				t.Fatalf("orientation %d top-left RGB=(%d,%d,%d), want B", tc.o, r>>8, g>>8, b>>8)
			}
		case "RG":
			if !(r > b && g > b) {
				t.Fatalf("orientation %d top-left RGB=(%d,%d,%d), want R+G", tc.o, r>>8, g>>8, b>>8)
			}
		}
	}

	// TIFF with Orientation 6 (16x8 raw -> 8x16 upright normalized PNG).
	tif := makeOrientedTIFF(t, 16, 8, 6)
	tm, err := store.AddMedia(tif, "scan.tiff")
	if err != nil {
		t.Fatalf("TIFF AddMedia: %v", err)
	}
	if tm.Width != 8 || tm.Height != 16 {
		t.Fatalf("TIFF size = %dx%d, want 8x16", tm.Width, tm.Height)
	}
	tPNG, err := store.MediaPNG(tm)
	if err != nil {
		t.Fatalf("TIFF MediaPNG: %v", err)
	}
	tDecoded, err := png.Decode(bytes.NewReader(tPNG))
	if err != nil {
		t.Fatalf("TIFF png.Decode: %v", err)
	}
	if b := tDecoded.Bounds(); b.Dx() != 8 || b.Dy() != 16 {
		t.Fatalf("TIFF PNG size = %dx%d, want 8x16", b.Dx(), b.Dy())
	}
	// Origin pixel (0,0) rotated 90 CW lands at top-right (7, 0).
	r, _, bCh, _ := tDecoded.At(7, 0).RGBA()
	if !(r > bCh) {
		t.Fatalf("TIFF rotated pixel at (7,0) RGB=(%d,%d), want R", r>>8, bCh>>8)
	}
}
