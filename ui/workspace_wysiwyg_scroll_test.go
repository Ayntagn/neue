// regression: scrolling over an existing WYSIWYG image stalled the document,
// and a picture scrolled partly out of view lost its edit button.
package ui

import (
	"image/color"
	"path/filepath"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
)

func TestVisualImageScrollFollowsPointer(t *testing.T) {
	_, tester, _, note := imageWorkspace(t,
		"# Scroll\n\n![photo](portrait.png \"Scroll photo\") <!-- object-na-image: scale=2.00 rotate=0 -->\n\n"+
			strings.Repeat("More content below the picture.\n\n", 80))
	writeImageFixture(t, filepath.Join(filepath.Dir(note), "portrait.png"), color.RGBA{110, 166, 230, 255})
	tester.Frame()
	imageBounds := func() mygoui.Rect {
		t.Helper()
		photo, ok := tester.AccessByRole(mygoui.RoleImage, "Scroll photo")
		if !ok || photo.Offscreen {
			t.Fatalf("photo is not visible: %+v", photo)
		}
		return photo.Bounds
	}
	before := imageBounds()
	x, y := before.X+before.W/2, before.Y+before.H/2
	tester.Scroll(x, y, 0, 64)
	overImage := imageBounds()
	tester.Scroll(before.X-10, y, 0, 64)
	overMargin := imageBounds()
	if overImage.Y != before.Y-64 || overMargin.Y != overImage.Y-64 {
		t.Fatalf("expected equal 64-DIP scrolling over image and margin: y=%v, %v, %v",
			before.Y, overImage.Y, overMargin.Y)
	}
	tester.Wheel(x, y, 0, -32)
	if after := imageBounds(); after.Y != overMargin.Y+32 {
		t.Fatalf("mouse wheel over the image moved it by %v DIPs, want 32", after.Y-overMargin.Y)
	}

	tester.Scroll(before.X-10, y, 0, 150)
	editor, ok := tester.AccessByRole(mygoui.RoleTextField, "WYSIWYG editor")
	partial := imageBounds()
	if !ok || partial.Y >= editor.Bounds.Y || partial.Y+partial.H <= editor.Bounds.Y+40 {
		t.Fatalf("expected photo partly clipped at the top of the editor: photo=%+v, editor=%+v",
			partial, editor.Bounds)
	}
	tester.Move(x, editor.Bounds.Y+24)
	action, ok := tester.AccessByRole(mygoui.RoleButton, "Edit image")
	if !ok || action.Offscreen || action.Bounds.Y < editor.Bounds.Y {
		t.Fatalf("the partly visible image lost its edit button: %+v", action)
	}
	tester.ClickAt(action.Bounds.X+action.Bounds.W/2, action.Bounds.Y+action.Bounds.H/2)
	if width, ok := tester.AccessByRole(mygoui.RoleTextField, "Width (px)"); !ok || width.Offscreen {
		t.Fatalf("the edit button on a clipped image did not open the width field: %+v", width)
	}
}
