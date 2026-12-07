// spec: FEAT-001 / EV-UI-057
package ui

import (
	"os"
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/workspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestPaneMaximizationRestoresDocumentLayout(t *testing.T) {
	const saved = "# Pane study\n\nSaved text.\n"
	app, tester, filename := snippetsWorkspace(t, "PaneStudy.md", saved, splitMode)
	vault, err := workspace.Open(filepath.Dir(filename))
	if err != nil {
		t.Fatal(err)
	}
	defer vault.Close()
	app.vault, app.vaultVisible = vault, true
	app.openInspector(inspectorOutline)
	app.preferences.ShowFormatToolbar = true
	other := app.blankTab()
	app.setTabDocument(other, workspace.Document{Path: "Second.md", Text: "# Second note\n"})
	app.tabs = append(app.tabs, other)
	primary := app.workspaceTab
	tester.Frame()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
	}
	bounds := func(label string) mygoui.Rect {
		t.Helper()
		node, ok := tester.Access(label)
		if !ok {
			t.Fatalf("%s is missing", label)
		}
		return node.Bounds
	}
	before := map[string]mygoui.Rect{}
	for _, label := range []string{"Source editor", "Markdown Preview", "Vault sidebar", "Outline", "tab bar"} {
		before[label] = bounds(label)
	}
	for _, sample := range []struct{ name, kept, hidden string }{
		{"editor", "Source editor", "Markdown Preview"},
		{"preview", "Markdown Preview", "Source editor"},
	} {
		footer := bounds("Document status")
		if sample.name == "preview" {
			click("Preview Actions")
			if err := tester.ChooseMenuItem("Maximize preview"); err != nil {
				t.Fatal(err)
			}
		} else {
			app.toggleActivePaneMaximizationFor(editorMaximized)
			tester.Frame()
		}
		if app.mode != splitMode || app.focusMode || bounds(sample.kept).W <= before[sample.kept].W {
			t.Fatalf("%s maximization changed the base mode or did not expand", sample.name)
		}
		for _, label := range []string{sample.hidden, "Vault sidebar", "Outline"} {
			if _, ok := tester.Access(label); ok {
				t.Fatalf("%s is still visible with %s maximized", label, sample.name)
			}
		}
		if bounds("tab bar") != before["tab bar"] || bounds("Document status") != footer {
			t.Fatalf("tab bar or footer moved with %s maximized", sample.name)
		}
		if sample.name == "editor" {
			tester.Key(mygoui.Cmd, mygoui.KeyA)
			tester.Type("# Pane study\n\nEdited in the expanded source.\n")
			click("Second.md")
			if bounds("Vault sidebar") != before["Vault sidebar"] {
				t.Fatal("the other tab inherited the expanded layout")
			}
			click("PaneStudy.md")
			if app.workspaceTab != primary || bounds(sample.kept).W <= before[sample.kept].W {
				t.Fatal("returning to the tab did not restore its expanded layout")
			}
		}
		if sample.name == "preview" {
			click("Preview Actions")
			if err := tester.ChooseMenuItem("Exit maximized preview"); err != nil {
				t.Fatal(err)
			}
		} else {
			app.toggleActivePaneMaximizationFor(editorMaximized)
			tester.Frame()
		}
		for label, original := range before {
			got := bounds(label)
			if label == "tab bar" {
				// Editing the tab adds a dirty indicator dot, which may slightly widen the inline IDE tab strip.
				if got.X != original.X || got.Y != original.Y || got.H != original.H {
					t.Fatalf("tab bar shifted vertically/origin: got %+v, want %+v", got, original)
				}
				continue
			}
			if got != original {
				t.Fatalf("%s did not restore its original frame: got %+v, want %+v", label, got, original)
			}
		}
	}
	app.setMode(wysiwygMode)
	tester.Frame()
	wysBefore := bounds("cyberWriter WYSIWYG")
	app.toggleActivePaneMaximizationFor(editorMaximized)
	tester.Frame()
	if app.mode != wysiwygMode || bounds("cyberWriter WYSIWYG").W <= wysBefore.W {
		t.Fatal("WYSIWYG maximization did not expand the visual editor")
	}
	app.setMode(splitMode)
	tester.Frame()
	if bounds("Source editor") != before["Source editor"] || bounds("Vault sidebar") != before["Vault sidebar"] {
		t.Fatal("the explicit view choice did not restore the split layout")
	}
	if disk, err := os.ReadFile(filename); err != nil || string(disk) != saved || app.draft.String() != "# Pane study\n\nEdited in the expanded source.\n" {
		t.Fatalf("maximization changed or lost the draft or file: %q, %v", disk, err)
	}
}

func TestPaneMaximizationFromCompactPDFLayout(t *testing.T) {
	app, _, _ := snippetsWorkspace(t, "Preview.md", "# PDF preview\n", splitMode)
	app.openInspector(inspectorOutline)
	app.pdfPreview.enabled = true
	app.pdfPreview.form = newExportPageForm(app.preferences.Export)
	app.pdfPreview.viewer.payload = []byte("cached PDF")
	tester := mygoui.NewTester(app.previewToolbar, 800, 60)
	if err := tester.Click("PDF Layout"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("Maximize preview"); err != nil {
		t.Fatal(err)
	}
	if app.maximizedPane != previewMaximized || !app.pdfPreview.enabled || string(app.pdfPreview.viewer.payload) != "cached PDF" {
		t.Fatal("the compact PDF command did not expand the pane and retain the PDF")
	}
	if err := tester.Click("Preview Actions"); err != nil {
		t.Fatal(err)
	}
	if err := tester.ChooseMenuItem("Exit maximized preview"); err != nil {
		t.Fatalf("Exit maximized preview missing from Preview Actions: %v", err)
	}
}
