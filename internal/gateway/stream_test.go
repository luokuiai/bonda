package gateway

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

const streamOrigin = "https://admin.example.com"

func websocketHeaders() http.Header {
	headers := make(http.Header)
	headers.Set("Origin", streamOrigin)
	headers.Set("Connection", "keep-alive, Upgrade, X-WEBAUTH-USER")
	headers.Set("Upgrade", "WebSocket")
	headers.Set("Sec-WebSocket-Version", "13")
	headers.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	return headers
}

func TestStreamRequest(t *testing.T) {
	cfg := streamConfig{WebSocket: true}
	origins := []string{streamOrigin}
	for _, test := range []struct {
		method, name, value string
		want                int
	}{
		{"GET", "Upgrade", "websocket", 204},
		{"CONNECT", "Upgrade", "websocket", 501},
		{"POST", "Upgrade", "websocket", 400},
		{"GET", "Upgrade", "h2c", 501},
		{"GET", "Origin", "", 403},
		{"GET", "Origin", "https://other.example.com", 403},
		{"GET", "Connection", "not-upgrade", 400},
		{"GET", "Sec-WebSocket-Version", "8", 400},
		{"GET", "Sec-WebSocket-Key", "bad", 400},
	} {
		request := httptest.NewRequest(test.method, "/", nil)
		request.Header = websocketHeaders()
		request.Header.Set(test.name, test.value)
		if got := streamRequestStatus(request, cfg, origins); got != test.want {
			t.Errorf("%s %s=%q: got %d, want %d", test.method, test.name, test.value, got, test.want)
		}
	}
}

func TestStreamGuard(t *testing.T) {
	if (streamConfig{Recheck: -time.Second}).validate() == nil {
		t.Fatal("negative interval accepted")
	}
	synctest.Test(t, func(t *testing.T) {
		var checks, watches atomic.Int32
		check := func(context.Context) bool {
			return checks.Add(1) == 1
		}
		watch := func(func()) func() {
			watches.Add(1)
			return func() { watches.Add(-1) }
		}
		request := httptest.NewRequest("GET", "/", nil)
		request.Header.Set("Accept", "text/event-stream")
		request, stop := withStreamGuard(request, streamConfig{SSE: true}, check, watch, time.Time{})
		defer stop()
		response := &http.Response{Request: request, StatusCode: 200, Header: make(http.Header), Body: http.NoBody}
		if err := guardStreamResponse(response); err != nil {
			t.Fatal(err)
		}
		response.Header.Set("Content-Type", "text/event-stream")
		response.StatusCode = http.StatusNoContent
		if err := guardStreamResponse(response); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if watches.Load() != 0 || checks.Load() != 0 {
			t.Fatal("ordinary response started monitoring")
		}
		response.StatusCode = http.StatusOK
		if err := guardStreamResponse(response); err != nil {
			t.Fatal(err)
		}
		for count := int32(0); count <= 2; count++ {
			synctest.Wait()
			done := count == 2
			if checks.Load() != count || (request.Context().Err() != nil) != done || (watches.Load() == 0) != done {
				t.Fatalf("minute %d: checks=%d watches=%d err=%v", count, checks.Load(), watches.Load(), request.Context().Err())
			}
			time.Sleep(time.Minute)
		}
	})
}

func TestStreamExpiryInterruptsCheck(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		interrupted := false
		check := func(ctx context.Context) bool {
			<-ctx.Done()
			interrupted = true
			return false
		}
		cfg := streamConfig{SSE: true, Recheck: time.Second}
		request, stop := withStreamGuard(httptest.NewRequest("GET", "/", nil), cfg, check, nil, time.Now().Add(2*time.Second))
		defer stop()
		headers := http.Header{"Content-Type": {"text/event-stream"}}
		if err := guardStreamResponse(&http.Response{Request: request, StatusCode: 200, Header: headers, Body: http.NoBody}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !interrupted || request.Context().Err() == nil {
			t.Fatal("expiry did not interrupt reauthorization")
		}
	})
}

func TestStreamRejectStaleOrInvalidResponse(t *testing.T) {
	request := httptest.NewRequest("GET", "/", nil)
	request.Header = websocketHeaders()
	watch := func(cancel func()) func() {
		cancel()
		return nil
	}
	cfg := streamConfig{WebSocket: true, SSE: true}
	request, stop := withStreamGuard(request, cfg, func(context.Context) bool { return true }, watch, time.Time{})
	defer stop()
	backend, peer := net.Pipe()
	defer backend.Close()
	defer peer.Close()
	response := &http.Response{Request: request, StatusCode: 101, Header: websocketHeaders(), Body: backend}
	response.Header.Set("Sec-WebSocket-Accept", "bogus")
	if guardStreamResponse(response) == nil || request.Context().Err() != nil {
		t.Fatal("invalid upgrade was accepted or started monitoring")
	}
	response.StatusCode = 200
	response.Body = http.NoBody
	response.Header["Content-Type"] = []string{"application/json", "text/event-stream"}
	if guardStreamResponse(response) == nil || request.Context().Err() != nil {
		t.Fatal("ambiguous response started monitoring")
	}
	response.Header.Set("Content-Type", "text/event-stream")
	if guardStreamResponse(response) == nil || request.Context().Err() == nil {
		t.Fatal("session revoked before response was accepted")
	}
}

func TestStreamDetachedSSE(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		request, stop := withStreamGuard(httptest.NewRequest("GET", "/", nil), streamConfig{SSE: true},
			func(context.Context) bool { return true }, nil, time.Time{})
		defer stop()
		reader, writer := io.Pipe()
		defer writer.Close()
		response := &http.Response{
			Request:    request.WithContext(context.WithoutCancel(request.Context())),
			StatusCode: 200,
			Header:     http.Header{"Content-Type": {"text/event-stream"}},
			Body:       reader,
		}
		if err := guardStreamResponse(response); err != nil {
			t.Fatal(err)
		}
		stop()
		synctest.Wait()
		if _, err := response.Body.Read(make([]byte, 1)); err != io.ErrClosedPipe {
			t.Fatalf("detached body still open: %v", err)
		}
	})
}
