package keymap

import (
	"errors"
	"slices"
	"testing"
)

func TestDefaultsBindEveryCommandOnce(t *testing.T) {
	t.Parallel()
	for _, platform := range []Platform{PlatformDarwin, PlatformOther} {
		km := Default(declaredFor(platform))
		for _, command := range defaultedFor(platform) {
			chord, ok := km.ChordFor(command.ID)
			if !ok || chord != command.Default {
				t.Fatalf("platform %d %s = %s,%v, want %s", platform, command.ID, chord, ok, command.Default)
			}
			for _, bound := range km.ChordsFor(command.ID) {
				if !slices.Contains(km.CommandsFor(bound), command.ID) {
					t.Fatalf("platform %d %s runs %v, not %s", platform, bound, km.CommandsFor(bound), command.ID)
				}
			}
		}
	}
}

func TestPlatformEditingDefaults(t *testing.T) {
	t.Parallel()
	other := Default(declaredFor(PlatformOther))
	for _, tc := range []struct {
		chord Chord
		want  CommandID
	}{
		{NewChord("home", ModifiersNone), "core.lineStart"},
		{NewChord("end", ModifiersNone), "core.lineEnd"},
		{NewChord("home", ModifiersPrimary), "core.pageStart"},
		{NewChord("end", ModifiersPrimary), "core.pageEnd"},
		{NewChord("left", ModifiersPrimary), "core.wordLeft"},
		{NewChord("right", ModifiersPrimary), "core.wordRight"},
		{NewChord("up", ModifiersPrimary), "core.paragraphUp"},
		{NewChord("down", ModifiersPrimary), "core.paragraphDown"},
		{NewChord("backspace", ModifiersPrimary), "core.deleteWordBackward"},
		{NewChord("delete", ModifiersPrimary), "core.deleteWordForward"},
		{NewChord("backspace", ModifiersPrimary|ModifiersShift), "core.deleteToStart"},
		{NewChord("delete", ModifiersPrimary|ModifiersShift), "core.deleteToEnd"},
		{NewChord("f3", ModifiersNone), "find.next"},
		{NewChord("f3", ModifiersShift), "find.previous"},
	} {
		if got := other.CommandsFor(tc.chord); !slices.Contains(got, tc.want) {
			t.Errorf("PlatformOther %s runs %v, want %s", tc.chord, got, tc.want)
		}
	}

	mac := Default(declaredFor(PlatformDarwin))
	for _, tc := range []struct {
		chord Chord
		want  CommandID
	}{
		{NewChord("left", ModifiersPrimary), "core.lineStart"},
		{NewChord("home", ModifiersNone), "core.lineStart"},
		{NewChord("right", ModifiersPrimary), "core.lineEnd"},
		{NewChord("end", ModifiersNone), "core.lineEnd"},
		{NewChord("up", ModifiersPrimary), "core.pageStart"},
		{NewChord("home", ModifiersControl), "core.pageStart"},
		{NewChord("down", ModifiersPrimary), "core.pageEnd"},
		{NewChord("end", ModifiersControl), "core.pageEnd"},
		{NewChord("left", ModifiersAlt), "core.wordLeft"},
		{NewChord("right", ModifiersAlt), "core.wordRight"},
		{NewChord("backspace", ModifiersPrimary), "core.deleteToStart"},
		{NewChord("delete", ModifiersPrimary), "core.deleteToEnd"},
		{NewChord("k", ModifiersControl), "core.deleteToEnd"},
	} {
		if got := mac.CommandsFor(tc.chord); !slices.Contains(got, tc.want) {
			t.Errorf("PlatformDarwin %s runs %v, want %s", tc.chord, got, tc.want)
		}
	}

	// Unbinding or remapping a command clears its alternates; Reset restores them.
	unbound, err := mac.Unbind("core.lineStart")
	if err != nil {
		t.Fatal(err)
	}
	if got := unbound.ChordsFor("core.lineStart"); len(got) != 0 {
		t.Fatalf("unbound lineStart still has %v", got)
	}
	if got := unbound.CommandsFor(NewChord("home", ModifiersNone)); len(got) != 0 {
		t.Fatalf("home still runs %v after unbind", got)
	}
	reset, err := unbound.Reset("core.lineStart")
	if err != nil {
		t.Fatal(err)
	}
	if got := reset.CommandsFor(NewChord("home", ModifiersNone)); !slices.Contains(got, "core.lineStart") {
		t.Fatalf("reset did not restore alternate home: %v", got)
	}
}

// Editing commands may share a key, tried in order; no other command may.
func TestOnlyEditingCommandsShareAKey(t *testing.T) {
	t.Parallel()
	tab := NewChord("tab", ModifiersNone)
	if got := Default(declared()).CommandsFor(tab); !slices.Equal(got, []CommandID{"core.leave", "lists.nest"}) {
		t.Fatalf("tab runs %v", got)
	}
	if _, err := Default(declared()).Remap(Typewriter, tab, ""); err == nil {
		t.Fatal("a window command shared an editing key")
	}
}

func TestRemapUnbindAndReset(t *testing.T) {
	t.Parallel()
	chord := NewChord("y", ModifiersPrimary)
	remapped, err := Default(declared()).Remap(Typewriter, chord, "")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := remapped.CommandFor(chord); got != Typewriter || !remapped.Overridden(Typewriter) {
		t.Fatalf("remap: %s runs %q", chord, got)
	}
	typewriter, _ := Default(declared()).Command(Typewriter)
	if _, ok := remapped.CommandFor(typewriter.Default); ok {
		t.Fatal("the old default still runs Typewriter")
	}
	unbound, err := remapped.Unbind(Typewriter)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := unbound.ChordFor(Typewriter); ok || !unbound.Overridden(Typewriter) {
		t.Fatal("an unbound command keeps a key")
	}
	reset, err := unbound.Reset(Typewriter)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := reset.ChordFor(Typewriter); got != typewriter.Default || reset.Overridden(Typewriter) {
		t.Fatalf("reset gave %s", got)
	}
	if !remapped.Overrides().Equal(Overrides{Typewriter: &chord}) {
		t.Fatal("a later change altered an earlier keymap")
	}
}

func TestChoosingTheDefaultAgainIsNoOverride(t *testing.T) {
	t.Parallel()
	typewriter, _ := Default(declared()).Command(Typewriter)
	keymap, err := Default(declared()).Remap(Typewriter, typewriter.Default, "")
	if err != nil {
		t.Fatal(err)
	}
	if keymap.Overridden(Typewriter) {
		t.Fatal("the default chord was recorded as an override")
	}
}

func TestTakenChordConflictsUnlessDisplaced(t *testing.T) {
	t.Parallel()
	settings, _ := Default(declared()).Command(Settings)
	var conflict *ConflictError
	if _, err := Default(declared()).Remap(Typewriter, settings.Default, ""); !errors.As(err, &conflict) {
		t.Fatalf("taken chord: %v", err)
	}
	moved, err := Default(declared()).Remap(Typewriter, settings.Default, Settings)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := moved.CommandFor(settings.Default); got != Typewriter {
		t.Fatalf("%s runs %s", settings.Default, got)
	}
	if _, ok := moved.ChordFor(Settings); ok {
		t.Fatal("the displaced command kept its key")
	}
}

func TestUnknownCommandsAreRejected(t *testing.T) {
	t.Parallel()
	chord := NewChord("y", ModifiersPrimary)
	if _, err := New(declared(), Overrides{"nothing": &chord}); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("unknown override: %v", err)
	}
}

func TestRound4CommandsConflictFree(t *testing.T) {
	t.Parallel()
	for _, platform := range []Platform{PlatformDarwin, PlatformOther} {
		km := Default(declaredFor(platform))

		ftCmd, ok := km.Command(ToggleFileTree)
		if !ok {
			t.Fatalf("platform %d: ToggleFileTree not declared", platform)
		}
		if ftCmd.Scope != ScopeWindow {
			t.Fatalf("ToggleFileTree scope = %v, want ScopeWindow", ftCmd.Scope)
		}
		wantFT := NewChord("b", ModifiersPrimary|ModifiersShift)
		if got, ok := km.ChordFor(ToggleFileTree); !ok || got != wantFT {
			t.Fatalf("ToggleFileTree chord = %v,%v, want %v", got, ok, wantFT)
		}
		if cmds := km.CommandsFor(wantFT); !slices.Equal(cmds, []CommandID{ToggleFileTree}) {
			t.Fatalf("chord %s runs %v, want [%s]", wantFT, cmds, ToggleFileTree)
		}

		ideCmd, ok := km.Command(EditCodeInIDE)
		if !ok {
			t.Fatalf("platform %d: EditCodeInIDE not declared", platform)
		}
		if ideCmd.Scope != ScopePages {
			t.Fatalf("EditCodeInIDE scope = %v, want ScopePages", ideCmd.Scope)
		}
		wantIDE := NewChord("o", ModifiersPrimary|ModifiersAlt)
		if got, ok := km.ChordFor(EditCodeInIDE); !ok || got != wantIDE {
			t.Fatalf("EditCodeInIDE chord = %v,%v, want %v", got, ok, wantIDE)
		}
		if cmds := km.CommandsFor(wantIDE); !slices.Equal(cmds, []CommandID{EditCodeInIDE}) {
			t.Fatalf("chord %s runs %v, want [%s]", wantIDE, cmds, EditCodeInIDE)
		}
	}
}

func TestRound5CommandsConflictFreeAndToggleAIRemoved(t *testing.T) {
	t.Parallel()
	for _, platform := range []Platform{PlatformDarwin, PlatformOther} {
		km := Default(declaredFor(platform))

		if _, ok := km.Command(CommandID("window.ai")); ok {
			t.Fatalf("platform %d: window.ai (ToggleAI) must be removed", platform)
		}

		toggleTermChord := NewChord("`", ModifiersControl)
		if platform == PlatformOther {
			toggleTermChord = NewChord("`", ModifiersPrimary)
		}

		cases := []struct {
			id    CommandID
			scope Scope
			chord Chord
		}{
			{EditLink, ScopePages, NewChord("k", ModifiersPrimary|ModifiersShift)},
			{Unlink, ScopePages, NewChord("k", ModifiersPrimary|ModifiersAlt)},
			{ToggleTerminal, ScopeWindow, toggleTermChord},
			{NewTerminal, ScopeWindow, NewChord("`", ModifiersPrimary|ModifiersShift)},
			{NewBrowser, ScopeWindow, NewChord("b", ModifiersPrimary|ModifiersAlt)},
		}
		for _, tc := range cases {
			cmd, ok := km.Command(tc.id)
			if !ok {
				t.Fatalf("platform %d: %s not declared", platform, tc.id)
			}
			if cmd.Scope != tc.scope {
				t.Fatalf("platform %d: %s scope = %v, want %v", platform, tc.id, cmd.Scope, tc.scope)
			}
			if got, ok := km.ChordFor(tc.id); !ok || got != tc.chord {
				t.Fatalf("platform %d: %s chord = %v,%v, want %v", platform, tc.id, got, ok, tc.chord)
			}
			if cmds := km.CommandsFor(tc.chord); !slices.Equal(cmds, []CommandID{tc.id}) {
				t.Fatalf("platform %d: chord %s runs %v, want [%s]", platform, tc.chord, cmds, tc.id)
			}
		}
	}
}

func TestRound7NewPageInFolderSharesWithNewGroup(t *testing.T) {
	t.Parallel()
	wantChord := NewChord("n", ModifiersPrimary|ModifiersShift)
	for _, platform := range []Platform{PlatformDarwin, PlatformOther} {
		km := Default(declaredFor(platform))

		cmd, ok := km.Command(NewPageInFolder)
		if !ok {
			t.Fatalf("platform %d: NewPageInFolder not declared", platform)
		}
		if cmd.ID != "page.newInFolder" {
			t.Fatalf("platform %d: NewPageInFolder ID = %q, want %q", platform, cmd.ID, "page.newInFolder")
		}
		if cmd.Scope != ScopePages {
			t.Fatalf("platform %d: NewPageInFolder scope = %v, want ScopePages", platform, cmd.Scope)
		}
		if got, ok := km.ChordFor(NewPageInFolder); !ok || got != wantChord {
			t.Fatalf("platform %d: NewPageInFolder chord = %v,%v, want %v", platform, got, ok, wantChord)
		}
		if got, ok := km.ChordFor(NewGroup); !ok || got != wantChord {
			t.Fatalf("platform %d: NewGroup chord = %v,%v, want %v", platform, got, ok, wantChord)
		}
		wantShared := []CommandID{NewPageInFolder, NewGroup}
		if cmds := km.CommandsFor(wantChord); !slices.Equal(cmds, wantShared) {
			t.Fatalf("platform %d: chord %s runs %v, want %v", platform, wantChord, cmds, wantShared)
		}
		var conflict *ConflictError
		if _, err := km.Remap(Typewriter, wantChord, ""); !errors.As(err, &conflict) {
			t.Fatalf("platform %d: window command remapped to %s got err=%v, want ConflictError", platform, wantChord, err)
		}
	}
}

func TestRound7UnrelatedContextualChordsConflict(t *testing.T) {
	for _, platform := range []Platform{PlatformDarwin, PlatformOther} {
		km := Default(declaredFor(platform))
		chord, _ := km.ChordFor(Rename)
		var conflict *ConflictError
		if _, err := km.Remap(QuickOpen, chord, ""); !errors.As(err, &conflict) {
			t.Fatalf("remapping Quick Open to Rename on platform %v: %v", platform, err)
		}
	}
}
