// spec: FEAT-WYS-IMAGE / EV-UI-156 / EV-MYGO-432. The image edit controls extend the
// verified caption and local link persistence without changing either token.
package ui

import (
	"bytes"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func TestVisualImageTransformKeepsOriginalAndReopens(t *testing.T) {
	const token = "![旧 alt](<images/图%20原件.png> '图注')"
	const original = "# Image\n\n" + token + "\n\nAfter __bold__.\n"
	app, tester, vault, file := imageWorkspace(t, original)
	folder := filepath.Join(filepath.Dir(file), "images")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	asset := filepath.Join(folder, "图 原件.png")
	data := writeImageFixture(t, asset, color.RGBA{90, 130, 200, 255})
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	imageSize := func(w, h float32) {
		t.Helper()
		if info, ok := tester.AccessByRole(mygoui.RoleImage, "图注"); !ok || info.Bounds.W != w || info.Bounds.H != h {
			t.Fatalf("image bounds = %+v, want %.0f × %.0f", info.Bounds, w, h)
		}
	}
	assertSource := func(want string) {
		t.Helper()
		if got := app.draft.String(); got != want {
			t.Fatalf("Markdown = %q, want %q", got, want)
		}
	}
	edit := func(action string) {
		t.Helper()
		click("Edit image")
		click(action)
	}

	imageSize(120, 200)
	click("图注")
	edit("Rotate Right")
	imageSize(200, 120)
	const clockwise = "# Image\n\n" + token + " <!-- object-na-image: scale=1.00 rotate=90 -->\n\nAfter __bold__.\n"
	assertSource(clockwise)
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	assertSource(original)
	imageSize(120, 200)
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	assertSource(clockwise)
	imageSize(200, 120)

	edit("Rotate Left")
	assertSource(original)
	edit("Rotate Left")
	const counterclockwise = "# Image\n\n" + token + " <!-- object-na-image: scale=1.00 rotate=270 -->\n\nAfter __bold__.\n"
	assertSource(counterclockwise)
	click("Edit image")
	field, ok := tester.AccessByRole(mygoui.RoleTextField, "Scale (%)")
	if !ok || field.Offscreen {
		t.Fatalf("scale field = %+v", field)
	}
	tester.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	tester.Type("150")
	tester.Key(0, mygoui.KeyEnter)
	const scaled = "# Image\n\n" + token + " <!-- object-na-image: scale=1.50 rotate=270 -->\n\nAfter __bold__.\n"
	assertSource(scaled)
	imageSize(300, 180)
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	assertSource(counterclockwise)
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	assertSource(scaled)

	app.documentEdited = false
	if !app.save() {
		t.Fatal(app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != scaled {
		t.Fatalf("saved Markdown = %q, error %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	imageSize(300, 180)
	tester.SetSize(320, 831)
	tester.Frame()
	narrow, ok := tester.AccessByRole(mygoui.RoleImage, "图注")
	if !ok || narrow.Bounds.W >= 300 || narrow.Bounds.W < 1 ||
		narrow.Bounds.H < narrow.Bounds.W*.6-1 || narrow.Bounds.H > narrow.Bounds.W*.6+1 {
		t.Fatalf("rotated image did not fit the narrow editor: %+v", narrow)
	}
	tester.SetSize(1294, 831)
	tester.Frame()

	preview, _ := renderPreviewDocument(parser.New(webPreviewExtensions), saved.Text, "Image",
		app.previewOrigin().resources(), app.document.Path, false, true, &figureRender{})
	for _, want := range []string{"data:image/png;base64,", `alt="旧 alt"`, `title="图注"`,
		"width:min(100%,300px)", "aspect-ratio:200/120", "rotate(270deg)"} {
		if !strings.Contains(preview, want) {
			t.Errorf("Preview lacks %q: %s", want, preview)
		}
	}
	if strings.Contains(preview, "object-na-image:") {
		t.Fatal("Preview exposes image metadata as text")
	}

	click("图注")
	edit("Reset Image")
	assertSource(original)
	imageSize(120, 200)
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	assertSource(scaled)
	if got, err := os.ReadFile(asset); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("image bytes changed, error %v", err)
	}
}

func TestVisualWikiImageCornerResizeCommitsPortableWidth(t *testing.T) {
	const prefix = "# Image\n\n![[portrait.png|图注|"
	const suffix = "]]\n\nAfter **bold**.\n"
	const original = prefix + "120" + suffix
	const dragged = prefix + "200" + suffix
	const exact = prefix + "81" + suffix
	app, tester, vault, file := imageWorkspace(t, original)
	asset := filepath.Join(filepath.Dir(file), "portrait.png")
	data := writeImageFixture(t, asset, color.RGBA{80, 135, 210, 255})
	tester.Frame()
	if err := tester.Click("图注"); err != nil {
		t.Fatal(err)
	}
	grip, ok := tester.AccessByRole(mygoui.RoleButton, "Resize image width")
	if !ok || grip.Offscreen {
		t.Fatalf("corner grip is not operable: %+v", grip)
	}
	x, y := grip.Bounds.X+grip.Bounds.W/2, grip.Bounds.Y+grip.Bounds.H/2
	tester.Press(x, y)
	tester.Move(x+40, y)
	if app.draft.String() != original || !tester.HasText("200 × 333 px") {
		t.Fatalf("drag must show live dimensions and hold the original draft: %q", app.draft.String())
	}
	tester.Release(x+40, y)
	if app.draft.String() != dragged {
		t.Fatalf("release saved %q, want %q", app.draft.String(), dragged)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if app.draft.String() != original {
		t.Fatalf("one Undo must restore the original width: %q", app.draft.String())
	}

	if err := tester.Click("Edit image"); err != nil {
		t.Fatal(err)
	}
	field, ok := tester.AccessByRole(mygoui.RoleTextField, "Width (px)")
	if !ok || field.Offscreen {
		t.Fatalf("pixel width field: %+v", field)
	}
	tester.ClickAt(field.Bounds.X+field.Bounds.W/2, field.Bounds.Y+field.Bounds.H/2)
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	tester.Type("81")
	tester.Key(0, mygoui.KeyEnter)
	if app.draft.String() != exact || !app.save() {
		t.Fatalf("exact width was not saved: %q / %q", app.draft.String(), app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != exact {
		t.Fatalf("saved Markdown = %q / %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	if pic, ok := tester.AccessByRole(mygoui.RoleImage, "图注"); !ok || pic.Bounds.W != 81 || pic.Bounds.H != 135 {
		t.Fatalf("reopened image bounds = %+v", pic.Bounds)
	}
	for _, label := range []string{"图注", "Edit image", "Rotate Right"} {
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	if pic, ok := tester.AccessByRole(mygoui.RoleImage, "图注"); !ok || pic.Bounds.W != 135 || pic.Bounds.H != 81 {
		t.Fatalf("rotation lost the authored width: %+v", pic.Bounds)
	}
	if got, err := os.ReadFile(asset); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("the original bitmap changed: %v", err)
	}
}

// Adjacent embeds share one source line in existing notes. Each image
// needs its own editor without changing the spaces between references.
func TestVisualEditImagesOnSameSourceLine(t *testing.T) {
	const first = "![[first.png|First|80]]"
	const second = "![[second.png|Second|120]]"
	const separator = "  "
	const original = first + separator + second + "\n\nAfter __bold__.\n"
	app, tester, vault, file := imageWorkspace(t, original)
	writeImageFixture(t, filepath.Join(filepath.Dir(file), "first.png"), color.RGBA{80, 135, 210, 255})
	asset := filepath.Join(filepath.Dir(file), "second.png")
	data := writeImageFixture(t, asset, color.RGBA{210, 135, 80, 255})
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	click("First")
	if button, ok := tester.AccessByRole(mygoui.RoleButton, "Edit image"); !ok || button.Offscreen {
		t.Fatalf("first image has no reachable editor: %+v", button)
	}
	click("Edit image")
	width, ok := tester.AccessByRole(mygoui.RoleTextField, "Width (px)")
	if !ok || width.Offscreen {
		t.Fatalf("first image width field: %+v", width)
	}
	tester.ClickAt(width.Bounds.X+width.Bounds.W/2, width.Bounds.Y+width.Bounds.H/2)
	tester.Key(mygoui.Cmd, mygoui.KeyA)
	tester.Type("95")
	tester.Key(0, mygoui.KeyEnter)
	const wider = "![[first.png|First|95]]"
	if got := app.draft.String(); got != wider+separator+second+"\n\nAfter __bold__.\n" {
		t.Fatalf("resizing the first image changed adjacent source: %q", got)
	}
	click("Second")
	click("Edit image")
	click("Rotate Right")
	const rotated = wider + separator + second + " <!-- object-na-image: scale=1.00 rotate=90 -->\n\nAfter __bold__.\n"
	if got := app.draft.String(); got != rotated {
		t.Fatalf("rotation changed adjacent source: %q, want %q", got, rotated)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != original {
		t.Fatalf("undo did not restore the note: %q", got)
	}
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	if !app.save() {
		t.Fatal(app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != rotated {
		t.Fatalf("saved Markdown = %q / %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	if pic, ok := tester.AccessByRole(mygoui.RoleImage, "Second"); !ok || pic.Bounds.W != 200 || pic.Bounds.H != 120 {
		t.Fatalf("reopened inline image lost its rotation: %+v", pic)
	}
	preview, _ := renderPreviewDocument(parser.New(webPreviewExtensions), saved.Text, "Image",
		app.previewOrigin().resources(), app.document.Path, false, true, &figureRender{})
	if !strings.Contains(preview, `alt="First" width="95"`) ||
		!strings.Contains(preview, `class="md-inline-image"`) || !strings.Contains(preview, "rotate(90deg)") {
		t.Fatalf("Preview lost the two image transforms: %s", preview)
	}
	if got, err := os.ReadFile(asset); err != nil || !bytes.Equal(got, data) {
		t.Fatalf("original image changed: %v", err)
	}
}
