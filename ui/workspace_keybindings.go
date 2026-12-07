package ui

import (
	"runtime"
	"strings"

	mygoui "github.com/egoist/mygo/ui"
)

type appKeybindingSpec struct {
	ID, Title, TitleZH, Section, DefaultMac, DefaultOther string
}

var appKeybindingSpecs = []appKeybindingSpec{
	{
		ID: "toggle-sidebar", Title: "Toggle Vault Sidebar", TitleZH: "切换资料库侧栏", Section: "View",
		DefaultMac: "Cmd+Shift+B", DefaultOther: "Ctrl+Shift+B",
	},
	{
		ID: "toggle-ai", Title: "Toggle AI Panel", TitleZH: "切换 AI 面板", Section: "AI Workspace",
		DefaultMac: "Cmd+Shift+A", DefaultOther: "Ctrl+Shift+A",
	},
	{
		ID: "toggle-format-bar", Title: "Toggle Formatting Toolbar", TitleZH: "切换格式工具栏", Section: "View",
		DefaultMac: "Cmd+Alt+T", DefaultOther: "Ctrl+Alt+T",
	},
	{
		ID: "toggle-properties", Title: "Toggle Properties Inspector", TitleZH: "切换属性检查器", Section: "View",
		DefaultMac: "Cmd+Alt+I", DefaultOther: "Ctrl+Alt+I",
	},
	{
		ID: "focus-vault-search", Title: "Search Vault", TitleZH: "搜索资料库", Section: "Navigation",
		DefaultMac: "Cmd+Shift+L", DefaultOther: "Ctrl+Shift+L",
	},
	{
		ID: "toggle-outline", Title: "Toggle Outline", TitleZH: "切换大纲侧栏", Section: "View",
		DefaultMac: "Cmd+Shift+O", DefaultOther: "Ctrl+Shift+O",
	},
	{
		ID: "toggle-focus-mode", Title: "Toggle Focus Mode", TitleZH: "切换专注模式", Section: "View",
		DefaultMac: "Cmd+Shift+F", DefaultOther: "Ctrl+Shift+F",
	},
	{
		ID: "toggle-line-numbers", Title: "Toggle Line Numbers", TitleZH: "切换行号", Section: "View",
		DefaultMac: "Cmd+;", DefaultOther: "Ctrl+;",
	},
	{
		ID: "toggle-multi-file", Title: "Toggle Multi-File View", TitleZH: "切换多文件视图", Section: "View",
		DefaultMac: "Cmd+Alt+M", DefaultOther: "Ctrl+Alt+M",
	},
	{
		ID: "maximize-pane", Title: "Maximize Active Pane", TitleZH: "最大化当前面板", Section: "View",
		DefaultMac: "Cmd+Alt+Enter", DefaultOther: "Ctrl+Alt+Enter",
	},
	{
		ID: "prev-tab", Title: "Previous Tab", TitleZH: "上一个标签页", Section: "Navigation",
		DefaultMac: "Cmd+Shift+[", DefaultOther: "Ctrl+Shift+[",
	},
	{
		ID: "next-tab", Title: "Next Tab", TitleZH: "下一个标签页", Section: "Navigation",
		DefaultMac: "Cmd+Shift+]", DefaultOther: "Ctrl+Shift+]",
	},
	{
		ID: "preview-zoom-in", Title: "Preview Zoom In", TitleZH: "放大预览", Section: "View",
		DefaultMac: "Cmd+Alt+=", DefaultOther: "Ctrl+Alt+=",
	},
	{
		ID: "preview-zoom-out", Title: "Preview Zoom Out", TitleZH: "缩小预览", Section: "View",
		DefaultMac: "Cmd+Alt+-", DefaultOther: "Ctrl+Alt+-",
	},
	{
		ID: "preview-zoom-reset", Title: "Preview Zoom Reset", TitleZH: "重置预览缩放", Section: "View",
		DefaultMac: "Cmd+Alt+0", DefaultOther: "Ctrl+Alt+0",
	},
	{
		ID: "format-strikethrough", Title: "Strikethrough", TitleZH: "删除线", Section: "Formatting",
		DefaultMac: "Cmd+Shift+X", DefaultOther: "Ctrl+Shift+X",
	},
	{
		ID: "format-highlight", Title: "Highlight", TitleZH: "高亮", Section: "Formatting",
		DefaultMac: "Cmd+Shift+M", DefaultOther: "Ctrl+Shift+M",
	},
	{
		ID: "insert-code-block", Title: "Insert Code Block", TitleZH: "插入代码块", Section: "Formatting",
		DefaultMac: "Cmd+Alt+C", DefaultOther: "Ctrl+Alt+C",
	},
	{
		ID: "insert-blockquote", Title: "Insert Blockquote", TitleZH: "插入引用块", Section: "Formatting",
		DefaultMac: "Cmd+Alt+Q", DefaultOther: "Ctrl+Alt+Q",
	},
	{
		ID: "insert-bullet-list", Title: "Bullet List", TitleZH: "无序列表", Section: "Formatting",
		DefaultMac: "Cmd+Shift+8", DefaultOther: "Ctrl+Shift+8",
	},
	{
		ID: "insert-numbered-list", Title: "Numbered List", TitleZH: "有序列表", Section: "Formatting",
		DefaultMac: "Cmd+Shift+7", DefaultOther: "Ctrl+Shift+7",
	},
	{
		ID: "insert-task-list", Title: "Task List", TitleZH: "任务列表", Section: "Formatting",
		DefaultMac: "Cmd+Shift+9", DefaultOther: "Ctrl+Shift+9",
	},
}

func findKeybindingSpec(id string) (appKeybindingSpec, bool) {
	for _, spec := range appKeybindingSpecs {
		if spec.ID == id {
			return spec, true
		}
	}
	return appKeybindingSpec{}, false
}

func (spec appKeybindingSpec) defaultSpec() string {
	return spec.defaultSpecForOS(runtime.GOOS == "darwin")
}

func (spec appKeybindingSpec) defaultSpecForOS(darwin bool) string {
	if darwin {
		return spec.DefaultMac
	}
	return spec.DefaultOther
}

func splitKeybindingTokens(spec string) ([]string, bool) {
	trimmed := strings.TrimSpace(spec)
	if trimmed == "" {
		return nil, false
	}
	trailingPlus := false
	if trimmed == "+" {
		return []string{"+"}, true
	}
	if strings.HasSuffix(trimmed, "++") {
		trailingPlus = true
		trimmed = strings.TrimSpace(trimmed[:len(trimmed)-2])
		if trimmed == "" {
			return nil, false
		}
	}
	raw := strings.Split(trimmed, "+")
	tokens := make([]string, 0, len(raw)+1)
	for _, part := range raw {
		token := strings.TrimSpace(part)
		if token == "" {
			return nil, false
		}
		tokens = append(tokens, token)
	}
	if trailingPlus {
		tokens = append(tokens, "+")
	}
	return tokens, len(tokens) > 0
}

func parseKeybinding(spec string) (mygoui.Modifiers, mygoui.Key, bool) {
	return parseKeybindingForOS(spec, runtime.GOOS == "darwin")
}

func parseKeybindingForOS(spec string, darwin bool) (mygoui.Modifiers, mygoui.Key, bool) {
	tokens, ok := splitKeybindingTokens(spec)
	if !ok {
		return 0, mygoui.KeyUnknown, false
	}
	var mods mygoui.Modifiers
	for _, mod := range tokens[:len(tokens)-1] {
		switch strings.ToLower(mod) {
		case "cmd", "command", "cmdorctrl", "⌘":
			if darwin {
				mods |= mygoui.Super
			} else {
				mods |= mygoui.Ctrl
			}
		case "super", "meta", "win":
			mods |= mygoui.Super
		case "ctrl", "control", "⌃":
			mods |= mygoui.Ctrl
		case "alt", "option", "opt", "⌥":
			mods |= mygoui.Alt
		case "shift", "⇧":
			mods |= mygoui.Shift
		default:
			return 0, mygoui.KeyUnknown, false
		}
	}
	key, ok := parseKeybindingKey(tokens[len(tokens)-1])
	if !ok {
		return 0, mygoui.KeyUnknown, false
	}
	return mods, key, true
}

var namedKeybindingKeys = map[string]mygoui.Key{
	"enter": mygoui.KeyEnter, "return": mygoui.KeyEnter, "↵": mygoui.KeyEnter, "↩": mygoui.KeyEnter,
	"escape": mygoui.KeyEscape, "esc": mygoui.KeyEscape, "⎋": mygoui.KeyEscape,
	"backspace": mygoui.KeyBackspace, "⌫": mygoui.KeyBackspace,
	"tab": mygoui.KeyTab, "⇥": mygoui.KeyTab,
	"space": mygoui.KeySpace, "␣": mygoui.KeySpace,
	"delete": mygoui.KeyDelete, "del": mygoui.KeyDelete, "⌦": mygoui.KeyDelete,
	"insert": mygoui.KeyInsert, "ins": mygoui.KeyInsert,
	"home": mygoui.KeyHome, "end": mygoui.KeyEnd,
	"pageup": mygoui.KeyPageUp, "pgup": mygoui.KeyPageUp,
	"pagedown": mygoui.KeyPageDown, "pgdn": mygoui.KeyPageDown,
	"left": mygoui.KeyLeft, "arrowleft": mygoui.KeyLeft, "←": mygoui.KeyLeft,
	"right": mygoui.KeyRight, "arrowright": mygoui.KeyRight, "→": mygoui.KeyRight,
	"up": mygoui.KeyUp, "arrowup": mygoui.KeyUp, "↑": mygoui.KeyUp,
	"down": mygoui.KeyDown, "arrowdown": mygoui.KeyDown, "↓": mygoui.KeyDown,
	"f1": mygoui.KeyF1, "f2": mygoui.KeyF2, "f3": mygoui.KeyF3, "f4": mygoui.KeyF4,
	"f5": mygoui.KeyF5, "f6": mygoui.KeyF6, "f7": mygoui.KeyF7, "f8": mygoui.KeyF8,
	"f9": mygoui.KeyF9, "f10": mygoui.KeyF10, "f11": mygoui.KeyF11, "f12": mygoui.KeyF12,
	"-": mygoui.KeyMinus, "minus": mygoui.KeyMinus,
	"=": mygoui.KeyEqual, "equal": mygoui.KeyEqual, "+": mygoui.KeyEqual, "plus": mygoui.KeyEqual,
	",": mygoui.KeyComma, "comma": mygoui.KeyComma,
	".": mygoui.KeyPeriod, "period": mygoui.KeyPeriod,
	"/": mygoui.KeySlash, "slash": mygoui.KeySlash,
	";": mygoui.KeySemicolon, "semicolon": mygoui.KeySemicolon,
	"'": mygoui.KeyQuote, "quote": mygoui.KeyQuote,
	"[": mygoui.KeyBracketLeft, "bracketleft": mygoui.KeyBracketLeft,
	"]": mygoui.KeyBracketRight, "bracketright": mygoui.KeyBracketRight,
	`\`: mygoui.KeyBackslash, "backslash": mygoui.KeyBackslash,
	"`": mygoui.KeyBackquote, "backquote": mygoui.KeyBackquote,
}

func parseKeybindingKey(token string) (mygoui.Key, bool) {
	if len(token) == 1 {
		ch := token[0]
		switch {
		case ch >= 'a' && ch <= 'z':
			return mygoui.KeyA + mygoui.Key(ch-'a'), true
		case ch >= 'A' && ch <= 'Z':
			return mygoui.KeyA + mygoui.Key(ch-'A'), true
		case ch >= '0' && ch <= '9':
			return mygoui.Key0 + mygoui.Key(ch-'0'), true
		}
	}
	key, ok := namedKeybindingKeys[strings.ToLower(token)]
	return key, ok
}

func formatKeybindingDisplay(spec string) string {
	return formatKeybindingDisplayForOS(spec, runtime.GOOS == "darwin")
}

func formatKeybindingDisplayForOS(spec string, darwin bool) string {
	mods, key, ok := parseKeybindingForOS(spec, darwin)
	if !ok {
		return strings.TrimSpace(spec)
	}
	if darwin {
		var b strings.Builder
		if mods&mygoui.Super != 0 {
			b.WriteString("⌘")
		}
		if mods&mygoui.Ctrl != 0 {
			b.WriteString("⌃")
		}
		if mods&mygoui.Alt != 0 {
			b.WriteString("⌥")
		}
		if mods&mygoui.Shift != 0 {
			b.WriteString("⇧")
		}
		b.WriteString(keyDisplayName(key, true))
		return b.String()
	}
	var parts []string
	if mods&mygoui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&mygoui.Super != 0 {
		parts = append(parts, "Super")
	}
	if mods&mygoui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&mygoui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	parts = append(parts, keyDisplayName(key, false))
	return strings.Join(parts, "+")
}

func formatShortcutSheetKey(spec string) string {
	return formatShortcutSheetKeyForOS(spec, runtime.GOOS == "darwin")
}

func formatShortcutSheetKeyForOS(spec string, darwin bool) string {
	mods, key, ok := parseKeybindingForOS(spec, darwin)
	if !ok {
		return shortcutLabel(strings.TrimSpace(spec))
	}
	if !darwin {
		return formatKeybindingDisplayForOS(spec, false)
	}
	var parts []string
	if mods&mygoui.Super != 0 {
		parts = append(parts, "⌘")
	}
	if mods&mygoui.Ctrl != 0 {
		parts = append(parts, "⌃")
	}
	if mods&mygoui.Alt != 0 {
		parts = append(parts, "⌥")
	}
	if mods&mygoui.Shift != 0 {
		parts = append(parts, "⇧")
	}
	parts = append(parts, keyDisplayName(key, true))
	return strings.Join(parts, " ")
}

func keyDisplayName(key mygoui.Key, darwin bool) string {
	if key >= mygoui.KeyA && key <= mygoui.KeyZ {
		return string(rune('A' + (key - mygoui.KeyA)))
	}
	if key >= mygoui.Key0 && key <= mygoui.Key9 {
		return string(rune('0' + (key - mygoui.Key0)))
	}
	if key >= mygoui.KeyF1 && key <= mygoui.KeyF12 {
		n := int(key-mygoui.KeyF1) + 1
		if n < 10 {
			return "F" + string(rune('0'+n))
		}
		return "F1" + string(rune('0'+n-10))
	}
	switch key {
	case mygoui.KeyEnter:
		if darwin {
			return "↩"
		}
		return "Enter"
	case mygoui.KeyEscape:
		if darwin {
			return "⎋"
		}
		return "Esc"
	case mygoui.KeyBackspace:
		if darwin {
			return "⌫"
		}
		return "Backspace"
	case mygoui.KeyTab:
		if darwin {
			return "⇥"
		}
		return "Tab"
	case mygoui.KeySpace:
		if darwin {
			return "␣"
		}
		return "Space"
	case mygoui.KeyDelete:
		if darwin {
			return "⌦"
		}
		return "Delete"
	case mygoui.KeyInsert:
		return "Insert"
	case mygoui.KeyHome:
		return "Home"
	case mygoui.KeyEnd:
		return "End"
	case mygoui.KeyPageUp:
		return "PageUp"
	case mygoui.KeyPageDown:
		return "PageDown"
	case mygoui.KeyLeft:
		return "←"
	case mygoui.KeyRight:
		return "→"
	case mygoui.KeyUp:
		return "↑"
	case mygoui.KeyDown:
		return "↓"
	case mygoui.KeyMinus:
		return "-"
	case mygoui.KeyEqual:
		return "="
	case mygoui.KeyComma:
		return ","
	case mygoui.KeyPeriod:
		return "."
	case mygoui.KeySlash:
		return "/"
	case mygoui.KeySemicolon:
		return ";"
	case mygoui.KeyQuote:
		return "'"
	case mygoui.KeyBracketLeft:
		return "["
	case mygoui.KeyBracketRight:
		return "]"
	case mygoui.KeyBackslash:
		return `\`
	case mygoui.KeyBackquote:
		return "`"
	default:
		return ""
	}
}

type fixedShortcutSpec struct {
	name, mac, other string
}

var fixedAppShortcuts = []fixedShortcutSpec{
	{"Save", "Cmd+S", "Ctrl+S"},
	{"Duplicate", "Cmd+Shift+S", "Ctrl+Shift+S"},
	{"Save As", "Cmd+Alt+Shift+S", "Ctrl+Alt+Shift+S"},
	{"Undo", "Cmd+Z", "Ctrl+Z"},
	{"Redo", "Cmd+Shift+Z", "Ctrl+Shift+Z"},
	{"Cut", "Cmd+X", "Ctrl+X"},
	{"Copy", "Cmd+C", "Ctrl+C"},
	{"Paste", "Cmd+V", "Ctrl+V"},
	{"Select All", "Cmd+A", "Ctrl+A"},
	{"Quit", "Cmd+Q", "Ctrl+Q"},
	{"Close", "Cmd+W", "Ctrl+W"},
	{"Close All", "Cmd+Alt+W", "Ctrl+Alt+W"},
	{"New Document", "Cmd+N", "Ctrl+N"},
	{"New Tab", "Cmd+T", "Ctrl+T"},
	{"Open", "Cmd+O", "Ctrl+O"},
	{"Quick Switcher", "Cmd+P", "Ctrl+P"},
	{"Command Palette", "Cmd+/", "Ctrl+/"},
	{"Keyboard Shortcuts", "Cmd+Shift+/", "Ctrl+Shift+/"},
	{"Settings", "Cmd+,", "Ctrl+,"},
	{"Find", "Cmd+F", "Ctrl+F"},
	{"Find and Replace", "Cmd+Alt+F", "Ctrl+Alt+F"},
	{"Bold", "Cmd+B", "Ctrl+B"},
	{"Italic", "Cmd+I", "Ctrl+I"},
	{"Inline Code", "Cmd+`", "Ctrl+`"},
	{"Insert Link", "Cmd+K", "Ctrl+K"},
	{"Insert Image", "Cmd+Shift+K", "Ctrl+Shift+K"},
	{"Insert Table of Contents", "Cmd+Shift+T", "Ctrl+Shift+T"},
	{"Quick Export PDF", "Cmd+E", "Ctrl+E"},
	{"Export", "Cmd+Shift+E", "Ctrl+Shift+E"},
	{"AI Quick Actions", "Cmd+J", "Ctrl+J"},
	{"Toggle Snippets", "Cmd+Alt+S", "Ctrl+Alt+S"},
	{"Toggle Preview", "Cmd+\\", "Ctrl+\\"},
	{"Toggle PDF Preview", "Cmd+Shift+P", "Ctrl+Shift+P"},
	{"Toggle Syntax Highlighting", "Cmd+Shift+H", "Ctrl+Shift+H"},
	{"Fold Selection", "Cmd+.", "Ctrl+."},
	{"Hide Others", "Cmd+Alt+H", ""},
	{"Hide Window", "Cmd+H", ""},
	{"Minimize", "Cmd+M", ""},
}

func isValidCustomKeybindingForOS(spec string, darwin bool) bool {
	mods, key, ok := parseKeybindingForOS(spec, darwin)
	if !ok || key == mygoui.KeyUnknown {
		return false
	}
	return mods&(mygoui.Super|mygoui.Ctrl|mygoui.Alt) != 0
}

func (prefs *workspacePreferences) keybindingFor(id string) string {
	return prefs.keybindingForOS(id, runtime.GOOS == "darwin")
}

func (prefs *workspacePreferences) keybindingForOS(id string, darwin bool) string {
	if prefs != nil && prefs.Keybindings != nil {
		if custom := strings.TrimSpace(prefs.Keybindings[id]); custom != "" {
			if isValidCustomKeybindingForOS(custom, darwin) {
				return custom
			}
		}
	}
	if spec, ok := findKeybindingSpec(id); ok {
		return spec.defaultSpecForOS(darwin)
	}
	return ""
}

func (prefs *workspacePreferences) keybindingConflict(id, candidate string) string {
	return prefs.keybindingConflictForOS(id, candidate, runtime.GOOS == "darwin")
}

func (prefs *workspacePreferences) keybindingConflictForOS(id, candidate string, darwin bool) string {
	if !isValidCustomKeybindingForOS(candidate, darwin) {
		return ""
	}
	candMods, candKey, ok := parseKeybindingForOS(candidate, darwin)
	if !ok {
		return ""
	}
	for _, spec := range appKeybindingSpecs {
		if spec.ID == id {
			continue
		}
		mods, key, valid := parseKeybindingForOS(prefs.keybindingForOS(spec.ID, darwin), darwin)
		if valid && mods == candMods && key == candKey {
			return spec.ID
		}
	}
	for _, fixed := range fixedAppShortcuts {
		fixedSpec := fixed.other
		if darwin {
			fixedSpec = fixed.mac
		}
		if fixedSpec == "" {
			continue
		}
		mods, key, valid := parseKeybindingForOS(fixedSpec, darwin)
		if valid && mods == candMods && key == candKey {
			return "fixed:" + fixed.name
		}
	}
	return ""
}

func (prefs *workspacePreferences) menuAcceleratorFor(id string) string {
	return prefs.menuAcceleratorForOS(id, runtime.GOOS == "darwin")
}

func (prefs *workspacePreferences) menuAcceleratorForOS(id string, darwin bool) string {
	mods, key, ok := parseKeybindingForOS(prefs.keybindingForOS(id, darwin), darwin)
	if !ok {
		return ""
	}
	var parts []string
	if mods&mygoui.Super != 0 {
		if darwin {
			parts = append(parts, "Cmd")
		} else {
			parts = append(parts, "Super")
		}
	}
	if mods&mygoui.Ctrl != 0 {
		parts = append(parts, "Ctrl")
	}
	if mods&mygoui.Alt != 0 {
		parts = append(parts, "Alt")
	}
	if mods&mygoui.Shift != 0 {
		parts = append(parts, "Shift")
	}
	name := keyDisplayName(key, false)
	if key == mygoui.KeyEqual {
		name = "Equal"
	} else if key == mygoui.KeyMinus {
		name = "Minus"
	}
	if name == "" {
		return ""
	}
	parts = append(parts, name)
	return strings.Join(parts, "+")
}

func (app *workspaceWindow) keybindingDisplay(id string) string {
	return formatKeybindingDisplay(app.preferences.keybindingFor(id))
}

func (app *workspaceWindow) registerCustomWindowShortcut(c *mygoui.Context, id string, action func()) {
	if action == nil {
		return
	}
	mods, key, ok := parseKeybinding(app.preferences.keybindingFor(id))
	if !ok {
		return
	}
	c.OnWindowShortcut(mods, key, action)
}

func (app *workspaceWindow) applyMenuKeybinding(item *mygoui.MenuItem, id string) *mygoui.MenuItem {
	if mods, key, ok := parseKeybinding(app.preferences.keybindingFor(id)); ok {
		item.Shortcut(mods, key)
	}
	return item
}

func (app *workspaceWindow) matchesKeybindingEvent(id string, event mygoui.InputEvent) bool {
	if event.Kind != mygoui.InputKeyDown || event.Key == mygoui.KeyUnknown {
		return false
	}
	mods, key, ok := parseKeybinding(app.preferences.keybindingFor(id))
	return ok && event.Mods == mods && event.Key == key
}
