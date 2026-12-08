package page

import (
	"github.com/caelyreth/incipit/internal/editor/profile"
	"github.com/caelyreth/incipit/internal/editor/vocab"
	"github.com/caelyreth/incipit/internal/ui/components"
)

// toolIcons are the icons the tools and the page's menu draw offered
// commands with: the one table of the page that names commands, for how
// they look only. A command it does not name draws the default
// (toolIcon); a choice's draw none.
var toolIcons = map[vocab.CommandID]components.IconName{
	"figures.insert":   components.IconImage,
	"table.insert":     components.IconTable,
	"formats.strong":    components.IconBold,
	"formats.emphasis":  components.IconItalic,
	"formats.code":      components.IconCode,
	"formats.strike":    components.IconStrike,
	"formats.highlight": components.IconPencilSpark,
	"formats.wavy":      components.IconPen,
	"code.toggleFocus":  components.IconPreview,
	"scopes.shrink":     components.IconShrinkSelection,
	"scopes.expand":    components.IconExpandSelection,
	// The page's menu.
	profile.LookUpCommand:    components.IconLookUp,
	"figures.copy":           components.IconDuplicate,
	"figures.save":           components.IconExport,
	"figures.preview":        components.IconPreview,
	"figures.edit":           components.IconPen,
	"figures.replace":        components.IconImage,
	"figures.delete":         components.IconTrash,
	"figures.alignStart":     components.IconAlignStart,
	"figures.alignCenter":    components.IconAlignCenter,
	"table.row-above":        components.IconRowAbove,
	"table.row-below":        components.IconRowBelow,
	"table.column-left":      components.IconColumnLeft,
	"table.column-right":     components.IconColumnRight,
	"table.delete-row":       components.IconRowRemove,
	"table.delete-column":    components.IconColumnRemove,
	"table.delete":           components.IconTrash,
	"table.header":           components.IconTable,
	"table.align-start":      components.IconAlignStart,
	"table.align-center":     components.IconAlignCenter,
	"table.align-end":        components.IconAlignEnd,
	"formulas.toggleDialect": components.IconCode,
}

// toolIcon is an offered command's icon, the default where the table
// names none.
func toolIcon(id vocab.CommandID) components.IconName {
	if icon, ok := toolIcons[id]; ok {
		return icon
	}
	return components.IconCommand
}
