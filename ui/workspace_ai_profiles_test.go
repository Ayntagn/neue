// spec: EV-UI-283 / EV-MYGO-417. Connection saves, selects and removes saved profiles.
package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"cyberwriter/internal/core/aiworkspace"
	mygoui "github.com/egoist/mygo/ui"
)

func TestAIKeyProfilesKeepProtocolAndKeyTogether(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("CYBERWRITER_CONFIG_DIR", configDir)
	credentials := fixtureAICredentials{}
	previousStore := aiCredentials
	aiCredentials = credentials
	t.Cleanup(func() { aiCredentials = previousStore })
	const baseURL = "http://127.0.0.1:1234/gateway"
	compatible := aiworkspace.Config{BaseURL: baseURL, Model: "fixture-model", APIKey: "fixture-key", Protocol: aiworkspace.ProtocolOpenAI}
	native := compatible
	native.Protocol = aiworkspace.ProtocolAnthropic
	prefs := workspacePreferences{}
	app := &workspaceWindow{preferences: &prefs}
	for _, draft := range []aiworkspace.Config{compatible, native, native} {
		app.aiConnectionForm = workspaceAIConnectionForm{Draft: draft}
		app.saveAIConnection()
		if app.aiConnectionForm.Status != "Settings saved" {
			t.Fatalf("profile save failed: %s", app.aiConnectionForm.Status)
		}
	}
	data, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err != nil || bytes.Contains(data, []byte(native.APIKey)) {
		t.Fatal("profile JSON must hold a credential reference without the API key")
	}
	reopened, err := loadWorkspacePreferences()
	if err != nil || len(reopened.AIProfiles) != 2 || len(credentials) != 2 {
		t.Fatalf("two distinct API profiles should survive reopen: %v", err)
	}
	app.preferences = &reopened
	for i, want := range []aiworkspace.Config{compatible, native} {
		app.selectAIProfile(reopened.AIProfiles[i].ID)
		got, err := reopened.AIConnection.config()
		if err != nil || got != want {
			t.Fatalf("profile %d must activate its API type and credential together: %v", i, err)
		}
	}
}

type fixtureAICredentials map[string]string

func (store fixtureAICredentials) Get(id string) ([]byte, error) {
	value, ok := store[id]
	if !ok {
		return nil, os.ErrNotExist
	}
	return []byte(value), nil
}

func (store fixtureAICredentials) Set(id string, value []byte) error {
	store[id] = string(value)
	return nil
}

func (store fixtureAICredentials) Delete(id string) error {
	delete(store, id)
	return nil
}

func TestAIConnectionSavedProfiles(t *testing.T) {
	configDir := t.TempDir()
	t.Setenv("CYBERWRITER_CONFIG_DIR", configDir)
	const legacy = `{"aiConnection":{"baseURL":"http://localhost:1234/v1","model":"first"},"aiSystemPrompt":"first prompt"}`
	if err := os.WriteFile(filepath.Join(configDir, "settings.json"), []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	prefs, err := loadWorkspacePreferences()
	if err != nil || len(prefs.AIProfiles) != 1 || prefs.AIActiveProfile != prefs.AIProfiles[0].ID {
		t.Fatalf("could not load legacy connection as a saved profile: %v", err)
	}
	first := prefs.AIConnection
	config, err := first.config()
	if err != nil {
		t.Fatal(err)
	}
	app := &workspaceWindow{preferences: &prefs, aiConnectionForm: workspaceAIConnectionForm{Draft: config, ProfileID: prefs.AIActiveProfile}}
	view := mygoui.NewTester(app.aiSettings, 760, 1240)
	if err := view.Click("New"); err != nil {
		t.Fatal(err)
	}
	if app.aiConnectionForm.Draft != (aiworkspace.Config{}) || prefs.AIConnection != first || prefs.aiSystemPrompt() != "first prompt" {
		t.Fatal("New did not clear only the connection form")
	}
	const secondBase, secondModel, secondPrompt = "http://localhost:8000/v1", "second", "second prompt"
	for _, field := range []struct{ title, contents string }{{"Base URL", secondBase}, {"Model", secondModel}} {
		input, ok := view.AccessByRole(mygoui.RoleTextField, field.title)
		if !ok || input.Offscreen {
			t.Fatalf("missing input %q", field.title)
		}
		view.ClickAt(input.Bounds.X+input.Bounds.W/2, input.Bounds.Y+input.Bounds.H/2)
		view.Type(field.contents)
	}
	prefs.AISystemPrompt = new(secondPrompt)
	for range 2 {
		if err := view.Click("Save"); err != nil {
			t.Fatal(err)
		}
	}
	if len(prefs.AIProfiles) != 2 || prefs.AIConnection.BaseURL != secondBase || prefs.AIConnection.Model != secondModel {
		t.Fatal("Save failed to retain the previous connection or duplicated an unchanged save")
	}
	view.Frame()
	picker, ok := view.AccessByRole(mygoui.RolePopUpButton, "second@localhost:8000")
	if !ok || picker.Offscreen {
		t.Fatal("missing saved profiles picker")
	}
	view.ClickAt(picker.Bounds.X+picker.Bounds.W/2, picker.Bounds.Y+picker.Bounds.H/2)
	view.Key(0, mygoui.KeyHome)
	view.Key(0, mygoui.KeyDown)
	view.Key(0, mygoui.KeyEnter)
	if prefs.AIConnection != first || prefs.aiSystemPrompt() != "first prompt" || app.aiConnectionForm.Draft != config {
		t.Fatal("choosing the first profile did not activate its connection and prompt")
	}
	if err := view.Click("Trash"); err != nil {
		t.Fatal(err)
	}
	reopened, err := loadWorkspacePreferences()
	if err != nil || len(reopened.AIProfiles) != 1 || reopened.AIConnection != first || reopened.AIActiveProfile != "" ||
		reopened.AIProfiles[0].Connection.Model != secondModel || reopened.aiSystemPrompt() != "first prompt" {
		t.Fatalf("Trash did not remove only the saved entry after reload: %v", err)
	}
}
