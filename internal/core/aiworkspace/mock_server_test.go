package aiworkspace

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
)

type mockServer struct {
	URL  string
	Addr string
	host string
}

func (s *mockServer) Close() {}

type inMemoryRouter struct {
	mu       sync.RWMutex
	handlers map[string]http.Handler
}

var (
	mockRouter     = &inMemoryRouter{handlers: make(map[string]http.Handler)}
	mockHostSeq    atomic.Int64
	mockRouterOnce sync.Once
)

func installMockRouter() {
	mockRouterOnce.Do(func() {
		client := *serviceClient
		client.Transport = mockRouter
		serviceClient = &client
	})
}

func newMockServer(t *testing.T, handler http.Handler) *mockServer {
	t.Helper()
	port := 10000 + mockHostSeq.Add(1)
	host := fmt.Sprintf("127.0.0.1:%d", port)
	return newMockHostServer(t, "http", host, handler)
}

func newMockHostServer(t *testing.T, scheme, host string, handler http.Handler) *mockServer {
	t.Helper()
	installMockRouter()
	mockRouter.mu.Lock()
	mockRouter.handlers[host] = handler
	mockRouter.mu.Unlock()
	t.Cleanup(func() {
		mockRouter.mu.Lock()
		delete(mockRouter.handlers, host)
		mockRouter.mu.Unlock()
	})
	return &mockServer{
		URL:  scheme + "://" + host,
		Addr: host,
		host: host,
	}
}

func (r *inMemoryRouter) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Host
	r.mu.RLock()
	handler := r.handlers[host]
	r.mu.RUnlock()
	if handler == nil {
		return nil, fmt.Errorf("mock server not found for host %q", host)
	}

	reqCtx, cancelReq := context.WithCancel(req.Context())
	serverReq := req.Clone(reqCtx)
	if serverReq.Host == "" {
		serverReq.Host = req.URL.Host
	}
	if serverReq.Body == nil {
		serverReq.Body = http.NoBody
	}
	serverReq.RequestURI = serverReq.URL.RequestURI()

	pr, pw := io.Pipe()
	rw := &pipeResponseWriter{
		header:       make(http.Header),
		pw:           pw,
		headersReady: make(chan struct{}),
	}

	go func() {
		defer func() {
			rw.sendHeaders(http.StatusOK)
			_ = pw.Close()
		}()
		handler.ServeHTTP(rw, serverReq)
	}()

	select {
	case <-rw.headersReady:
	case <-reqCtx.Done():
		cancelReq()
		_ = pr.Close()
		return nil, reqCtx.Err()
	}

	rw.mu.Lock()
	status := rw.status
	hdr := rw.header.Clone()
	rw.mu.Unlock()

	stopAfter := context.AfterFunc(req.Context(), func() {
		cancelReq()
		_ = pr.Close()
	})

	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Proto:      "HTTP/1.1",
		ProtoMajor: 1,
		ProtoMinor: 1,
		Header:     hdr,
		Body:       &cancelBody{ReadCloser: pr, cancel: cancelReq, stop: stopAfter},
		Request:    req,
	}, nil
}

type pipeResponseWriter struct {
	mu           sync.Mutex
	header       http.Header
	status       int
	wroteHeader  bool
	pw           *io.PipeWriter
	headersReady chan struct{}
	readyOnce    sync.Once
}

func (w *pipeResponseWriter) Header() http.Header {
	return w.header
}

func (w *pipeResponseWriter) sendHeaders(code int) {
	w.mu.Lock()
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = true
	}
	w.mu.Unlock()
	w.readyOnce.Do(func() { close(w.headersReady) })
}

func (w *pipeResponseWriter) WriteHeader(code int) {
	w.sendHeaders(code)
}

func (w *pipeResponseWriter) Write(p []byte) (int, error) {
	w.sendHeaders(http.StatusOK)
	return w.pw.Write(p)
}

func (w *pipeResponseWriter) Flush() {
	w.sendHeaders(http.StatusOK)
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
	stop   func() bool
}

func (b *cancelBody) Close() error {
	b.stop()
	b.cancel()
	return b.ReadCloser.Close()
}
