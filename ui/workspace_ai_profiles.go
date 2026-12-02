package ui

import (
	"crypto/rand"
	"net/url"
	"slices"

	"cyberwriter/internal/core/aiworkspace"
)

type workspaceAIProfile struct {
	ID           string                     `json:"id"`
	Connection   workspaceAISavedConnection `json:"connection"`
	SystemPrompt *string                    `json:"systemPrompt,omitempty"`
}

func (p *workspacePreferences) migrateAIProfiles() {
	if p.AIProfiles != nil {
		return
	}
	p.AIProfiles = []workspaceAIProfile{}
	if p.AIConnection == (workspaceAISavedConnection{}) {
		return
	}
	const migrated = "legacy-connection"
	p.AIProfiles = append(p.AIProfiles, workspaceAIProfile{ID: migrated, Connection: p.AIConnection, SystemPrompt: p.AISystemPrompt})
	p.AIActiveProfile = migrated
}

func (profile workspaceAIProfile) label() string {
	parsed, _ := url.Parse(profile.Connection.BaseURL)
	if parsed != nil && parsed.Host != "" {
		return profile.Connection.Model + "@" + parsed.Host
	}
	return profile.Connection.Model
}

func (p *workspacePreferences) profileIndex(id string) int {
	if id == "" {
		return -1
	}
	return slices.IndexFunc(p.AIProfiles, func(profile workspaceAIProfile) bool { return profile.ID == id })
}

// EV-UI-283. Save reuses an identical profile. A changed connection or system
// prompt creates another entry, preserving the previous entry and its key.
func (app *workspaceWindow) saveAIConnection() {
	form := &app.aiConnectionForm
	draft, profileID := form.Draft, form.ProfileID
	config, err := form.serviceConfig()
	if err != nil {
		form.Status, form.StatusError = err.Error(), true
		return
	}
	if config.Model == "" {
		form.Status, form.StatusError = "Enter a model name", true
		return
	}
	before := *app.preferences
	pending := before
	pending.migrateAIProfiles()
	index := slices.IndexFunc(pending.AIProfiles, func(profile workspaceAIProfile) bool {
		prompt := workspaceAIWritingInstructions
		if profile.SystemPrompt != nil {
			prompt = *profile.SystemPrompt
		}
		service := aiworkspace.Config{BaseURL: profile.Connection.BaseURL, Protocol: profile.Connection.Protocol}
		if service.BaseURL != config.BaseURL || profile.Connection.Model != config.Model ||
			service.EffectiveProtocol() != config.EffectiveProtocol() || prompt != pending.aiSystemPrompt() {
			return false
		}
		if profile.Connection.Credential == "" {
			return config.APIKey == ""
		}
		prior, err := profile.Connection.config()
		return err == nil && prior.APIKey == config.APIKey
	})
	var profile workspaceAIProfile
	var newCredential string
	if index >= 0 {
		profile = pending.AIProfiles[index]
	} else {
		connection := workspaceAISavedConnection{BaseURL: config.BaseURL, Model: config.Model, Protocol: config.Protocol}
		if config.APIKey != "" {
			newCredential = rand.Text()
			key := []byte(config.APIKey)
			err := aiCredentials.Set(newCredential, key)
			clear(key)
			if err != nil {
				if form.Draft == draft && form.ProfileID == profileID {
					form.Status, form.StatusError = "Could not save the API key in the system credential store.", true
				}
				return
			}
			connection.Credential = newCredential
		}
		profile = workspaceAIProfile{ID: rand.Text(), Connection: connection, SystemPrompt: pending.AISystemPrompt}
		pending.AIProfiles = append(slices.Clone(pending.AIProfiles), profile)
	}
	// The system credential prompt can dispatch other window events. Apply the
	// profile change to the latest settings once the credential operation ends.
	latest := *app.preferences
	draftStillOpen := form.Draft == draft && form.ProfileID == profileID
	profilesChanged := !slices.Equal(latest.AIProfiles, before.AIProfiles) || latest.AIConnection != before.AIConnection ||
		latest.AIActiveProfile != before.AIActiveProfile || latest.AISystemPrompt != before.AISystemPrompt
	if draftStillOpen && profilesChanged {
		form.Status, form.StatusError = "AI settings changed. Save the connection again.", true
	}
	latest.AIProfiles, latest.AIActiveProfile, latest.AIConnection = pending.AIProfiles, profile.ID, profile.Connection
	if !draftStillOpen || profilesChanged || !app.commitAIConnectionSettings(latest) {
		if newCredential != "" {
			_ = aiCredentials.Delete(newCredential)
		}
		return
	}
	if form.Draft == draft && form.ProfileID == profileID {
		form.Draft, form.ProfileID = config, profile.ID
		form.Status, form.StatusError = "Settings saved", false
	}
}

func (app *workspaceWindow) selectAIProfile(id string) {
	index := app.preferences.profileIndex(id)
	if index < 0 {
		app.newAIConnection()
		return
	}
	profile := app.preferences.AIProfiles[index]
	draft, profileID := app.aiConnectionForm.Draft, app.aiConnectionForm.ProfileID
	config, err := profile.Connection.config()
	if app.aiConnectionForm.Draft != draft || app.aiConnectionForm.ProfileID != profileID {
		return
	}
	if err != nil {
		app.aiConnectionForm.Status, app.aiConnectionForm.StatusError = err.Error(), true
		return
	}
	pending := *app.preferences
	if index := pending.profileIndex(id); index < 0 || pending.AIProfiles[index] != profile {
		return
	}
	pending.AIActiveProfile, pending.AIConnection = id, profile.Connection
	pending.AISystemPrompt = profile.SystemPrompt
	if app.commitAIConnectionSettings(pending) && app.aiConnectionForm.Draft == draft && app.aiConnectionForm.ProfileID == profileID {
		app.cancelAIConnectionRequests()
		app.aiConnectionForm = workspaceAIConnectionForm{Draft: config, ProfileID: id}
	}
}

// EV-UI-283. Removing a saved profile clears its selection. The live
// connection remains available, including its key and system prompt.
func (app *workspaceWindow) deleteAIProfile(id string) {
	pending := *app.preferences
	index := pending.profileIndex(id)
	if index < 0 {
		return
	}
	credential := pending.AIProfiles[index].Connection.Credential
	pending.AIProfiles = slices.Delete(slices.Clone(pending.AIProfiles), index, index+1)
	if pending.AIActiveProfile == id {
		pending.AIActiveProfile = ""
	}
	if app.commitAIConnectionSettings(pending) {
		pending.releaseUnusedAICredential(credential)
		app.newAIConnection()
	}
}

func (app *workspaceWindow) commitAIConnectionSettings(pending workspacePreferences) bool {
	if err := pending.write(); err != nil {
		app.aiConnectionForm.Status, app.aiConnectionForm.StatusError = "Could not save the AI connection.", true
		return false
	}
	oldCredential := app.preferences.AIConnection.Credential
	*app.preferences = pending
	pending.releaseUnusedAICredential(oldCredential)
	if app.application != nil {
		for _, window := range app.application.windows {
			if window.win != nil && !window.win.IsDestroyed() {
				window.win.Invalidate()
			}
			window.invalidateAISettings()
		}
	}
	return true
}

func (p *workspacePreferences) releaseUnusedAICredential(id string) {
	if id == "" || id == p.AIConnection.Credential {
		return
	}
	if !slices.ContainsFunc(p.AIProfiles, func(profile workspaceAIProfile) bool { return profile.Connection.Credential == id }) {
		_ = aiCredentials.Delete(id)
	}
}
