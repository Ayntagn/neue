package settings

import (
	"fmt"
	"runtime"
	"strings"
	"testing"

	appsettings "github.com/caelyreth/incipit/internal/app/settings"
	"github.com/caelyreth/incipit/locales"
	"github.com/egoist/mygo/ui"
)

func selectAllMod() ui.Modifiers {
	if runtime.GOOS == "darwin" {
		return ui.Cmd
	}
	return ui.Ctrl
}

func renderSection(state *State, sectionID string, width, height int) *ui.Tester {
	return ui.NewTester(func(c *ui.Context) {
		c.SetTheme(state.Theme.MyGoTheme())
		semantic := state.Theme.Semantic()
		ui.Column(c).Fill().Background(semantic.Surface.Background).Padding(16).Children(func() {
			ui.Column(c).Width(float32(width) - 32).Children(func() {
				state.SectionView(c, semantic, sectionID, "")
			})
		})
	}, width, height)
}

func TestProseColorsPresetsAndReset(t *testing.T) {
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

	tester := renderSection(state, appsettings.Appearance.Key()+"/"+proseColorsKey, 640, 900)
	tester.Frame()

	for _, want := range []string{
		locales.ProseColorsSection(),
		locales.HighlightColor(),
		locales.InlineCodeColor(),
		locales.ColorPreviewSampleHighlight(),
		locales.ColorPreviewSampleCode(),
	} {
		if !tester.HasText(want) {
			t.Fatalf("missing %q in %#v", want, tester.Texts())
		}
	}
	if tester.HasText(locales.ColorResetDefault()) {
		t.Fatalf("reset button should be hidden when presets are default: %#v", tester.Texts())
	}

	// Click Butter highlight swatch.
	butter, ok := tester.AccessByRole(ui.RoleRadio, locales.ColorPresetButter())
	if !ok {
		t.Fatalf("missing Butter swatch radio")
	}
	tester.ClickAt(butter.Bounds.X+butter.Bounds.W/2, butter.Bounds.Y+butter.Bounds.H/2)
	tester.Frame()

	if len(changes) != 1 || changes[0].Appearance.Kind != appsettings.SetHighlightPreset || changes[0].Appearance.Preset != appsettings.HighlightPresetButter {
		t.Fatalf("highlight preset changes = %+v", changes)
	}
	if !tester.HasText(locales.ColorResetDefault()) {
		t.Fatalf("expected Reset button after changing highlight preset: %#v", tester.Texts())
	}

	// Click Reset to restore default highlight.
	if err := tester.Click(locales.ColorResetDefault()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(changes) != 2 || changes[1].Appearance.Kind != appsettings.ResetHighlight {
		t.Fatalf("reset highlight changes = %+v", changes)
	}
	if tester.HasText(locales.ColorResetDefault()) {
		t.Fatalf("reset button should hide after ResetHighlight")
	}

	// Click Clay inline code swatch.
	clay, ok := tester.AccessByRole(ui.RoleRadio, locales.ColorPresetClay())
	if !ok {
		t.Fatalf("missing Clay swatch radio")
	}
	tester.ClickAt(clay.Bounds.X+clay.Bounds.W/2, clay.Bounds.Y+clay.Bounds.H/2)
	tester.Frame()
	if len(changes) != 3 || changes[2].Appearance.Kind != appsettings.SetInlineCodePreset || changes[2].Appearance.Preset != appsettings.InlineCodePresetClay {
		t.Fatalf("inline code preset changes = %+v", changes)
	}
	if err := tester.Click(locales.ColorResetDefault()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(changes) != 4 || changes[3].Appearance.Kind != appsettings.ResetInlineCode {
		t.Fatalf("reset inline code changes = %+v", changes)
	}
}

func TestProseColorsCustomHexAndContrastWarning(t *testing.T) {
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

	tester := renderSection(state, appsettings.Appearance.Key()+"/"+proseColorsKey, 640, 1200)
	tester.Frame()

	// Select Custom highlight preset via first Custom swatch (in Highlight row).
	customSwatch, ok := tester.AccessByRole(ui.RoleRadio, locales.ColorPresetCustom())
	if !ok {
		t.Fatal("missing Custom swatch radio")
	}
	tester.ClickAt(customSwatch.Bounds.X+customSwatch.Bounds.W/2, customSwatch.Bounds.Y+customSwatch.Bounds.H/2)
	tester.Frame()

	if !tester.HasText(locales.ColorPreviewDark()) || !tester.HasText(locales.ColorPreviewLight()) ||
		!tester.HasText(locales.ColorFieldForeground()) || !tester.HasText(locales.ColorFieldBackground()) {
		t.Fatalf("custom highlight editor controls missing: %#v", tester.Texts())
	}

	// Focus Fg input and enter invalid hex: should NOT emit SetHighlightColors.
	fgInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ColorFieldForeground())
	if !ok {
		t.Fatal("missing Fg text input")
	}
	tester.ClickAt(fgInput.Bounds.X+fgInput.Bounds.W/2, fgInput.Bounds.Y+fgInput.Bounds.H/2)
	tester.Frame()
	beforeInvalid := len(changes)
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("#123")
	tester.Frame()
	if len(changes) != beforeInvalid {
		t.Fatalf("invalid hex should not emit change, got %+v", changes[beforeInvalid:])
	}

	// Enter a valid low-contrast hex (#444444 over dark default #59431A).
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("#444444")
	tester.Frame()

	if len(changes) != beforeInvalid+1 {
		t.Fatalf("expected 1 SetHighlightColors change, got %+v", changes[beforeInvalid:])
	}
	got := changes[len(changes)-1].Appearance
	if got.Kind != appsettings.SetHighlightColors || !got.Dark || got.Fg != "#444444" {
		t.Fatalf("SetHighlightColors = %+v, want Dark=true Fg=#444444", got)
	}

	ratio, ok := appsettings.ContrastRatio("#444444", "#59431A")
	if !ok || ratio >= appsettings.WCAGAAContrast {
		t.Fatalf("expected low contrast test pair, got ratio=%v ok=%v", ratio, ok)
	}
	wantWarn := locales.ColorLowContrast(fmt.Sprintf("%.1f", ratio))
	if !tester.HasText(wantWarn) {
		t.Fatalf("missing low contrast warning %q in %#v", wantWarn, tester.Texts())
	}

	// Transparent background (#FFFFFF00) with dark-page fg (#171716) in Dark mode must warn (1.0:1).
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("#171716")
	tester.Frame()
	bgInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ColorFieldBackground())
	if !ok {
		t.Fatal("missing Bg text input")
	}
	tester.ClickAt(bgInput.Bounds.X+bgInput.Bounds.W/2, bgInput.Bounds.Y+bgInput.Bounds.H/2)
	tester.Frame()
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("#FFFFFF00")
	tester.Frame()
	wantInvisibleWarn := locales.ColorLowContrast("1.0")
	if !tester.HasText(wantInvisibleWarn) {
		t.Fatalf("missing transparent-bg low contrast warning %q in %#v", wantInvisibleWarn, tester.Texts())
	}

	// Switch to Light polarity in the custom highlight editor and verify buffer updates.
	if err := tester.Click(locales.ColorPreviewLight()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if state.proseColors.hlEditDark {
		t.Fatal("expected hlEditDark to switch to false")
	}
	if !strings.HasPrefix(state.proseColors.hlFgBuf, "#") || state.proseColors.hlFgBuf == "#444444" {
		t.Fatalf("expected light Fg hex buffer, got %q", state.proseColors.hlFgBuf)
	}

	// Also verify Inline Code custom editor exposes Border field and emits SetInlineCodeColors.
	if _, err := product.Apply(appsettings.NewAppearanceChange(appsettings.AppearanceChange{
		Kind:   appsettings.SetInlineCodePreset,
		Preset: appsettings.InlineCodePresetCustom,
	})); err != nil {
		t.Fatal(err)
	}
	state.Data = product.Data()
	tester.Frame()

	borderInput, ok := tester.AccessByRole(ui.RoleTextField, locales.ColorFieldBorder())
	if !ok {
		t.Fatalf("missing inline code Border text input in %#v", tester.Texts())
	}
	tester.ClickAt(borderInput.Bounds.X+borderInput.Bounds.W/2, borderInput.Bounds.Y+borderInput.Bounds.H/2)
	tester.Frame()
	beforeBorder := len(changes)
	tester.Key(selectAllMod(), ui.KeyA)
	tester.Type("#556677")
	tester.Frame()
	if len(changes) != beforeBorder+1 {
		t.Fatalf("expected SetInlineCodeColors on Border edit, got %+v", changes[beforeBorder:])
	}
	icChange := changes[len(changes)-1].Appearance
	if icChange.Kind != appsettings.SetInlineCodeColors || icChange.Border != "#556677" {
		t.Fatalf("inline code border change = %+v", icChange)
	}
}

func TestProseColorsVaultThemeOverrideBadge(t *testing.T) {
	state := New()
	state.Animate = false
	state.Data = appsettings.DefaultState().Data()
	state.VaultThemeOverridePath = "/vault/.incipit-theme.json"
	opened := false
	state.OnOpenVaultThemeFile = func() { opened = true }

	tester := renderSection(state, appsettings.Appearance.Key()+"/"+proseColorsKey, 640, 900)
	tester.Frame()

	if !tester.HasText(locales.VaultThemeOverrideBadge()) || !tester.HasText(locales.VaultThemeEditFile()) {
		t.Fatalf("missing vault theme override badge/action in %#v", tester.Texts())
	}
	if err := tester.Click(locales.VaultThemeEditFile()); err != nil {
		t.Fatal(err)
	}
	if !opened {
		t.Fatal("OnOpenVaultThemeFile callback did not fire")
	}
}

func TestParagraphIndentControl(t *testing.T) {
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

	tester := renderSection(state, appsettings.Appearance.Key()+"/"+environmentKey, 640, 900)
	tester.Frame()

	if !tester.HasText(locales.ParagraphIndent()) || !tester.HasText(locales.ParagraphIndentOff()) || !tester.HasText(locales.ParagraphIndentTwoEm()) {
		t.Fatalf("missing paragraph indent controls in %#v", tester.Texts())
	}
	if err := tester.Click(locales.ParagraphIndentTwoEm()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(changes) != 1 || changes[0].Appearance.Kind != appsettings.SetParagraphIndent || !changes[0].Appearance.ParagraphIndent {
		t.Fatalf("paragraph indent on changes = %+v", changes)
	}

	if err := tester.Click(locales.ParagraphIndentOff()); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(changes) != 2 || changes[1].Appearance.Kind != appsettings.SetParagraphIndent || changes[1].Appearance.ParagraphIndent {
		t.Fatalf("paragraph indent off changes = %+v", changes)
	}
}
