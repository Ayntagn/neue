package ui

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"cyberwriter/internal/core/aiworkspace"
	"github.com/egoist/mygo"
)

const defaultAIBaseURL = "http://localhost:1234/v1"

type aiCredentialStore interface {
	Get(string) ([]byte, error)
	Set(string, []byte) error
	Delete(string) error
}

var aiCredentials aiCredentialStore = mygo.Secrets.Service("dev.object-na.ai")

type workspaceAISavedConnection struct {
	BaseURL    string               `json:"baseURL"`
	Model      string               `json:"model"`
	Protocol   aiworkspace.Protocol `json:"protocol,omitempty"`
	Credential string               `json:"credential,omitempty"`
}

type aiSettingsRequest struct {
	cancel context.CancelFunc
}

func (saved workspaceAISavedConnection) config() (aiworkspace.Config, error) {
	cfg := aiworkspace.Config{BaseURL: saved.BaseURL, Model: saved.Model, Protocol: saved.Protocol}
	if saved.Credential == "" {
		return cfg, nil
	}
	key, err := aiCredentials.Get(saved.Credential)
	if err != nil {
		return cfg, errors.New("Could not read the API key from the system credential store.")
	}
	cfg.APIKey = string(key)
	clear(key)
	return cfg, nil
}

func aiServiceURL(raw string) *url.URL {
	endpoint, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || endpoint.Hostname() == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return nil
	}
	return endpoint
}

func aiServiceOrigin(raw string) string {
	endpoint := aiServiceURL(raw)
	if endpoint == nil {
		return ""
	}
	port := endpoint.Port()
	if port == "" {
		port = "80"
		if endpoint.Scheme == "https" {
			port = "443"
		}
	}
	return endpoint.Scheme + "://" + net.JoinHostPort(strings.ToLower(endpoint.Hostname()), port)
}

func isAICloudService(endpoint *url.URL) bool {
	if endpoint == nil {
		return false
	}
	for _, service := range aiCloudServices {
		if preset := aiServiceURL(service.baseURL); preset != nil && strings.EqualFold(endpoint.Hostname(), preset.Hostname()) {
			return true
		}
	}
	return false
}

func (form *workspaceAIConnectionForm) requiresAPIKey() bool {
	return form.Draft.EffectiveProtocol() == aiworkspace.ProtocolAnthropic || isAICloudService(aiServiceURL(form.Draft.BaseURL))
}

func (form *workspaceAIConnectionForm) serviceConfig() (aiworkspace.Config, error) {
	config, err := aiworkspace.Normalize(form.Draft)
	if err != nil {
		return aiworkspace.Config{}, err
	}
	if endpoint := aiServiceURL(config.BaseURL); isAICloudService(endpoint) && endpoint.Scheme != "https" {
		return aiworkspace.Config{}, errors.New("Use an HTTPS address for this cloud service.")
	}
	if form.requiresAPIKey() && config.APIKey == "" {
		return aiworkspace.Config{}, errors.New("Enter an API key for this service.")
	}
	return config, nil
}

func sameAIService(a, b aiworkspace.Config) bool {
	return a.BaseURL == b.BaseURL && a.Protocol == b.Protocol && a.APIKey == b.APIKey
}

func (form *workspaceAIConnectionForm) editConnection(draft aiworkspace.Config) {
	previous := form.Draft
	if previous == draft {
		return
	}
	form.Status, form.StatusError = "", false
	if !sameAIService(previous, draft) {
		form.Models, form.ManualModel = nil, false
	}
	// Model and same-origin path edits can reuse a key. Switching servers or
	// authentication protocols requires an explicitly entered key for the new service.
	oldOrigin := aiServiceOrigin(previous.BaseURL)
	if draft.APIKey != "" && (oldOrigin != "" && oldOrigin != aiServiceOrigin(draft.BaseURL) ||
		previous.EffectiveProtocol() != draft.EffectiveProtocol()) {
		draft.APIKey = ""
		form.RevealKey = false
		form.Status = "Enter the API key for the new service."
	}
	form.Draft = draft
}

func (app *workspaceWindow) prepareAIConnectionSettings() {
	app.scanAILocalServices()
	if app.aiSettingsPrepared {
		return
	}
	app.aiSettingsPrepared = true
	cfg, err := app.preferences.AIConnection.config()
	if cfg.BaseURL == "" {
		cfg.BaseURL = defaultAIBaseURL
	}
	app.aiConnectionForm.Draft = cfg
	app.aiConnectionForm.ProfileID = app.preferences.AIActiveProfile
	if err != nil {
		app.aiConnectionForm.Status = err.Error()
		app.aiConnectionForm.StatusError = true
	}
}

func (app *workspaceWindow) closeAIConnectionSettings() {
	if request := app.aiServiceRequest; request != nil {
		request.cancel()
	}
	app.aiServiceRequest, app.aiServiceResults = nil, nil
	app.cancelAIConnectionRequests()
	app.aiSettingsPrepared = false
	app.aiConnectionForm = workspaceAIConnectionForm{}
}

func (app *workspaceWindow) cancelAIConnectionRequests() {
	for _, request := range []*aiSettingsRequest{app.aiModelRequest, app.aiTestRequest} {
		if request != nil {
			request.cancel()
		}
	}
	app.aiModelRequest, app.aiTestRequest = nil, nil
}

// EV-UI-280. Opening the AI page checks the local providers, and Rescan
// repeats the check with the same request lifetime as the Settings window.
func (app *workspaceWindow) scanAILocalServices() {
	if app.aiServiceRequest != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &aiSettingsRequest{cancel: cancel}
	app.aiServiceRequest, app.aiServiceResults = request, nil
	go func() {
		defer cancel()
		aiworkspace.ScanLocalServices(ctx, func(result aiworkspace.LocalServiceResult) {
			mygo.RunOnMain(func() {
				if app.aiServiceRequest == request {
					app.aiServiceResults = append(app.aiServiceResults, result)
					app.invalidateAISettings()
				}
			})
		})
		mygo.RunOnMain(func() {
			if app.aiServiceRequest != request {
				return
			}
			app.aiServiceRequest = nil
			app.invalidateAISettings()
		})
	}()
}

func (app *workspaceWindow) useAILocalService(result aiworkspace.LocalServiceResult) {
	if !result.Online {
		return
	}
	config := aiworkspace.Config{BaseURL: result.Service.BaseURL}
	if len(result.Models) > 0 {
		config.Model = result.Models[0]
	}
	pending := *app.preferences
	pending.migrateAIProfiles()
	pending.AIConnection = workspaceAISavedConnection{BaseURL: config.BaseURL, Model: config.Model}
	pending.AIActiveProfile = ""
	if app.commitAIConnectionSettings(pending) {
		app.cancelAIConnectionRequests()
		app.aiConnectionForm = workspaceAIConnectionForm{Draft: config}
	}
}

// EV-UI-284. Choosing a cloud provider opens a new connection draft.
func (app *workspaceWindow) useAICloudService(baseURL, displayName string) {
	app.newAIConnection()
	app.aiConnectionForm.Draft.BaseURL = baseURL
	app.aiConnectionForm.Draft.Protocol = app.aiConnectionForm.Draft.EffectiveProtocol()
	app.aiConnectionForm.Status = fmt.Sprintf(app.tr("Add your %s API key and model below, then Save.", "在下方填写 %s 的 API 密钥和模型，然后保存。"), displayName)
}

func (app *workspaceWindow) newAIConnection() {
	app.cancelAIConnectionRequests()
	app.aiConnectionForm = workspaceAIConnectionForm{}
}

func (app *workspaceWindow) refreshAIModels() {
	if app.aiModelRequest != nil {
		return
	}
	form := &app.aiConnectionForm
	draft := form.Draft
	config, err := form.serviceConfig()
	if err != nil {
		form.Status, form.StatusError = err.Error(), true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &aiSettingsRequest{cancel: cancel}
	app.aiModelRequest = request
	form.Refreshing = true
	go func() {
		defer cancel()
		models, err := aiworkspace.Models(ctx, config)
		mygo.RunOnMain(func() {
			if app.aiModelRequest != request {
				return
			}
			app.aiModelRequest = nil
			form.Refreshing = false
			if sameAIService(form.Draft, draft) {
				form.Models = models
				form.ManualModel = false
				switch {
				case err != nil:
					form.Status, form.StatusError = aiModelDiscoveryError(err), true
				case len(models) == 0:
					form.Status, form.StatusError = "No models returned. Enter a model name manually.", false
				default:
					form.Status, form.StatusError = "Choose a model or enter its name manually.", false
				}
			}
			app.invalidateAISettings()
		})
	}()
}

func aiModelDiscoveryError(err error) string {
	var status *aiworkspace.StatusError
	if errors.As(err, &status) {
		switch status.StatusCode {
		case http.StatusUnauthorized:
			return "Authentication failed - check API key"
		case http.StatusForbidden:
			return "Access denied - check API key permissions"
		case http.StatusNotFound, http.StatusMethodNotAllowed:
			return "Model list unavailable. Enter a model name manually."
		}
	}
	return err.Error()
}

func (app *workspaceWindow) testAIConnection() {
	if app.aiTestRequest != nil {
		return
	}
	form := &app.aiConnectionForm
	draft := form.Draft
	config, err := form.serviceConfig()
	if err != nil {
		form.Status, form.StatusError = err.Error(), true
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	request := &aiSettingsRequest{cancel: cancel}
	app.aiTestRequest = request
	form.Testing = true
	go func() {
		defer cancel()
		model, err := aiworkspace.Test(ctx, config)
		mygo.RunOnMain(func() {
			if app.aiTestRequest != request {
				return
			}
			app.aiTestRequest = nil
			form.Testing = false
			if form.Draft == draft {
				form.Status, form.StatusError = "Connected", false
				if model != "" {
					form.Status += " - " + model
				}
				if err != nil {
					form.Status, form.StatusError = err.Error(), true
				}
			}
			app.invalidateAISettings()
		})
	}()
}

func (app *workspaceWindow) invalidateAISettings() {
	if app.settings != nil && !app.settings.IsDestroyed() {
		app.settings.Invalidate()
	}
}
