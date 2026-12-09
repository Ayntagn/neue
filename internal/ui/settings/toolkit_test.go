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
		locales.ToolkitBrowserShowBookmarksBar(),
		locales.ToolkitBrowserShowBookmarksBarDesc(),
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

	// Toggle Show bookmarks bar off and back on.
	bmSw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitBrowserShowBookmarksBar())
	if !ok {
		t.Fatal("missing Show bookmarks bar switch")
	}
	tester.ClickAt(bmSw.Bounds.X+bmSw.Bounds.W/2, bmSw.Bounds.Y+bmSw.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Browser.ShowBookmarksBar {
		t.Fatal("expected ShowBookmarksBar = false after toggle")
	}
	tester.ClickAt(bmSw.Bounds.X+bmSw.Bounds.W/2, bmSw.Bounds.Y+bmSw.Bounds.H/2)
	tester.Frame()
	if !product.Toolkit.Browser.ShowBookmarksBar {
		t.Fatal("expected ShowBookmarksBar = true after second toggle")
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
	state.CLIPath = "/usr/local/bin/neue"
	state.IPCRunning = true
	tester.Frame()
	for _, want := range []string{
		locales.ToolkitCLIInstalled(),
		locales.ToolkitCLIPath("/usr/local/bin/neue"),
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
		{"bookmarks", appsettings.Toolkit.Key() + "/" + toolkitBrowserKey},
		{"login", appsettings.Toolkit.Key() + "/" + toolkitBrowserKey},
		{"cookie", appsettings.Toolkit.Key() + "/" + toolkitBrowserKey},
		{"Accounts", appsettings.Toolkit.Key() + "/" + toolkitBrowserKey},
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

func TestToolkitBrowserAccountsAndSessions(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()

	var (
		refreshed  int
		signedIn   []string
		signedOut  []string
		clearCount int
	)
	state.OnRefreshBrowserSites = func() { refreshed++ }
	state.OnSignInBrowserSite = func(rawURL string) { signedIn = append(signedIn, rawURL) }
	state.OnSignOutBrowserSite = func(domain string) { signedOut = append(signedOut, domain) }
	state.OnBrowserClearData = func() { clearCount++ }
	state.Apply = func(change appsettings.Change) {
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+toolkitBrowserKey, 680, 2200)
	tester.Frame()

	for _, want := range []string{
		locales.ToolkitBrowserAccountsTitle(),
		locales.ToolkitBrowserRememberLogins(),
		locales.ToolkitBrowserRememberLoginsDesc(),
		locales.ToolkitBrowserShareCookies(),
		locales.ToolkitBrowserShareCookiesDesc(),
		locales.ToolkitBrowserSignedInSites(),
		locales.ToolkitBrowserNoSites(),
		locales.ToolkitBrowserAccountsPrivacyNote(),
		locales.ToolkitBrowserClearData(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in browser accounts section: %#v", want, tester.Texts())
		}
	}

	// Toggle RememberLogins off -> disables ShareCookiesWithLite switch.
	rememberSw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitBrowserRememberLogins())
	if !ok {
		t.Fatal("missing Remember site logins switch")
	}
	tester.ClickAt(rememberSw.Bounds.X+rememberSw.Bounds.W/2, rememberSw.Bounds.Y+rememberSw.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Browser.RememberLogins {
		t.Fatal("expected RememberLogins = false")
	}

	shareSw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ToolkitBrowserShareCookies())
	if !ok {
		t.Fatal("missing Reuse logins in Lite Reader switch")
	}
	// Clicking while disabled must not mutate ShareCookiesWithLite.
	tester.ClickAt(shareSw.Bounds.X+shareSw.Bounds.W/2, shareSw.Bounds.Y+shareSw.Bounds.H/2)
	tester.Frame()
	if !product.Toolkit.Browser.ShareCookiesWithLite {
		t.Fatal("expected ShareCookiesWithLite to stay true while disabled")
	}

	// Turn RememberLogins back on -> ShareCookiesWithLite becomes interactive.
	tester.ClickAt(rememberSw.Bounds.X+rememberSw.Bounds.W/2, rememberSw.Bounds.Y+rememberSw.Bounds.H/2)
	tester.Frame()
	if !product.Toolkit.Browser.RememberLogins {
		t.Fatal("expected RememberLogins = true")
	}
	shareSw, _ = tester.AccessByRole(ui.RoleSwitch, locales.ToolkitBrowserShareCookies())
	tester.ClickAt(shareSw.Bounds.X+shareSw.Bounds.W/2, shareSw.Bounds.Y+shareSw.Bounds.H/2)
	tester.Frame()
	if product.Toolkit.Browser.ShareCookiesWithLite {
		t.Fatal("expected ShareCookiesWithLite = false after toggling when enabled")
	}

	// Quick Sign-In input normalizes bare domain to https:// and clears buffer.
	signInInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ToolkitBrowserSignInPlaceholder())
	if !ok {
		t.Fatal("missing Quick Sign-In text field")
	}
	tester.ClickAt(signInInput.Bounds.X+signInInput.Bounds.W/2, signInInput.Bounds.Y+signInInput.Bounds.H/2)
	tester.Frame()
	tester.Type("github.com")
	tester.Frame()

	signInBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserSignIn())
	if !ok {
		t.Fatal("missing Quick Sign-In button")
	}
	tester.ClickAt(signInBtn.Bounds.X+signInBtn.Bounds.W/2, signInBtn.Bounds.Y+signInBtn.Bounds.H/2)
	tester.Frame()
	if len(signedIn) != 1 || signedIn[0] != "https://github.com" {
		t.Fatalf("signedIn = %#v, want [https://github.com]", signedIn)
	}
	if state.toolkit.signInBuf != "" {
		t.Fatalf("signInBuf = %q, want cleared after submit", state.toolkit.signInBuf)
	}

	// Refresh icon button fires OnRefreshBrowserSites.
	refreshBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserRefreshSites())
	if !ok {
		t.Fatal("missing Refresh sites icon button")
	}
	tester.ClickAt(refreshBtn.Bounds.X+refreshBtn.Bounds.W/2, refreshBtn.Bounds.Y+refreshBtn.Bounds.H/2)
	tester.Frame()
	if refreshed != 1 {
		t.Fatalf("refreshed = %d, want 1", refreshed)
	}

	// Populate signed-in sites and other site data.
	state.BrowserSites = []BrowserSiteEntry{
		{Domain: "github.com", HasSessionCookie: true, CookieCount: 4},
		{Domain: "cdn.example.org", HasSessionCookie: false, CookieCount: 2},
	}
	tester.Frame()

	if tester.HasText(locales.ToolkitBrowserNoSites()) {
		t.Fatal("No signed-in sites placeholder should be hidden when primary sites exist")
	}
	for _, want := range []string{
		"github.com",
		locales.ToolkitBrowserSignedInBadge(),
		locales.ToolkitBrowserOtherSiteData(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q with populated sites: %#v", want, tester.Texts())
		}
	}
	if tester.HasText("cdn.example.org") {
		t.Fatal("other site data should be collapsed by default")
	}

	// Click per-site Sign out button on github.com.
	signOutBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserSignOut())
	if !ok {
		t.Fatal("missing Sign out button for github.com")
	}
	tester.ClickAt(signOutBtn.Bounds.X+signOutBtn.Bounds.W/2, signOutBtn.Bounds.Y+signOutBtn.Bounds.H/2)
	tester.Frame()
	if len(signedOut) != 1 || signedOut[0] != "github.com" {
		t.Fatalf("signedOut = %#v, want [github.com]", signedOut)
	}

	// Expand Other site data disclosure to reveal cdn.example.org.
	otherToggle, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserOtherSiteData())
	if !ok {
		t.Fatal("missing Other site data toggle")
	}
	tester.ClickAt(otherToggle.Bounds.X+otherToggle.Bounds.W/2, otherToggle.Bounds.Y+otherToggle.Bounds.H/2)
	tester.Frame()
	if !tester.HasText("cdn.example.org") {
		t.Fatalf("expected cdn.example.org after expanding Other site data: %#v", tester.Texts())
	}

	// Clear browsing data button remains intact at the bottom of the section.
	clearBtn, ok := tester.AccessByRole(ui.RoleButton, locales.ToolkitBrowserClearData())
	if !ok {
		t.Fatal("missing Clear browsing data button")
	}
	tester.ClickAt(clearBtn.Bounds.X+clearBtn.Bounds.W/2, clearBtn.Bounds.Y+clearBtn.Bounds.H/2)
	if clearCount != 1 {
		t.Fatalf("clearCount = %d, want 1", clearCount)
	}
}
