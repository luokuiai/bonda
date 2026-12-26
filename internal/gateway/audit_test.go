package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
)

func readAudit(t *testing.T, output *bytes.Buffer) auditEvent {
	t.Helper()
	line := output.String()
	if strings.Count(line, "\n") != 1 || !strings.HasSuffix(line, "\n") || strings.Contains(line, "secret") {
		t.Fatal("expected one redacted audit line")
	}
	var event auditEvent
	decoder := json.NewDecoder(output)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&event); err != nil {
		t.Fatal(err)
	}
	if event.Event != "access" || event.Time.IsZero() || event.RequestID == "" ||
		event.DurationMS < 0 || event.AuthMS < 0 {
		t.Fatalf("invalid event metadata: %+v", event)
	}
	return event
}

func TestAuditDisabled(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/", nil)
	response, wrapped, finish := beginAudit(recorder, request, false)
	ctx := wrapped.Context()
	auditService(ctx, "tool")
	auditAuth(ctx)()
	auditAllow(ctx, identity{user: "alice"})
	finish()
	if response != recorder || wrapped != request || auditRequestID(ctx) != "" || len(response.Header()) != 0 {
		t.Fatal("disabled audit modified the request or response")
	}
}

func TestAuditDecisions(t *testing.T) {
	seen := make(map[string]bool)
	for _, test := range []struct {
		name     string
		service  string
		auth     bool
		status   int
		decision string
	}{
		{"health", "", false, 204, "control"},
		{"unknown route", "", false, 404, "deny"},
		{"no credential", "tool", false, 401, "deny"},
		{"denied", "tool", true, 403, "deny"},
		{"auth failure", "tool", true, 502, "error"},
		{"timeout", "tool", true, 504, "error"},
		{"success", "tool", true, 200, "allow"},
		{"upstream denied", "tool", true, 403, "allow"},
		{"proxy failure", "tool", true, 502, "allow"},
	} {
		t.Run(test.name, func(t *testing.T) {
			var output bytes.Buffer
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest("POST", "https://secret.host/secret-path?secret-query", strings.NewReader("secret-body"))
			request.Header.Set("Authorization", "Bearer secret-token")
			request.Header.Set("Cookie", "session=secret-session")
			request.Header.Set("X-Request-ID", "secret-client")
			request.Header.Set("X-Bonda-User", "secret-user")
			request.Header.Set("X-Bonda-Tenant", "secret-tenant")
			response, wrapped, finish := startAudit(recorder, request, &output)
			ctx := wrapped.Context()
			auditService(ctx, test.service)
			if test.auth {
				end := auditAuth(ctx)
				time.Sleep(time.Millisecond)
				end()
			}
			if test.decision == "allow" {
				auditAllow(ctx, identity{user: "alice", tenant: "团队"})
			}
			response.Header().Add("X-Request-ID", "secret-upstream")
			response.Header().Set("Set-Cookie", "session=secret-response")
			if test.status == 200 {
				_, _ = io.WriteString(response, "secret-data")
			} else {
				response.WriteHeader(test.status)
			}
			response.WriteHeader(500)
			finish()
			event := readAudit(t, &output)
			ids := recorder.Result().Header.Values("X-Request-ID")
			if len(ids) != 1 || ids[0] != event.RequestID || auditRequestID(ctx) != event.RequestID || seen[event.RequestID] {
				t.Fatal("expected one unique gateway request ID")
			}
			seen[event.RequestID] = true
			if event.Method != "POST" || event.Status != test.status || event.Decision != test.decision ||
				event.Service != test.service || (event.AuthMS > 0) != test.auth || event.CloseReason != "" {
				t.Fatalf("unexpected audit event: %+v", event)
			}
			if test.decision == "allow" {
				if event.User != "alice" || event.Tenant != "团队" {
					t.Fatal("missing verified identity")
				}
			} else if event.User != "" || event.Tenant != "" {
				t.Fatal("unexpected identity")
			}
		})
	}
}

func TestAuditConcurrentRechecks(t *testing.T) {
	var output bytes.Buffer
	response, request, finish := startAudit(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil), &output)
	ctx := request.Context()
	initial := auditAuth(ctx)
	time.Sleep(time.Millisecond)
	initial()
	auditAllow(ctx, identity{user: "alice"})
	response.WriteHeader(http.StatusSwitchingProtocols)
	var checks sync.WaitGroup
	release := make(chan struct{})
	for range 8 {
		end := auditAuth(ctx)
		checks.Go(func() {
			<-release
			end()
		})
	}
	close(release)
	finish()
	checks.Wait()
	event := readAudit(t, &output)
	if event.AuthMS < 1 || event.Status != 101 || event.User != "alice" {
		t.Fatalf("unexpected recheck event: %+v", event)
	}
}

func TestAuditFieldBounds(t *testing.T) {
	var output bytes.Buffer
	request := httptest.NewRequest("secret-method", "/", nil)
	_, wrapped, finish := startAudit(httptest.NewRecorder(), request, &output)
	auditService(wrapped.Context(), "secret/path")
	auditAllow(wrapped.Context(), identity{user: strings.Repeat("secret", 1000), tenant: "secret\ninjection"})
	finish()
	event := readAudit(t, &output)
	if event.Method != "OTHER" || event.User != "" || event.Tenant != "" || event.Service != "" || event.Status != 200 {
		t.Fatalf("unexpected audit event: %+v", event)
	}
}

func TestAuditUnsupportedController(t *testing.T) {
	var output bytes.Buffer
	recorder := struct{ http.ResponseWriter }{httptest.NewRecorder()}
	response, _, finish := startAudit(recorder, httptest.NewRequest("GET", "/", nil), &output)
	controller := http.NewResponseController(response)
	if err := controller.Flush(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("unexpected flush result: %v", err)
	}
	if _, _, err := controller.Hijack(); !errors.Is(err, http.ErrNotSupported) {
		t.Fatalf("unexpected hijack result: %v", err)
	}
	response.WriteHeader(http.StatusForbidden)
	finish()
	event := readAudit(t, &output)
	if event.Status != 403 || event.CloseReason != "" {
		t.Fatalf("unsupported operation changed response: %+v", event)
	}
}

type auditFailedFlush struct{ http.ResponseWriter }

func (auditFailedFlush) FlushError() error {
	return io.ErrClosedPipe
}

func TestAuditFailedFlush(t *testing.T) {
	var output bytes.Buffer
	recorder := auditFailedFlush{httptest.NewRecorder()}
	response, _, finish := startAudit(recorder, httptest.NewRequest("GET", "/", nil), &output)
	response.Header().Set("Content-Type", "text/event-stream")
	response.WriteHeader(http.StatusOK)
	if err := http.NewResponseController(response).Flush(); err != io.ErrClosedPipe {
		t.Fatalf("lost flush error: %v", err)
	}
	finish()
	event := readAudit(t, &output)
	if event.Status != 200 || event.CloseReason != "write_error" {
		t.Fatalf("unexpected failure event: %+v", event)
	}
}

func TestAuditStream(t *testing.T) {
	for _, reason := range []string{"completed", "canceled", "aborted"} {
		t.Run(reason, func(t *testing.T) {
			var output bytes.Buffer
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			recorder := httptest.NewRecorder()
			request := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
			response, wrapped, finish := startAudit(recorder, request, &output)
			auditAllow(wrapped.Context(), identity{user: "alice"})
			func() {
				defer func() {
					if failure := recover(); failure != nil && (reason != "aborted" || failure != http.ErrAbortHandler) {
						panic(failure)
					} else if reason == "aborted" && failure == nil {
						t.Fatal("lost proxy abort")
					}
				}()
				defer finish()
				response.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
				if err := http.NewResponseController(response).Flush(); err != nil {
					t.Fatal(err)
				}
				_, _ = io.WriteString(response, "secret-message")
				if !recorder.Flushed || recorder.Body.String() != "secret-message" || output.Len() != 0 {
					t.Fatal("stream was buffered or audit ended early")
				}
				switch reason {
				case "canceled":
					cancel()
				case "aborted":
					panic(http.ErrAbortHandler)
				}
			}()
			event := readAudit(t, &output)
			if event.Status != 200 || event.CloseReason != reason || event.Decision != "allow" {
				t.Fatalf("unexpected stream event: %+v", event)
			}
		})
	}
}

func TestAuditProtocolSwitch(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Upgrade") != "websocket" {
			t.Error("missing WebSocket upgrade")
		}
		response.Header().Set("Connection", "Upgrade")
		response.Header().Set("Upgrade", "websocket")
		response.Header().Set("Sec-WebSocket-Accept", "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=")
		response.WriteHeader(http.StatusSwitchingProtocols)
		connection, buffer, err := http.NewResponseController(response).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer connection.Close()
		if err := buffer.Flush(); err != nil {
			t.Error(err)
		}
	}))
	defer backend.Close()
	ctx, err := caddy.ProvisionContext(&caddy.Config{})
	if err != nil {
		t.Fatal(err)
	}
	proxy := reverseproxy.Handler{Upstreams: reverseproxy.UpstreamPool{{Dial: backend.Listener.Addr().String()}}}
	if err := proxy.Provision(ctx); err != nil {
		t.Fatal(err)
	}
	defer proxy.Cleanup()
	var output bytes.Buffer
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer close(done)
		response, request, finish := startAudit(response, request, &output)
		defer finish()
		auditAllow(request.Context(), identity{user: "alice"})
		controller := http.NewResponseController(response)
		deadline := time.Now().Add(5 * time.Second)
		for _, err := range []error{controller.SetReadDeadline(deadline), controller.SetWriteDeadline(deadline), controller.EnableFullDuplex()} {
			if err != nil {
				t.Error(err)
				return
			}
		}
		response.WriteHeader(http.StatusEarlyHints)
		request = caddyhttp.PrepareRequest(request, caddy.NewReplacer(), response, new(caddyhttp.Server))
		if err := proxy.ServeHTTP(response, request, nil); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 5 * time.Second
	request, err := http.NewRequestWithContext(t.Context(), "GET", server.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Connection", "Upgrade")
	request.Header.Set("Upgrade", "websocket")
	request.Header.Set("Sec-WebSocket-Version", "13")
	request.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	result, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	result.Body.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Caddy did not finish the WebSocket upgrade")
	}
	event := readAudit(t, &output)
	if result.StatusCode != 101 || event.Status != 101 || (event.CloseReason != "completed" && event.CloseReason != "canceled") ||
		result.Header.Get("X-Request-ID") != event.RequestID {
		t.Fatalf("unexpected protocol switch: %+v", event)
	}
}
