package gateway

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func startStreamGateway(t *testing.T, config string, auth, tool http.HandlerFunc) string {
	t.Helper()
	authorizer := httptest.NewServer(auth)
	t.Cleanup(authorizer.Close)
	upstream := httptest.NewServer(tool)
	t.Cleanup(upstream.Close)
	return startGateway(t, fmt.Sprintf(config, authorizer.URL, upstream.URL, upstream.URL))
}

func waitStreamSignal(t *testing.T, signal <-chan struct{}, name string) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for %s", name)
	}
}

func checkStreamHeaders(t *testing.T, request *http.Request) {
	t.Helper()
	if request.Header.Get("X-WEBAUTH-USER") != "alice" {
		t.Error("missing trusted identity")
	}
	for _, name := range []string{"Cookie", "Authorization", "X-Auth-Token", "X-Acting-Tenant-Id", "X-Bonda-Service"} {
		if request.Header.Get(name) != "" {
			t.Errorf("tool received %s", name)
		}
	}
}

func TestStreamWebSocket(t *testing.T) {
	var changed atomic.Bool
	closed := make(chan struct{})
	auth := func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Cookie") != "SESSION=business" {
			t.Error("incorrect authorization cookie")
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "acme")
		if changed.Load() {
			response.Header().Set("X-Bonda-Tenant", "other")
		}
		response.WriteHeader(204)
	}
	tool := func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/grafana/events" {
			response.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(response, "data: secret\n\n")
			return
		}
		if request.URL.Path != "/grafana/socket" {
			t.Errorf("unexpected tool access %s", request.URL.Path)
			return
		}
		checkStreamHeaders(t, request)
		if request.Proto != "HTTP/1.1" || !websocketUpgrade(request.Header) ||
			request.Header.Get("Sec-WebSocket-Key") != websocketHeaders().Get("Sec-WebSocket-Key") ||
			request.Header.Get("Sec-WebSocket-Version") != "13" || request.Header.Get("Origin") != streamOrigin {
			t.Error("invalid upstream WebSocket handshake")
		}
		conn, buffer, err := http.NewResponseController(response).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: websocket\r\n"+
			"Sec-WebSocket-Accept: s3pPLMBiTxaQ9kYGzzhZRbK+xOo=\r\nSet-Cookie: tool=secret\r\nAccess-Control-Allow-Origin: *\r\n\r\n")
		frame := make([]byte, 8)
		if _, err := io.ReadFull(buffer, frame); err != nil || string(frame) != "\x81\x82\x01\x02\x03\x04ik" {
			t.Errorf("masked frame %x: %v", frame, err)
			return
		}
		io.WriteString(conn, "\x81\x02ok")
		if _, err := buffer.ReadByte(); err == io.EOF {
			close(closed)
		} else {
			t.Errorf("expected upstream EOF, got %v", err)
		}
	}
	config := strings.Replace(testConfig, "header, name: X-Auth-Token", "cookie, name: SESSION", 1)
	config = strings.Replace(config, "  grafana:", "  grafana:\n    streams: {webSocket: true, recheck: 50ms}", 1)
	base := startStreamGateway(t, config, auth, tool)
	events, err := http.NewRequest("GET", base+"/grafana/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	events.Host = "admin.example.com"
	events.Header.Set("Cookie", "SESSION=business")
	client := http.Client{Timeout: 3 * time.Second}
	denied, err := client.Do(events)
	if err != nil {
		t.Fatal(err)
	}
	denied.Body.Close()
	if denied.StatusCode != 502 {
		t.Fatalf("disabled SSE returned %d", denied.StatusCode)
	}
	for _, test := range []struct {
		path, origin, cookie string
		want                 int
	}{
		{"/socket", streamOrigin, "SESSION=business", 501},
		{"/grafana/socket", "https://other.example.com", "SESSION=business", 403},
		{"/grafana/socket", streamOrigin, "", 401},
		{"/grafana/socket", streamOrigin, "SESSION=business; other=private", 101},
	} {
		request, err := http.NewRequest("GET", base+test.path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "admin.example.com"
		request.Header = websocketHeaders()
		request.Header.Set("Cookie", test.cookie)
		request.Header.Set("Origin", test.origin)
		request.Header.Set("Authorization", "private")
		request.Header.Set("X-WEBAUTH-USER", "mallory")
		conn, err := net.DialTimeout("tcp", request.URL.Host, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(4 * time.Second))
		if err := request.Write(conn); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(conn)
		response, err := http.ReadResponse(reader, request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != test.want {
			t.Fatalf("%s: got %d, want %d", test.path, response.StatusCode, test.want)
		}
		if test.want != 101 {
			continue
		}
		if !websocketUpgrade(response.Header) || response.Header.Get("Sec-WebSocket-Accept") != "s3pPLMBiTxaQ9kYGzzhZRbK+xOo=" ||
			response.Header.Get("Set-Cookie") != "" || response.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("invalid client handshake")
		}
		if _, err := io.WriteString(conn, "\x81\x82\x01\x02\x03\x04ik"); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 4)
		if _, err := io.ReadFull(reader, reply); err != nil || string(reply) != "\x81\x02ok" {
			t.Fatalf("WebSocket reply %x: %v", reply, err)
		}
		changed.Store(true)
		waitStreamSignal(t, closed, "WebSocket upstream close on tenant change")
		if _, err := reader.ReadByte(); err != io.EOF {
			t.Fatalf("expected downstream EOF, got %v", err)
		}
	}
}

func TestStreamSSE(t *testing.T) {
	var checks atomic.Int32
	checking, canceled, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	auth := func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Auth-Token") != "token" || request.Header.Get("X-Acting-Tenant-Id") != "acme" ||
			request.Header.Get("Cookie") != "" || request.Header.Get("X-Forwarded-Method") != "GET" {
			t.Error("incorrect authorization headers")
		}
		if request.Header.Get("X-Forwarded-Uri") == "/grafana/events" && checks.Add(1) == 2 {
			close(checking)
			<-request.Context().Done()
			close(canceled)
			return
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "acme")
		response.WriteHeader(204)
	}
	tool := func(response http.ResponseWriter, request *http.Request) {
		checkStreamHeaders(t, request)
		response.Header().Set("Content-Type", "Text/Event-Stream; charset=utf-8")
		response.Header().Set("Set-Cookie", "tool=secret")
		response.Header().Set("Access-Control-Allow-Origin", "*")
		io.WriteString(response, "data: ready\n\n")
		http.NewResponseController(response).Flush()
		<-request.Context().Done()
		close(closed)
	}
	config := strings.Replace(testConfig, "  grafana:", "  grafana:\n    streams: {sse: true, recheck: 50ms}", 1)
	config = strings.Replace(config, "timeout: 1s", "timeout: 10s", 1)
	base := startStreamGateway(t, config, auth, tool)
	const control = "/_bonda/api/v1/services/grafana/session"
	send := func(method, path, cookie string, want int) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "admin.example.com"
		request.Header.Set("Origin", streamOrigin)
		request.Header.Set("Cookie", cookie)
		request.Header.Set("X-Auth-Token", "token")
		request.Header.Set("X-Acting-Tenant-Id", "acme")
		request.Header.Set("X-WEBAUTH-USER", "mallory")
		client := http.Client{Timeout: 6 * time.Second}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		if response.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, response.StatusCode, want)
		}
		return response
	}
	created := send("POST", control, "", 204)
	key := created.Cookies()[0].Value
	cookie := cookiePrefix + "grafana=" + key
	response := send("GET", "/grafana/events?filter=private", cookie, 200)
	if len(response.Cookies()) != 0 || response.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unsafe event stream response headers")
	}
	event := make([]byte, len("data: ready\n\n"))
	if _, err := io.ReadFull(response.Body, event); err != nil || string(event) != "data: ready\n\n" {
		t.Fatalf("first event %q: %v", event, err)
	}
	waitStreamSignal(t, checking, "SSE recheck")
	send("DELETE", control, cookie, 204)
	waitStreamSignal(t, canceled, "authorization cancellation")
	waitStreamSignal(t, closed, "SSE upstream close")
	if count, err := response.Body.Read(event); count != 0 || err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected SSE disconnect, got %d bytes, %v", count, err)
	}
}
