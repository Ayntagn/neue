package aiworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Models returns the sorted IDs offered by the configured compatible endpoint.
// EV-UI-230 records the relative GET path and the menu ordering.
func Models(ctx context.Context, config Config) ([]string, error) {
	connection, err := normalize(config)
	if err != nil {
		return nil, err
	}
	models, err := connection.models(ctx)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return nil, ctxErr
	}
	if connection.isAnthropic() || len(models) > 0 || err != nil && !modelEndpointUnavailable(err) {
		return models, err
	}
	// Some compatible servers listen on /api. Try it after an empty
	// list or absent endpoint, preserving real authentication and server errors.
	fallback := *connection.base
	prefix := strings.TrimRight(fallback.EscapedPath(), "/")
	if strings.HasSuffix(prefix, "/api") {
		return models, err
	}
	fallback.RawPath = strings.TrimSuffix(prefix, "/v1") + "/api"
	fallback.Path, _ = url.PathUnescape(fallback.RawPath)
	connection.base = &fallback
	alternate, fallbackErr := connection.models(ctx)
	if modelEndpointUnavailable(fallbackErr) {
		return models, err
	}
	return alternate, fallbackErr
}

func modelEndpointUnavailable(err error) bool {
	var status *StatusError
	return errors.As(err, &status) && (status.StatusCode == http.StatusNotFound || status.StatusCode == http.StatusMethodNotAllowed)
}

func (c serviceConnection) models(ctx context.Context) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	response, err := c.openResponse(ctx, http.MethodGet, "models", "", nil)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()

	data, err := readResponse(ctx, response.Body)
	if err != nil {
		return nil, err
	}
	models, err := decodeCompatibleModels(data)
	slices.Sort(models)
	return models, err
}

func decodeCompatibleModels(data []byte) ([]string, error) {
	var list struct {
		Type  string           `json:"type"`
		Error *json.RawMessage `json:"error"`
		Data  []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.Unmarshal(data, &list) != nil || list.Data == nil || list.Type == "error" || list.Error != nil {
		return nil, errInvalidResponse
	}
	models := make([]string, 0, len(list.Data))
	for _, entry := range list.Data {
		if entry.ID != "" {
			models = append(models, entry.ID)
		}
	}
	return models, nil
}
