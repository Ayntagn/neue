package settings

import (
	"slices"
	"testing"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestEditorCodeBlocksLineNumbersAndToolkitPointer(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()
	var changes []appsettings.Change
	state.Apply = func(change appsettings.Change) {
		changes = append(changes, change)
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Editor.Key()+"/"+codeBlocksKey, 640, 600)
	tester.Frame()
	for _, want := range []string{
		locales.SettingCodeBlocks(),
		locales.SettingCodeBlocksDescription(),
		locales.SettingCodeLineNumbers(),
		locales.SettingCodeLineNumbersDescription(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in %#v", want, tester.Texts())
		}
	}

	sw, ok := tester.AccessByRole(ui.RoleSwitch, locales.SettingCodeLineNumbers())
	if !ok {
		t.Fatal("missing Show line numbers switch")
	}
	tester.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tester.Frame()
	if !product.CodeLineNumbers {
		t.Fatal("expected CodeLineNumbers to become true")
	}
	if len(changes) != 1 || changes[0].Kind != appsettings.ChangeCodeLineNumbers || !changes[0].Value {
		t.Fatalf("changes = %+v", changes)
	}

	// External IDE pointer card in Editor routes to Toolkit category.
	var openedCategory string
	state.OpenCategory = func(key string) { openedCategory = key }
	pointerTester := renderSection(state, appsettings.Editor.Key()+"/"+externalIDEPointerKey, 640, 400)
	pointerTester.Frame()
	for _, want := range []string{
		locales.ExternalIDESection(),
		locales.SettingExternalIDEMoved(),
		locales.SettingOpenToolkit(),
	} {
		if !pointerTester.HasText(want) {
			t.Fatalf("missing %q in pointer card: %#v", want, pointerTester.Texts())
		}
	}
	if err := pointerTester.Click(locales.SettingOpenToolkit()); err != nil {
		t.Fatal(err)
	}
	if openedCategory != appsettings.Toolkit.Key() {
		t.Fatalf("openedCategory = %q, want %q", openedCategory, appsettings.Toolkit.Key())
	}
}

func TestToolkitTerminalSectionControls(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()
	state.Apply = func(change appsettings.Change) {
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+toolkitTerminalKey, 680, 1400)
	tester.Frame()

	for _, want := range []string{
		locales.ToolkitTerminalSection(),
		locales.ToolkitTerminalEnabled(),
		locales.ToolkitTerminalShell(),
		locales.ToolkitTerminalLoginShell(),
		locales.ToolkitTerminalStartDir(),
		locales.ToolkitTerminalStartNote(),
		locales.ToolkitTerminalStartVault(),
		locales.ToolkitTerminalStartHome(),
		locales.ToolkitTerminalFontSize(),
		locales.ToolkitTerminalScrollback(),
		"1k", "3k", "5k", "10k",
		locales.ToolkitTerminalCursorStyle(),
		locales.ToolkitTerminalCursorBar(),
		locales.ToolkitTerminalCursorBlock(),
		locales.ToolkitTerminalCursorUnderline(),
		locales.ToolkitTerminalOptionAsMeta(),
		locales.ToolkitTerminalConfirmClose(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in terminal section: %#v", want, tester.Texts())
		}
	}

	// Toggle integrated terminal enabled off.
	sw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitTerminalEnabled())
	if !ok {
		t.Fatal("missing Enable integrated terminal switch")
	}
	tester.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Terminal.Enabled {
		t.Fatal("expected terminal Enabled = false")
	}

	// Edit shell path.
	shellInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ToolkitTerminalShell())
	if !ok {
		t.Fatal("missing Shell text input")
	}
	tester.ClickAt(shellInput.Bounds.X+shellInput.Bounds.W/2, shellInput.Bounds.Y+shellInput.Bounds.H/2)
	tester.Frame()
	tester.Type("/bin/zsh")
	tester.Frame()
	if product.Toolkit.Terminal.Shell != "/bin/zsh" {
		t.Fatalf("shell = %q, want /bin/zsh", product.Toolkit.Terminal.Shell)
	}

	// Pick start dir = Vault root.
	if err := tester.Click(locales.ToolkitTerminalStartVault()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Terminal.StartDir != appsettings.TerminalStartDirVault {
		t.Fatalf("startDir = %q, want vault", product.Toolkit.Terminal.StartDir)
	}

	// Increase font size.
	incBtn, ok := tester.AccessByRole(ui.RoleButton, locales.Increase(locales.ToolkitTerminalFontSize()))
	if !ok {
		t.Fatal("missing terminal font size increase button")
	}
	tester.ClickAt(incBtn.Bounds.X+incBtn.Bounds.W/2, incBtn.Bounds.Y+incBtn.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Terminal.FontSize != appsettings.DefaultTerminalFontSize+1 {
		t.Fatalf("fontSize = %d, want %d", product.Toolkit.Terminal.FontSize, appsettings.DefaultTerminalFontSize+1)
	}

	// Pick scrollback = 10k.
	if err := tester.Click("10k"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Terminal.Scrollback != 10000 {
		t.Fatalf("scrollback = %d, want 10000", product.Toolkit.Terminal.Scrollback)
	}

	// Pick cursor style = Block.
	if err := tester.Click(locales.ToolkitTerminalCursorBlock()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Terminal.CursorStyle != appsettings.TerminalCursorBlock {
		t.Fatalf("cursorStyle = %q, want block", product.Toolkit.Terminal.CursorStyle)
	}

	// Toggle Option as Meta on.
	metaSw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitTerminalOptionAsMeta())
	if !ok {
		t.Fatal("missing Option as Meta switch")
	}
	tester.ClickAt(metaSw.Bounds.X+metaSw.Bounds.W/2, metaSw.Bounds.Y+metaSw.Bounds.H/2)
	tester.Frame()
	if !product.Toolkit.Terminal.OptionAsMeta {
		t.Fatal("expected OptionAsMeta = true")
	}

	// Toggle Confirm close off.
	confirmSw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitTerminalConfirmClose())
	if !ok {
		t.Fatal("missing Confirm close switch")
	}
	tester.ClickAt(confirmSw.Bounds.X+confirmSw.Bounds.W/2, confirmSw.Bounds.Y+confirmSw.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Terminal.ConfirmClose {
		t.Fatal("expected ConfirmClose = false")
	}
}

func TestToolkitBrowserSectionControlsAndCustomSearch(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()
	cleared := false
	state.OnBrowserClearData = func() { cleared = true }
	state.Apply = func(change appsettings.Change) {
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+toolkitBrowserKey, 680, 1800)
	tester.Frame()

	for _, want := range []string{
		locales.ToolkitBrowserSection(),
		locales.ToolkitBrowserEnabled(),
		locales.ToolkitBrowserNoteLinkTarget(),
		locales.ToolkitBrowserTargetLite(),
		locales.ToolkitBrowserTargetSystem(),
		locales.ToolkitBrowserWebEscalation(),
		locales.ToolkitBrowserEscalateWebKit(),
		locales.ToolkitBrowserEscalateAsk(),
		locales.ToolkitBrowserSuggestWebJS(),
		locales.ToolkitBrowserPreferMarkdown(),
		locales.ToolkitBrowserImages(),
		locales.ToolkitBrowserImagesAuto(),
		locales.ToolkitBrowserImagesClick(),
		locales.ToolkitBrowserImagesOff(),
		locales.ToolkitBrowserIdleUnload(),
		locales.ToolkitBrowserIdleMinutes("2"),
		locales.ToolkitBrowserIdleMinutes("5"),
		locales.ToolkitBrowserIdleMinutes("15"),
		locales.ToolkitBrowserSearchEngine(),
		locales.ToolkitBrowserSearchDDG(),
		locales.ToolkitBrowserSearchKagi(),
		locales.ToolkitBrowserSearchBing(),
		locales.ToolkitBrowserSearchCustom(),
		locales.ToolkitBrowserClipFolder(),
		locales.ToolkitBrowserClearData(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in browser section: %#v", want, tester.Texts())
		}
	}

	// Custom search URL field must be hidden until Custom search engine is chosen.
	if _, ok := tester.AccessByRole(ui.RoleTextField, locales.ToolkitBrowserCustomSearchURL()); ok {
		t.Fatal("custom search URL input should be hidden while DuckDuckGo is selected")
	}

	// Switch search engine to Custom and enter a template URL.
	if err := tester.Click(locales.ToolkitBrowserSearchCustom()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Browser.SearchEngine != appsettings.BrowserSearchCustom {
		t.Fatalf("searchEngine = %q, want custom", product.Toolkit.Browser.SearchEngine)
	}

	customInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ToolkitBrowserCustomSearchURL())
	if !ok {
		t.Fatal("custom search URL input should appear when Custom is selected")
	}
	tester.ClickAt(customInput.Bounds.X+customInput.Bounds.W/2, customInput.Bounds.Y+customInput.Bounds.H/2)
	tester.Frame()
	tester.Type("https://kagi.com/search?q=%s")
	tester.Frame()
	if product.Toolkit.Browser.CustomSearchURL != "https://kagi.com/search?q=%s" {
		t.Fatalf("customSearchURL = %q", product.Toolkit.Browser.CustomSearchURL)
	}

	// Change Images mode to On click.
	if err := tester.Click(locales.ToolkitBrowserImagesClick()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Browser.Images != appsettings.BrowserImagesClick {
		t.Fatalf("images = %q, want click", product.Toolkit.Browser.Images)
	}

	// Change Idle unload to 15 min.
	if err := tester.Click(locales.ToolkitBrowserIdleMinutes("15")); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if product.Toolkit.Browser.IdleUnloadMinutes != 15 {
		t.Fatalf("idleUnload = %d, want 15", product.Toolkit.Browser.IdleUnloadMinutes)
	}

	// Change Clip folder.
	clipInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ToolkitBrowserClipFolder())
	if !ok {
		t.Fatal("missing Clip folder input")
	}
	tester.ClickAt(clipInput.Bounds.X+clipInput.Bounds.W/2, clipInput.Bounds.Y+clipInput.Bounds.H/2)
	tester.Frame()
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("WebClips")
	tester.Frame()
	if product.Toolkit.Browser.ClipFolder != "WebClips" {
		t.Fatalf("clipFolder = %q, want WebClips", product.Toolkit.Browser.ClipFolder)
	}

	// Click Clear browsing data.
	clearBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserClearData())
	if !ok {
		t.Fatal("missing Clear browsing data button")
	}
	tester.ClickAt(clearBtn.Bounds.X+clearBtn.Bounds.W/2, clearBtn.Bounds.Y+clearBtn.Bounds.H/2)
	if !cleared {
		t.Fatal("expected OnBrowserClearData callback to fire")
	}
}

func TestToolkitCLISectionStatesAndCallbacks(t *testing.T) {
	state := New()
	state.Animate = false
	state.Data = appsettings.DefaultState().Data()

	var installed, uninstalled, copied bool
	state.OnCLIInstall = func() { installed = true }
	state.OnCLIUninstall = func() { uninstalled = true }
	state.OnCLICopyGuide = func() { copied = true }

	// Case 1: Not installed, IPC stopped.
	state.CLIInstalled = false
	state.IPCRunning = false
	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+toolkitCLIKey, 640, 800)
	tester.Frame()
	for _, want := range []string{
		locales.ToolkitCLISection(),
		locales.ToolkitCLIStatus(),
		locales.ToolkitCLINotInstalled(),
		locales.ToolkitCLIInstall(),
		locales.ToolkitIPCStatus(),
		locales.ToolkitIPCStopped(),
		locales.ToolkitCLICopyAgentGuide(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in CLI section (uninstalled): %#v", want, tester.Texts())
		}
	}
	if err := tester.Click(locales.ToolkitCLIInstall()); err != nil {
		t.Fatal(err)
	}
	if !installed {
		t.Fatal("expected OnCLIInstall callback")
	}
	copyBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitCLICopyAgentGuide())
	if !ok {
		t.Fatal("missing Copy agent guide button")
	}
	tester.ClickAt(copyBtn.Bounds.X+copyBtn.Bounds.W/2, copyBtn.Bounds.Y+copyBtn.Bounds.H/2)
	if !copied {
		t.Fatal("expected OnCLICopyGuide callback")
	}

	// Case 2: Installed with path, IPC running.
	state.CLIInstalled = true
	state.CLIPath = "/usr/local/bin/object-n-a"
	state.IPCRunning = true
	tester.Frame()
	for _, want := range []string{
		locales.ToolkitCLIInstalled(),
		locales.ToolkitCLIPath("/usr/local/bin/object-n-a"),
		locales.ToolkitCLIUninstall(),
		locales.ToolkitIPCRunning(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in CLI section (installed): %#v", want, tester.Texts())
		}
	}
	if err := tester.Click(locales.ToolkitCLIUninstall()); err != nil {
		t.Fatal(err)
	}
	if !uninstalled {
		t.Fatal("expected OnCLIUninstall callback")
	}
}

func TestRound5SectionsSearchDiscovery(t *testing.T) {
	state := New()
	state.Data = appsettings.DefaultState().Data()

	idsFor := func(q string) []string {
		var ids []string
		for _, sec := range state.Sections(q) {
			ids = append(ids, sec.ID())
		}
		return ids
	}

	cases := []struct {
		query  string
		wantID string
	}{
		{"Show line numbers", appsettings.Editor.Key() + "/" + codeBlocksKey},
		{"Scrollback", appsettings.Toolkit.Key() + "/" + toolkitTerminalKey},
		{"DuckDuckGo", appsettings.Toolkit.Key() + "/" + toolkitBrowserKey},
		{"IPC socket", appsettings.Toolkit.Key() + "/" + toolkitCLIKey},
		{"Cursor", appsettings.Toolkit.Key() + "/" + externalIDEKey},
		{"Toolkit", appsettings.Toolkit.Key() + "/" + toolkitTerminalKey},
	}
	for _, tc := range cases {
		if ids := idsFor(tc.query); !slices.Contains(ids, tc.wantID) {
			t.Errorf("search %q returned %v, want %q", tc.query, ids, tc.wantID)
		}
	}
}
