// Package aiworkspace connects the editor's AI workspace to a configured model service.
package aiworkspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
)

// Protocol selects the provider's HTTP routes and wire format.
type Protocol string

const (
	ProtocolOpenAI    Protocol = "openai-completions"
	ProtocolAnthropic Protocol = "anthropic-messages"
)

// Config identifies the service, its chosen model and its API key.
// Native Anthropic gateways use /v1 when BaseURL has no path. Supply the
// gateway's configured API prefix to use a different base path.
type Config struct {
	BaseURL  string
	Model    string
	APIKey   string
	Protocol Protocol
}

// EffectiveProtocol keeps explicit selections and infers the wire format
// for older configurations that only stored a base URL.
func (config Config) EffectiveProtocol() Protocol {
	if config.Protocol != "" {
		return config.Protocol
	}
	base, err := url.Parse(strings.TrimSpace(config.BaseURL))
	if err != nil {
		return ProtocolOpenAI
	}
	return protocolForHost(base.Hostname())
}

func protocolForHost(host string) Protocol {
	if strings.EqualFold(host, anthropicHost) {
		return ProtocolAnthropic
	}
	return ProtocolOpenAI
}

// Normalize trims form values and validates the HTTP service, protocol and API key.
// Model discovery does not require a selected model.
func Normalize(config Config) (Config, error) {
	connection, err := normalize(config)
	return connection.config, err
}

// Message is one turn of the conversation sent to the configured service.
type Message struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

const (
	maxResponseBytes    = 4 << 20
	anthropicHost       = "api.anthropic.com"
	anthropicAPIVersion = "2023-06-01"
)

type serviceConnection struct {
	config   Config
	base     *url.URL
	protocol Protocol
}

var (
	errInvalidURL         = errors.New("Enter a valid HTTP or HTTPS Base URL")
	errInvalidKey         = errors.New("Invalid API key")
	errInvalidProtocol    = errors.New("Unsupported AI connection protocol")
	errServiceUnreachable = errors.New("Could not connect to the AI service")
	errInvalidResponse    = errors.New("Invalid response from the AI service")
	errResponseTooLarge   = errors.New("AI response exceeds 4 MiB")
)

// StatusError carries a non-success HTTP code without including the private
// request URL, credentials or error body.
type StatusError struct {
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("AI service returned HTTP %d", e.StatusCode)
}

var serviceClient = &http.Client{
	Timeout: 2 * time.Minute,
	CheckRedirect: func(next *http.Request, previous []*http.Request) error {
		if len(previous) >= 10 || next.URL.User != nil || !sameOrigin(previous[0].URL, next.URL) {
			return http.ErrUseLastResponse
		}
		return nil
	},
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && originPort(a) == originPort(b)
}

func originPort(endpoint *url.URL) string {
	if port := endpoint.Port(); port != "" {
		return port
	}
	if endpoint.Scheme == "https" {
		return "443"
	}
	return "80"
}

func normalize(config Config) (serviceConnection, error) {
	config.BaseURL = strings.TrimSpace(config.BaseURL)
	config.Model = strings.TrimSpace(config.Model)
	config.APIKey = strings.TrimSpace(config.APIKey)
	base, err := url.Parse(config.BaseURL)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Hostname() == "" || base.User != nil || base.Fragment != "" {
		return serviceConnection{}, errInvalidURL
	}
	if !httpguts.ValidHeaderFieldValue(config.APIKey) {
		return serviceConnection{}, errInvalidKey
	}
	protocol := config.Protocol
	switch protocol {
	case "":
		protocol = protocolForHost(base.Hostname())
	case ProtocolOpenAI, ProtocolAnthropic:
	default:
		return serviceConnection{}, errInvalidProtocol
	}
	return serviceConnection{config: config, base: base, protocol: protocol}, nil
}

func (c serviceConnection) isAnthropic() bool {
	return c.protocol == ProtocolAnthropic
}

func (c serviceConnection) endpoint(route string) string {
	if c.isAnthropic() {
		if strings.EqualFold(c.base.Hostname(), anthropicHost) {
			// Preserve the native service's canonical HTTPS endpoint for older
			// saved configurations, including those with a different port or path.
			return "https://" + anthropicHost + "/v1/" + route
		}
		if c.base.Path == "" || c.base.Path == "/" {
			return c.base.JoinPath("v1", route).String()
		}
	}
	return c.base.JoinPath(route).String()
}

func (c serviceConnection) completionRoute() string {
	if c.isAnthropic() {
		return "messages"
	}
	return "chat/completions"
}

func (c serviceConnection) openResponse(ctx context.Context, method, route, accept string, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(route), bytes.NewReader(payload))
	if err != nil {
		return nil, errInvalidURL
	}
	if c.isAnthropic() {
		req.Header.Set("anthropic-version", anthropicAPIVersion)
		if key := c.config.APIKey; key != "" {
			req.Header.Set("x-api-key", key)
		}
	} else if key := c.config.APIKey; key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}

	response, err := serviceClient.Do(req)
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		response.Body.Close()
		return nil, &StatusError{StatusCode: response.StatusCode}
	}
	if response.ContentLength > maxResponseBytes {
		response.Body.Close()
		return nil, errResponseTooLarge
	}
	return response, nil
}

func transportError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return errServiceUnreachable
}

func readResponse(ctx context.Context, reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxResponseBytes+1))
	if err != nil {
		return nil, transportError(ctx, err)
	}
	if len(data) > maxResponseBytes {
		return nil, errResponseTooLarge
	}
	return data, nil
}
