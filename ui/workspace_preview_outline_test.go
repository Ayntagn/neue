// spec: FEAT-001 / EV-PREVIEW-OUTLINE-001. Preview outline navigation preserves the reading mode.
package ui

import (
	"os"
	"strings"
	"testing"

	mygoui "github.com/egoist/mygo/ui"
)

func TestPreviewOutlineKeepsReadingMode(t *testing.T) {
	const title = "Jump target 中文"
	content := "---\ntitle: Properties\n---\n\n# Opening\n\n" +
		strings.Repeat("A paragraph before the target.\n\n", 40) +
		title + "\n------------\n\n" + strings.Repeat("A paragraph after the target.\n\n", 40)
	for _, tc := range []struct {
		mode   int
		button string
	}{{previewMode, "Toggle Outline"}, {splitMode, "Toggle Preview Outline"}} {
		t.Run(tc.button, func(t *testing.T) {
			app, view, note := snippetsWorkspace(t, "Outline.md", content, tc.mode)
			app.code.Select(0, 4)
			selection := app.code.Selection()
			click := func(label string) {
				t.Helper()
				button, ok := view.AccessByRole(mygoui.RoleButton, label)
				if !ok || button.Offscreen || button.Disabled {
					t.Fatalf("%q unavailable: %+v", label, button)
				}
				view.ClickAt(button.Bounds.X+button.Bounds.W/2, button.Bounds.Y+button.Bounds.H/2)
			}
			if err := view.Click("Preview Actions"); err != nil {
				t.Fatal(err)
			}
			if err := view.ChooseMenuItem(tc.button); err != nil {
				t.Fatal(err)
			}
			if _, ok := view.AccessByRole(mygoui.RoleButton, "title: Properties"); ok {
				t.Fatal("frontmatter appeared in the Preview outline")
			}
			click(title)
			if app.displayedMode() != tc.mode || !app.outlineVisible || app.code.Selection() != selection {
				t.Fatal("the preview jump changed the mode, closed the outline or moved the source selection")
			}
			heading, ok := view.AccessByRole(mygoui.RoleHeading, title)
			if !ok || heading.Offscreen {
				t.Fatalf("native preview did not reveal the Setext heading: %+v", heading)
			}
			if got, err := os.ReadFile(note); err != nil || string(got) != content || app.draft.Modified() {
				t.Fatalf("jumping modified the note or draft: %v", err)
			}
			click("Close Outline")
			if app.outlineVisible {
				t.Fatal("Close Outline left the panel open")
			}
		})
	}
}
