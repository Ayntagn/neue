package settings

import (
	"slices"
	"testing"
	"time"

	"github.com/caelyreth/incipit/internal/app/idebridge"
	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func TestExternalIDESectionPresetsAndReturnFocus(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()
	state.externalIDE.detectFn = func(preset, customCmd string) (string, string, string, bool) {
		if preset == idebridge.PresetCursor {
			return "/usr/local/bin/cursor", "cursor --wait {file}", "Cursor", true
		}
		return "/usr/local/bin/code", "code --wait {file}", "VS Code", true
	}
	var changes []appsettings.Change
	state.Apply = func(change appsettings.Change) {
		changes = append(changes, change)
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+externalIDEKey, 640, 900)
	tester.Frame()

	for _, want := range []string{
		locales.ExternalIDESection(),
		locales.ExternalIDEApp(),
		locales.ExternalIDECommand(),
		locales.ExternalIDEReturnFocus(),
		locales.ExternalIDEShortcutHint(),
		locales.ExternalIDEFoundAt("/usr/local/bin/code"),
		"VS Code", "Cursor", "Zed", "Windsurf", locales.ColorPresetCustom(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in %#v", want, tester.Texts())
		}
	}

	// Switch preset to Cursor.
	if err := tester.Click("Cursor"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(changes) != 1 || changes[0].Kind != appsettings.ChangeExternalIDE ||
		changes[0].ExternalIDE.Kind != appsettings.SetExternalIDEPreset ||
		changes[0].ExternalIDE.Preset != appsettings.ExternalIDEPresetCursor {
		t.Fatalf("preset change = %+v", changes)
	}
	if !tester.HasText(locales.ExternalIDEFoundAt("/usr/local/bin/cursor")) {
		t.Fatalf("expected updated detected path for Cursor in %#v", tester.Texts())
	}

	// Toggle Return focus switch off.
	sw, ok := tester.AccessByRole(ui.RoleSwitch, locales.ExternalIDEReturnFocus())
	if !ok {
		t.Fatal("missing Return focus switch")
	}
	tester.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	tester.Frame()
	if len(changes) != 2 || changes[1].ExternalIDE.Kind != appsettings.SetExternalIDEReturnFocus || changes[1].ExternalIDE.ReturnFocus {
		t.Fatalf("return focus change = %+v", changes)
	}
}

func TestExternalIDECommandDetectionCaching(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	state.externalIDE.nowFn = func() time.Time { return now }

	detectCalls := 0
	state.externalIDE.detectFn = func(preset, customCmd string) (string, string, string, bool) {
		detectCalls++
		if preset == idebridge.PresetZed {
			return "", "zed --wait {file}", "Zed", false
		}
		return "/opt/homebrew/bin/code", "code --wait {file}", "VS Code", true
	}
	state.Apply = func(change appsettings.Change) {
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+externalIDEKey, 640, 900)
	for range 15 {
		tester.Frame()
	}
	if detectCalls != 1 {
		t.Fatalf("detectCalls = %d after 15 frames, want 1 (must cache detection)", detectCalls)
	}

	// Advancing within TTL must keep cache hit.
	now = now.Add(externalIDEDetectTTL - time.Second)
	for range 5 {
		tester.Frame()
	}
	if detectCalls != 1 {
		t.Fatalf("detectCalls = %d within TTL, want 1", detectCalls)
	}

	// Advancing past TTL refreshes detection.
	now = now.Add(2 * time.Second)
	tester.Frame()
	if detectCalls != 2 {
		t.Fatalf("detectCalls = %d after TTL expiry, want 2", detectCalls)
	}

	// Switching preset invalidates cache immediately and shows Not Found state.
	if err := tester.Click("Zed"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if detectCalls != 3 {
		t.Fatalf("detectCalls = %d after preset switch, want 3", detectCalls)
	}
	if !tester.HasText(locales.ExternalIDENotFound()) {
		t.Fatalf("expected not-found status for Zed in %#v", tester.Texts())
	}
}

func TestExternalIDECustomCommandEditing(t *testing.T) {
	product := appsettings.DefaultState()
	state := New()
	state.Animate = false
	state.Data = product.Data()
	state.externalIDE.detectFn = func(preset, customCmd string) (string, string, string, bool) {
		if preset == idebridge.PresetCustom && customCmd == "nvim {file}" {
			return "/usr/local/bin/nvim", customCmd, "Custom", true
		}
		return "", customCmd, "Custom", false
	}
	var changes []appsettings.Change
	state.Apply = func(change appsettings.Change) {
		changes = append(changes, change)
		if _, err := product.Apply(change); err != nil {
			t.Fatalf("apply %+v: %v", change, err)
		}
		state.Data = product.Data()
	}

	tester := renderSection(state, appsettings.Toolkit.Key()+"/"+externalIDEKey, 640, 900)
	tester.Frame()

	cmdInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ExternalIDECommand())
	if !ok {
		t.Fatal("missing command text input")
	}
	tester.ClickAt(cmdInput.Bounds.X+cmdInput.Bounds.W/2, cmdInput.Bounds.Y+cmdInput.Bounds.H/2)
	tester.Frame()
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("nvim {file}")
	tester.Frame()

	if product.ExternalIDE.ExternalIDEPreset != appsettings.ExternalIDEPresetCustom {
		t.Fatalf("preset = %q, want custom", product.ExternalIDE.ExternalIDEPreset)
	}
	if product.ExternalIDE.ExternalIDECommand != "nvim {file}" {
		t.Fatalf("command = %q, want %q", product.ExternalIDE.ExternalIDECommand, "nvim {file}")
	}
	if !tester.HasText(locales.ExternalIDEFoundAt("/usr/local/bin/nvim")) {
		t.Fatalf("expected detected custom binary in %#v", tester.Texts())
	}
}

func TestNewSectionsSearchDiscovery(t *testing.T) {
	state := New()
	state.Data = appsettings.DefaultState().Data()

	idsFor := func(q string) []string {
		var ids []string
		for _, sec := range state.Sections(q) {
			ids = append(ids, sec.ID())
		}
		return ids
	}

	if ids := idsFor("Highlight"); !slices.Contains(ids, appsettings.Appearance.Key()+"/"+proseColorsKey) {
		t.Fatalf("search 'Highlight' missing prose-colors: %v", ids)
	}
	if ids := idsFor("Paragraph indent"); !slices.Contains(ids, appsettings.Appearance.Key()+"/"+environmentKey) {
		t.Fatalf("search 'Paragraph indent' missing environment: %v", ids)
	}
	if ids := idsFor("Cursor"); !slices.Contains(ids, appsettings.Toolkit.Key()+"/"+externalIDEKey) {
		t.Fatalf("search 'Cursor' missing external-ide in Toolkit: %v", ids)
	}
}
