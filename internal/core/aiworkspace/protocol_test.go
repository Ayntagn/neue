// spec: FEAT-023 / EV-MYGO-416, model discovery and connection probe validation.
package aiworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestModelDiscoveryKeepsTheFirstRealFailure(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusTooManyRequests, http.StatusBadGateway} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var fallback atomic.Int32
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/tenant/v1/models":
					w.WriteHeader(status)
				case "/tenant/api/models":
					fallback.Add(1)
					_, _ = io.WriteString(w, `{"data":[{"id":"unrelated-model"}]}`)
				default:
					t.Errorf("unexpected model path %q", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(service.Close)
			models, err := Models(t.Context(), Config{BaseURL: service.URL + "/tenant/v1", APIKey: "fixture-key"})
			var response *StatusError
			if len(models) != 0 || !errors.As(err, &response) || response.StatusCode != status || fallback.Load() != 0 {
				t.Fatalf("Models returned %v, %v after %d fallback requests", models, err, fallback.Load())
			}
		})
	}
}

func TestConnectionProbeRejectsNonProviderReplies(t *testing.T) {
	for _, test := range []struct {
		name, body string
		protocol   Protocol
	}{
		{"html", "<html>Welcome to the gateway</html>", ProtocolOpenAI},
		{"unrelated JSON", `{"status":"online"}`, ProtocolOpenAI},
		{"null", `null`, ProtocolOpenAI},
		{"provider error", `{"model":"fixture","error":{"message":"not authenticated"}}`, ProtocolOpenAI},
		{"invalid choices", `{"model":"fixture","choices":{}}`, ProtocolOpenAI},
		{"Anthropic reply to OpenAI", `{"model":"fixture","content":[{"text":"not this protocol"}]}`, ProtocolOpenAI},
		{"OpenAI reply to Anthropic", `{"model":"fixture","choices":[{"message":{"content":"not this protocol"}}]}`, ProtocolAnthropic},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, test.body)
			}))
			t.Cleanup(service.Close)
			config := Config{BaseURL: service.URL, Protocol: test.protocol}
			if model, err := Test(t.Context(), config); model != "" || !errors.Is(err, errInvalidResponse) {
				t.Fatalf("probe returned %q, %v", model, err)
			}
		})
	}
}

func TestDiscoveryCompatibleAPIFallback(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tenant/v1/models":
			w.WriteHeader(http.StatusNotFound)
		case "/tenant/api/models":
			_, _ = io.WriteString(w, `{"data":[{"id":"zeta"},{"id":"alpha"}]}`)
		default:
			t.Errorf("unexpected model path %q", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(service.Close)
	got, err := Models(t.Context(), Config{BaseURL: service.URL + "/tenant/v1/"})
	if err != nil || !slices.Equal(got, []string{"alpha", "zeta"}) {
		t.Fatalf("Models returned %v, %v", got, err)
	}
}

func TestNativeAnthropicGatewayUsesConfiguredRoutes(t *testing.T) {
	for _, tc := range []struct{ base, routes string }{
		{base: "", routes: "/v1"},
		{base: "/tenant/claude/", routes: "/tenant/claude"},
		{base: "/tenant/v1/native", routes: "/tenant/v1/native"},
	} {
		t.Run(tc.routes, func(t *testing.T) {
			var modelRequests atomic.Int32
			const key = "fixture-key"
			service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("x-api-key") != key || r.Header.Get("anthropic-version") != anthropicAPIVersion ||
					r.Header.Get("Authorization") != "" || r.URL.Query().Get("tenant") != "fixture" {
					t.Error("request did not use the native headers and configured query")
				}
				switch r.Method + " " + r.URL.Path {
				case "GET " + tc.routes + "/models":
					modelRequests.Add(1)
					_, _ = io.WriteString(w, `{"data":[]}`)
				case "POST " + tc.routes + "/messages":
					var request struct {
						Model     string
						System    string
						MaxTokens int `json:"max_tokens"`
					}
					if json.NewDecoder(r.Body).Decode(&request) != nil {
						t.Error("invalid native request body")
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					if request.MaxTokens == 5 && request.System == "Respond with just 'ok'." {
						_, _ = io.WriteString(w, `{"model":"test-model"}`)
					} else if request.Model == "fixture-model" && request.MaxTokens == 4096 {
						_, _ = io.WriteString(w, `{"content":[{"type":"text","text":"native reply"}]}`)
					} else {
						t.Error("unexpected native completion payload")
						w.WriteHeader(http.StatusBadRequest)
					}
				default:
					t.Errorf("unexpected route %s %q", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(service.Close)

			config := Config{BaseURL: service.URL + tc.base + "?tenant=fixture", Protocol: ProtocolAnthropic, APIKey: key}
			if models, err := Models(t.Context(), config); err != nil || len(models) != 0 || modelRequests.Load() != 1 {
				t.Fatalf("native model discovery returned %v, %v (%d requests)", models, err, modelRequests.Load())
			}
			if model, err := Test(t.Context(), config); err != nil || model != "test-model" {
				t.Fatalf("native connection probe returned %q, %v", model, err)
			}
			config.Model = "fixture-model"
			reply, err := Chat(t.Context(), config, []Message{{Role: "user", Content: "Reply"}}, nil)
			if err != nil || reply.Text != "native reply" {
				t.Fatalf("native chat returned %q, %v", reply.Text, err)
			}
		})
	}
}

func TestNativeAnthropicGatewayStreamStaysOnOrigin(t *testing.T) {
	const key = "fixture-native-key"
	const delta = "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"native\"}}\n\n"
	var redirected atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	t.Cleanup(other.Close)
	firstReceived := make(chan struct{})
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/tenant/native/messages" || r.Header.Get("x-api-key") != key ||
			r.Header.Get("anthropic-version") != anthropicAPIVersion || r.Header.Get("Authorization") != "" {
			t.Error("native gateway received the wrong route or authentication headers")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		switch r.URL.Query().Get("reply") {
		case "redirect":
			http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
		case "error":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, delta+"event: error\ndata: {\"type\":\"error\",\"error\":{\"message\":\"fixture detail "+key+"\"}}\n\n")
		default:
			var body struct {
				Model  string
				Stream bool
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "fixture-model" || !body.Stream {
				t.Error("native gateway received a non-streaming request or the wrong model")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
			_, _ = io.WriteString(w, delta)
			w.(http.Flusher).Flush()
			select {
			case <-firstReceived:
			case <-r.Context().Done():
				return
			}
			_, _ = io.WriteString(w, "data: {\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\" reply\"}}\n\n"+
				"data: {\"type\":\"message_stop\"}\n\n")
		}
	}))
	t.Cleanup(service.Close)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	base := service.URL + "/tenant/native"
	config := Config{BaseURL: base, Model: "fixture-model", APIKey: key, Protocol: ProtocolAnthropic}
	messages := []Message{{Role: "user", Content: "Fixture"}}
	var received []string
	reply, err := Chat(ctx, config, messages, func(text string, _ StreamProgress) {
		received = append(received, text)
		if len(received) == 1 {
			close(firstReceived)
		}
	})
	if err != nil || reply.Text != "native reply" || !slices.Equal(received, []string{"native", " reply"}) {
		t.Fatalf("gateway stream = %q, chunks %q, error %v", reply.Text, received, err)
	}

	config.BaseURL = base + "?reply=error"
	reply, err = Chat(ctx, config, messages, func(string, StreamProgress) {})
	if reply.Text != "native" || !errors.Is(err, errAnthropicStream) || strings.Contains(err.Error(), key) {
		t.Fatalf("gateway stream error = %q, %v", reply.Text, err)
	}

	config.BaseURL = base + "?reply=redirect"
	_, err = Chat(ctx, config, messages, nil)
	var status *StatusError
	if !errors.As(err, &status) || status.StatusCode != http.StatusTemporaryRedirect || redirected.Load() != 0 {
		t.Fatalf("gateway redirect = %v; other origin received %d requests", err, redirected.Load())
	}
}

func TestEffectiveProtocolKeepsLegacyAnthropicEndpoint(t *testing.T) {
	legacy := Config{BaseURL: "http://API.ANTHROPIC.COM:8080/obsolete?tenant=fixture"}
	for _, tc := range []struct {
		protocol  Protocol
		effective Protocol
		want      string
	}{
		{protocol: "", effective: ProtocolAnthropic, want: "https://api.anthropic.com/v1"},
		{protocol: ProtocolAnthropic, effective: ProtocolAnthropic, want: "https://api.anthropic.com/v1"},
		{protocol: ProtocolOpenAI, effective: ProtocolOpenAI, want: "http://API.ANTHROPIC.COM:8080/obsolete"},
	} {
		legacy.Protocol = tc.protocol
		connection, err := normalize(legacy)
		if err != nil || connection.isAnthropic() != (tc.effective == ProtocolAnthropic) ||
			legacy.EffectiveProtocol() != tc.effective || connection.config.Protocol != tc.protocol {
			t.Fatalf("configured protocol %q resolved to %q, %v", tc.protocol, legacy.EffectiveProtocol(), err)
		}
		want := tc.want + "/models"
		if tc.protocol == ProtocolOpenAI {
			want += "?tenant=fixture"
		}
		if got := connection.endpoint("models"); got != want {
			t.Errorf("configured protocol %q resolves models to %q, want %q", tc.protocol, got, want)
		}
	}
	legacy.Protocol = "unknown"
	if _, err := Normalize(legacy); err == nil {
		t.Fatal("accepted an unknown wire protocol")
	}
}
