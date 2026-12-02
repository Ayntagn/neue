// spec: FEAT-WYS-IMAGE / EV-MYGO-290 / EV-MYGO-351 / EV-MYGO-357
package ui

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"cyberwriter/ui/wysiwyg"
	mygoui "github.com/egoist/mygo/ui"
)

func TestVisualWikiImageSurvivesEditsAndReload(t *testing.T) {
	const name = "Pasted image 20261010225632.png"
	const token = "![[" + name + "]]"
	const original = token + "\n\nAfter.\n"
	app, tester, vault, file := imageWorkspace(t, original)
	writeImageFixture(t, filepath.Join(filepath.Dir(file), name), color.RGBA{110, 166, 230, 255})
	tester.Frame()
	doc := app.wys.session.Document
	if doc == nil {
		t.Fatal("the wiki image made the visual editor read-only")
	}
	requireImage := func(height float32) {
		t.Helper()
		picture, ok := tester.AccessByRole(mygoui.RoleImage, name)
		if !ok || picture.Bounds.H != height {
			t.Fatalf("expected loaded wiki bitmap of height %g, got %+v", height, picture)
		}
	}
	requireImage(200)
	end := doc.Text().Len()
	doc.SetSelection(end, end)
	tester.Frame()
	tester.Type(" Text")
	const edited = token + "\n\nAfter. Text\n"
	if got := app.draft.String(); got != edited {
		t.Fatalf("editing beside the wiki image saved %q", got)
	}
	picture, _ := tester.AccessByRole(mygoui.RoleImage, name)
	tester.Move(picture.Bounds.X+picture.Bounds.W/2, picture.Bounds.Y+picture.Bounds.H/2)
	if err := tester.Click("Edit image"); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Rotate Right"); err != nil {
		t.Fatal(err)
	}
	const rotated = token + " <!-- object-na-image: scale=1.00 rotate=90 -->\n\nAfter. Text\n"
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != edited {
		t.Fatalf("undo changed the wiki embed: %q", got)
	}
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	if !app.save() {
		t.Fatal(app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != rotated {
		t.Fatalf("saved %q, error %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	requireImage(120)
}

func TestVisualSVGReferencesSurviveEditUndoAndReopen(t *testing.T) {
	const path = "图片/状态图.svg"
	const references = "![普通引用](" + path + " \"原始图\")\n\n" +
		"![[" + path + "|120]]\n\n" +
		"![[" + path + "|状态图]] <!-- object-na-image: scale=1.25 rotate=90 -->\n\n"
	const original = references + "之后。\n"
	const edited = references + "之后。检查\n"
	app, tester, vault, file := imageWorkspace(t, original)
	imagePath := filepath.Join(filepath.Dir(file), filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(imagePath), 0o700); err != nil {
		t.Fatal(err)
	}
	const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="160" height="120"><text x="10" y="30">状态图</text></svg>`
	if err := os.WriteFile(imagePath, []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	checkProjection := func() {
		t.Helper()
		doc := app.wys.session.Document
		if doc == nil {
			t.Fatal("SVG Wiki embeds made the document read-only")
		}
		type imageProperties struct {
			wiki     bool
			width    int
			caption  string
			ratio    float64
			rotation int
		}
		text := doc.Text()
		var got []imageProperties
		for offset := 0; offset < text.Len(); offset++ {
			picture, ok := wysiwyg.ImageAt(text, offset)
			if !ok {
				continue
			}
			if picture.Source != path || !picture.Block {
				t.Fatalf("SVG attachment source = %q, block = %t", picture.Source, picture.Block)
			}
			got = append(got, imageProperties{picture.Wiki, picture.WikiWidth, picture.Caption, picture.Ratio, picture.Rotation})
		}
		want := []imageProperties{{false, 0, "原始图", 1, 0}, {true, 120, "", 1, 0}, {true, 0, "状态图", 1.25, 90}}
		if !slices.Equal(got, want) {
			t.Fatalf("SVG attachments = %+v, want %+v", got, want)
		}
	}
	tester.Frame()
	checkProjection()
	doc := app.wys.session.Document
	end := doc.Text().Len()
	doc.SetSelection(end, end)
	tester.Frame()
	tester.Type("检查")
	if got := app.draft.String(); got != edited {
		t.Fatalf("editing beside SVG references produced %q", got)
	}
	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	if got := app.draft.String(); got != original {
		t.Fatalf("undo produced %q", got)
	}
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	if !app.save() {
		t.Fatal(app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != edited {
		t.Fatalf("saved %q, error %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	checkProjection()
}

func TestVisualWikiImageUsesExplicitFrameThroughTransforms(t *testing.T) {
	const name = "图原件.png"
	const path = "图片/" + name
	const size = "0400x0200"
	const token = "![[" + path + "|" + size + "]]"
	const tail = "\n\n同一张行内图 ![[" + path + "|72x36]] 后续。\n"
	const original = token + tail
	const rotated = token + " <!-- object-na-image: scale=1.00 rotate=90 -->" + tail
	const resized = token + " <!-- object-na-image: scale=1.25 rotate=90 -->" + tail
	const caption = "更新图注"
	const captioned = "![[" + path + "|" + caption + "|" + size + "]] <!-- object-na-image: scale=1.25 rotate=90 -->" + tail
	app, tester, vault, file := imageWorkspace(t, original)
	folder := filepath.Join(filepath.Dir(file), "图片")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	writeImageFixture(t, filepath.Join(folder, name), color.RGBA{110, 166, 230, 255})
	tester.Frame()

	label := name
	requireImage := func(width, height float32) {
		t.Helper()
		image, ok := tester.AccessByRole(mygoui.RoleImage, label)
		if !ok || image.Bounds.W != width || image.Bounds.H != height {
			t.Fatalf("Wiki image frame = %+v, want %.0f × %.0f", image.Bounds, width, height)
		}
	}
	requireSource := func(want string) {
		t.Helper()
		if got := app.draft.String(); got != want {
			t.Fatalf("Markdown = %q, want %q", got, want)
		}
	}
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	requireImage(400, 200)
	text := app.wys.session.Document.Text()
	var inlineSized bool
	for offset, run := range text.Runs(0, text.Len()) {
		picture, ok := wysiwyg.ImageAt(text, offset)
		if ok && !picture.Block && picture.Source == path && run.Attributes.Attachment.Width == 72 &&
			run.Attributes.Attachment.Height == 36 {
			inlineSized = true
		}
	}
	if !inlineSized {
		t.Fatal("inline Wiki image did not reserve its 72 × 36 frame")
	}
	tester.SetSize(320, 831)
	tester.Frame()
	narrow, ok := tester.AccessByRole(mygoui.RoleImage, name)
	if !ok || narrow.Bounds.W < 1 || narrow.Bounds.W >= 400 || narrow.Bounds.H != 200 {
		t.Fatalf("narrow Wiki image frame = %+v, want constrained width with requested height", narrow.Bounds)
	}
	tester.SetSize(1294, 831)
	tester.Frame()

	click(name)
	click("Edit image")
	click("Rotate Right")
	requireImage(200, 400)
	requireSource(rotated)
	grip, ok := tester.AccessByRole(mygoui.RoleButton, "Resize image")
	if !ok || grip.Offscreen {
		t.Fatalf("resize handle = %+v", grip)
	}
	x, y := grip.Bounds.X+grip.Bounds.W/2, grip.Bounds.Y+grip.Bounds.H/2
	tester.Press(x, y)
	tester.Move(x, y+100)
	requireImage(250, 500)
	tester.Release(x, y+100)
	requireImage(250, 500)
	requireSource(resized)

	tester.Key(mygoui.Cmd, mygoui.KeyZ)
	requireImage(200, 400)
	requireSource(rotated)
	tester.Key(mygoui.Cmd|mygoui.Shift, mygoui.KeyZ)
	requireImage(250, 500)
	requireSource(resized)
	click("Toggle image caption")
	click("Write Image Caption")
	tester.Type(caption)
	tester.Advance(time.Second + time.Millisecond)
	tester.Frame()
	requireSource(captioned)
	label = caption
	requireImage(250, 500)
	if !app.save() {
		t.Fatal(app.problem)
	}
	saved, err := vault.ReadDocument("Image.md")
	if err != nil || saved.Text != captioned {
		t.Fatalf("saved %q, error %v", saved.Text, err)
	}
	app.setTabDocument(app.workspaceTab, saved)
	tester.Frame()
	requireImage(250, 500)
}
