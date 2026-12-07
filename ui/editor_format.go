package ui

import (
	mygoui "github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

var formattingCommands = [...]struct {
	label, symbol string
	format        markdownFormat
	key           mygoui.Key
}{
	{"Bold", "bold", boldFormat, mygoui.KeyB},
	{"Italic", "italic", italicFormat, mygoui.KeyI},
	{"Strike Through", "strikethrough", strikethroughFormat, mygoui.KeyUnknown},
	{"Embed Code", "chevron.left.forwardslash.chevron.right", inlineCodeFormat, mygoui.KeyBackquote},
	{"Link", "link", linkFormat, mygoui.KeyL},
	{"Highlight", "highlighter", highlightFormat, mygoui.KeyUnknown},
	{"Table", "tablecells", "", mygoui.KeyUnknown},
}

func (app *workspaceWindow) canFormatActiveDocument() bool {
	return app.sourceEditing() || (app.displayedMode() == wysiwygMode && app.wys.editable(app))
}

func (app *workspaceWindow) applyActiveFormatting(format markdownFormat) bool {
	if app.modalOpen {
		return false
	}
	if app.displayedMode() == wysiwygMode && app.wys.editable(app) {
		return app.wys.format(app, format)
	}
	return app.applyFormatting(format)
}

func (app *workspaceWindow) toggleBlockquote() {
	app.applyBlock("> ", (*richtext.Document).ToggleQuote)
}

func (app *workspaceWindow) taskList() {
	app.applyBlock("- [ ] ", func(d *richtext.Document) { d.ToggleList(richtext.Tasks) })
}

func (app *workspaceWindow) formattingInput(event mygoui.InputEvent) bool {
	if event.Kind != mygoui.InputKeyDown || event.Key == mygoui.KeyUnknown {
		return false
	}
	if event.Mods == mygoui.Cmd {
		for _, command := range formattingCommands {
			if command.key != mygoui.KeyUnknown && event.Key == command.key {
				return app.applyFormatting(command.format)
			}
		}
	}
	if app.modalOpen || app.commandPalette.open || app.quickSwitcher.open || app.quickActions.open {
		return false
	}
	switch {
	case app.matchesKeybindingEvent("format-strikethrough", event):
		return app.applyFormatting(strikethroughFormat)
	case app.matchesKeybindingEvent("format-highlight", event):
		return app.applyFormatting(highlightFormat)
	case app.matchesKeybindingEvent("insert-code-block", event):
		app.insertCodeBlock()
		return true
	case app.matchesKeybindingEvent("insert-blockquote", event):
		app.toggleBlockquote()
		return true
	case app.matchesKeybindingEvent("insert-bullet-list", event):
		app.bulletList()
		return true
	case app.matchesKeybindingEvent("insert-numbered-list", event):
		app.numberedList()
		return true
	case app.matchesKeybindingEvent("insert-task-list", event):
		app.taskList()
		return true
	case app.vault != nil && app.matchesKeybindingEvent("focus-vault-search", event):
		app.focusVaultSearchField()
		return true
	case app.matchesKeybindingEvent("toggle-sidebar", event):
		app.toggleVaultSidebar()
		return true
	case app.drawing == nil && (app.vault != nil || app.draft != nil) && app.matchesKeybindingEvent("toggle-ai", event):
		app.toggleAIWorkspace()
		return true
	case app.matchesKeybindingEvent("toggle-format-bar", event):
		app.toggleFormatToolbar()
		return true
	case app.draft != nil && app.drawing == nil && app.permitsActiveDocument() && app.matchesKeybindingEvent("toggle-properties", event):
		app.togglePropertiesPanel()
		return true
	case app.matchesKeybindingEvent("toggle-line-numbers", event):
		app.toggleLineNumbers()
		return true
	case app.matchesKeybindingEvent("prev-tab", event):
		app.moveTab(-1)
		return true
	case app.matchesKeybindingEvent("next-tab", event):
		app.moveTab(1)
		return true
	}
	return false
}

func (app *workspaceWindow) applyFormatting(format markdownFormat) bool {
	if app.modalOpen || (app.mode != sourceMode && app.mode != splitMode) || !formatMarkdown(app.code, format) {
		return false
	}
	app.focusSource = true
	return true
}
