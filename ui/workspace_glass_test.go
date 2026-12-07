package ui

import (
	"fmt"
	"testing"

	"cyberwriter/internal/core/quickswitcher"
	"cyberwriter/internal/core/workspace"
	"github.com/egoist/mygo/plugins/glass"
	mygoui "github.com/egoist/mygo/ui"
)

func TestGlassEnabledConditions(t *testing.T) {
	cases := []struct {
		name               string
		material           string
		highContrast       bool
		reduceTransparency bool
		wantEnabled        bool
		wantStyle          glass.Style
	}{
		{
			name:        "solid disables glass",
			material:    windowMaterialSolid,
			wantEnabled: false,
			wantStyle:   glass.Regular,
		},
		{
			name:        "frosted enables regular glass",
			material:    windowMaterialFrosted,
			wantEnabled: true,
			wantStyle:   glass.Regular,
		},
		{
			name:        "liquid glass enables regular glass",
			material:    windowMaterialLiquidGlass,
			wantEnabled: true,
			wantStyle:   glass.Regular,
		},
		{
			name:        "clear glass enables clear style",
			material:    windowMaterialClearGlass,
			wantEnabled: true,
			wantStyle:   glass.Clear,
		},
		{
			name:         "high contrast disables glass",
			material:     windowMaterialLiquidGlass,
			highContrast: true,
			wantEnabled:  false,
			wantStyle:    glass.Regular,
		},
		{
			name:               "reduce transparency disables glass",
			material:           windowMaterialClearGlass,
			reduceTransparency: true,
			wantEnabled:        false,
			wantStyle:          glass.Clear,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := &workspaceWindow{
				preferences: &workspacePreferences{WindowMaterial: tc.material},
			}
			var gotEnabled bool
			tester := mygoui.NewTester(func(c *mygoui.Context) {
				gotEnabled = app.glassEnabled(c)
				mygoui.Box(c).Fill()
			}, 320, 200)
			tester.SetPreferences(mygoui.Preferences{
				HighContrast:       tc.highContrast,
				ReduceTransparency: tc.reduceTransparency,
			})
			tester.Frame()
			if gotEnabled != tc.wantEnabled {
				t.Fatalf("glassEnabled = %t, want %t", gotEnabled, tc.wantEnabled)
			}
			if gotStyle := app.glassStyle(); gotStyle != tc.wantStyle {
				t.Fatalf("glassStyle = %v, want %v", gotStyle, tc.wantStyle)
			}
		})
	}
}

func TestGlassCommandPaletteSmoke(t *testing.T) {
	for _, tc := range []struct {
		name               string
		material           string
		blackout           bool
		highContrast       bool
		reduceTransparency bool
	}{
		{name: "liquid glass dark", material: windowMaterialLiquidGlass, blackout: true},
		{name: "clear glass light", material: windowMaterialClearGlass, blackout: false},
		{name: "solid fallback", material: windowMaterialSolid, blackout: true},
		{name: "high contrast fallback", material: windowMaterialLiquidGlass, highContrast: true},
		{name: "reduce transparency fallback", material: windowMaterialClearGlass, reduceTransparency: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &workspaceWindow{
				blackout:    tc.blackout,
				preferences: &workspacePreferences{WindowMaterial: tc.material},
				commandPalette: workspaceCommandPalette{
					open:    true,
					focus:   true,
					actions: map[commandPaletteKey]func(){},
				},
			}
			tester := mygoui.NewTester(func(c *mygoui.Context) {
				mygoui.Box(c).Fill().Children(func() {
					app.drawCommandPalette(c)
				})
			}, 900, 700)
			tester.SetDark(tc.blackout)
			tester.SetPreferences(mygoui.Preferences{
				HighContrast:       tc.highContrast,
				ReduceTransparency: tc.reduceTransparency,
			})
			tester.Frame()
			dialog, ok := tester.AccessByRole(mygoui.RoleDialog, "Command Palette")
			if !ok || dialog.Offscreen || dialog.Bounds.W <= 0 || dialog.Bounds.H <= 0 {
				t.Fatalf("Command Palette dialog missing or invalid bounds: %+v (ok=%t)", dialog, ok)
			}
			if img := tester.Image(); img == nil {
				t.Fatal("rendered image is nil")
			}
		})
	}
}

func TestGlassQuickSwitcherSmoke(t *testing.T) {
	files := []quickswitcher.File{
		{Name: "Alpha.md", Path: "Alpha.md"},
		{Name: "Beta.md", Path: "Notes/Beta.md", Folder: "Notes"},
		{Name: "Gamma.md", Path: "Notes/Gamma.md", Folder: "Notes"},
	}
	for _, material := range []string{windowMaterialLiquidGlass, windowMaterialClearGlass, windowMaterialSolid} {
		t.Run(material, func(t *testing.T) {
			app := &workspaceWindow{
				blackout:    true,
				preferences: &workspacePreferences{WindowMaterial: material},
				quickSwitcher: workspaceQuickSwitcher{
					open:    true,
					focus:   true,
					files:   files,
					results: files,
				},
			}
			tester := mygoui.NewTester(func(c *mygoui.Context) {
				mygoui.Box(c).Fill().Children(func() {
					app.drawQuickSwitcher(c)
				})
			}, 900, 700)
			tester.SetDark(true)
			tester.Frame()
			dialog, ok := tester.AccessByRole(mygoui.RoleDialog, "Quick Switcher")
			if !ok || dialog.Offscreen || dialog.Bounds.W <= 0 || dialog.Bounds.H <= 0 {
				t.Fatalf("Quick Switcher dialog missing or invalid bounds: %+v (ok=%t)", dialog, ok)
			}
			if !tester.HasText("Alpha.md") {
				t.Fatal("Quick Switcher did not render file list")
			}
			if img := tester.Image(); img == nil {
				t.Fatal("rendered image is nil")
			}
		})
	}
}

func TestGlassTabBarNormalAndCompact(t *testing.T) {
	cases := []struct {
		name       string
		compact    bool
		dark       bool
		material   string
		tabCount   int
		wantHeight float32
	}{
		{name: "normal liquid glass dark", compact: false, dark: true, material: windowMaterialLiquidGlass, tabCount: 3, wantHeight: tabBarHeight},
		{name: "normal liquid glass light", compact: false, dark: false, material: windowMaterialLiquidGlass, tabCount: 3, wantHeight: tabBarHeight},
		{name: "compact liquid glass dark", compact: true, dark: true, material: windowMaterialLiquidGlass, tabCount: 3, wantHeight: compactTabBarHeight},
		{name: "compact clear glass light overflowing", compact: true, dark: false, material: windowMaterialClearGlass, tabCount: 10, wantHeight: compactTabBarHeight},
		{name: "normal solid fallback", compact: false, dark: true, material: windowMaterialSolid, tabCount: 4, wantHeight: tabBarHeight},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tabs := make([]*workspaceTab, tc.tabCount)
			for i := range tabs {
				tabs[i] = &workspaceTab{
					document: workspace.Document{Path: fmt.Sprintf("Note-%d.md", i+1)},
				}
			}
			app := &workspaceWindow{
				blackout:     tc.dark,
				tabs:         tabs,
				workspaceTab: tabs[0],
				preferences: &workspacePreferences{
					WindowMaterial: tc.material,
					CompactTabBar:  tc.compact,
				},
			}
			tester := mygoui.NewTester(func(c *mygoui.Context) {
				mygoui.Column(c).Fill().Children(func() {
					app.tabBar(c)
				})
			}, 640, 120)
			tester.SetDark(tc.dark)
			tester.Frame()

			bar, ok := tester.AccessByRole(mygoui.RoleTabList, "tab bar")
			if !ok || bar.Offscreen || bar.Bounds.W <= 0 || bar.Bounds.H != tc.wantHeight {
				t.Fatalf("tab bar bounds = %+v (ok=%t), want H=%g", bar.Bounds, ok, tc.wantHeight)
			}
			if add, ok := tester.AccessByRole(mygoui.RoleButton, "new tab"); !ok || add.Bounds.W <= 0 || add.Bounds.H <= 0 {
				t.Fatalf("new tab button invalid: %+v (ok=%t)", add, ok)
			}
			if closeBtn, ok := tester.AccessByRole(mygoui.RoleButton, "Close tab"); !ok || closeBtn.Bounds.W <= 0 || closeBtn.Bounds.H <= 0 {
				t.Fatalf("Close tab button invalid: %+v (ok=%t)", closeBtn, ok)
			}
			if img := tester.Image(); img == nil {
				t.Fatal("rendered image is nil")
			}
		})
	}
}

func TestGlassScrollEdgeAndPillSmoke(t *testing.T) {
	app := &workspaceWindow{
		blackout:    true,
		preferences: &workspacePreferences{WindowMaterial: windowMaterialLiquidGlass},
	}
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		mygoui.Box(c).Fill().Children(func() {
			scroll := mygoui.Scroll(c.Key("test scroll")).Fill().Children(func() {
				mygoui.Column(c).FillWidth().Padding(24).Gap(8).Children(func() {
					for i := range 8 {
						pill := mygoui.ButtonBase(c.Key(i)).Size(120, 32).Label(fmt.Sprintf("Pill %d", i))
						app.applyFloatingGlassPill(c, pill, c.Theme().Surface, 10, i%2 == 0)
					}
				})
			})
			app.paintScrollEdge(c, scroll, c.Theme().Surface, false)
			app.glassScrollEdge(c, c.Theme().Surface, true)
		})
	}, 400, 300)
	tester.SetDark(true)
	tester.Frame()
	if pill, ok := tester.AccessByRole(mygoui.RoleButton, "Pill 0"); !ok || pill.Bounds.W != 120 || pill.Bounds.H != 32 {
		t.Fatalf("floating glass pill bounds = %+v (ok=%t)", pill.Bounds, ok)
	}
	if img := tester.Image(); img == nil {
		t.Fatal("rendered image is nil")
	}
}

func TestCommandPaletteAtRestNoFooterClippingAndLiveKeybindings(t *testing.T) {
	app := &workspaceWindow{
		blackout: true,
		preferences: &workspacePreferences{
			WindowMaterial: windowMaterialLiquidGlass,
			Keybindings: map[string]string{
				"toggle-sidebar": "Cmd+Shift+K",
			},
		},
		commandPalette: workspaceCommandPalette{
			open:    true,
			actions: map[commandPaletteKey]func(){},
		},
	}
	tester := mygoui.NewTester(func(c *mygoui.Context) {
		mygoui.Box(c).Fill().Children(func() {
			app.drawCommandPalette(c)
		})
	}, 900, 720)
	tester.SetDark(true)
	tester.Frame()

	results, ok := tester.AccessByRole(mygoui.RoleScroll, "Command results")
	if !ok || results.Bounds.H < 335 {
		t.Fatalf("Command results scroll bounds = %+v (ok=%t), want H >= 335", results.Bounds, ok)
	}
	boldLabel := "Bold, Strong emphasis, " + commandPaletteShortcut("⌘B")
	boldRow, ok := tester.AccessByRole(mygoui.RoleButton, boldLabel)
	if !ok || boldRow.Offscreen {
		t.Fatalf("Bold row missing or offscreen: %+v (ok=%t)", boldRow, ok)
	}
	if boldRow.Bounds.Y+boldRow.Bounds.H > results.Bounds.Y+results.Bounds.H {
		t.Fatalf("Bold row bottom (%g) clipped by results footer (%g)",
			boldRow.Bounds.Y+boldRow.Bounds.H, results.Bounds.Y+results.Bounds.H)
	}

	// Verify live rebinding appears in Command Palette for Toggle Vault Sidebar.
	app.commandPalette.query = "Toggle Vault Sidebar"
	tester.Frame()
	wantShortcut := formatKeybindingDisplay("Cmd+Shift+K")
	if !tester.HasText(wantShortcut) {
		t.Fatalf("Command Palette did not display rebound shortcut %q; texts=%v", wantShortcut, tester.Texts())
	}
}
