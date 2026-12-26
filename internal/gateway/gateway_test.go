package gateway

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/caddyserver/caddy/v2"
)

const testConfig = `
auth:
  url: %s/check/v2/?fixed=1
  method: POST
  timeout: 1s
  credential: {type: header, name: X-Auth-Token}
  contextHeaders: [X-Acting-Tenant-Id]
  tenantRequired: true
session:
  allowedOrigins: [https://admin.example.com]
services:
  grafana:
    host: admin.example.com
    path: /grafana/
    upstream: %s
    mode: auth_proxy
    identityHeader: X-WEBAUTH-USER
  dbx:
    host: admin.example.com
    path: /
    upstream: %s
    mode: gateway_only
`

func writeConfig(t *testing.T, contents string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "bonda.yaml")
	if err := os.WriteFile(file, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestConfig(t *testing.T) {
	if _, err := loadConfig("../../bonda.example.yaml"); err != nil {
		t.Fatal(err)
	}
	valid := fmt.Sprintf(testConfig, "https://auth.example.com", "http://grafana:3000", "http://dbx:4224")
	cfg, err := loadConfig(writeConfig(t, valid))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.match("admin.example.com", "/grafana/api") != "grafana" || cfg.match("admin.example.com", "/grafana2/") != "dbx" {
		t.Fatal("incorrect prefix match")
	}
	for _, replacement := range [][2]string{
		{"timeout:", "typo:"}, {"X-Acting-Tenant-Id", "X-Bonda-User"},
		{"X-Acting-Tenant-Id", "x-auth-token"}, {"X-WEBAUTH-USER", "X-Auth-Token"},
		{"/grafana/", "/"}, {"/grafana/", "/_bonda/"}, {"/grafana/", "/./"},
		{"/grafana/", "/grafana/\n    stripPrefix: invalid"},
		{"gateway_only", "passthrough"}, {"http://dbx:4224", "http://user@dbx:4224"},
		{"https://auth.example.com", "file:///local"}, {"1s", "0s"},
	} {
		if _, err := loadConfig(writeConfig(t, strings.ReplaceAll(valid, replacement[0], replacement[1]))); err == nil {
			t.Errorf("accepted %v", replacement)
		}
	}
}

func TestCookieModeSkipsSessionStore(t *testing.T) {
	ctx, err := caddy.ProvisionContext(&caddy.Config{})
	if err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf(testConfig, "https://auth.example.com", "http://reports:8080", "http://files:8080")
	for _, driver := range []string{"memory", "redis"} {
		t.Run(driver, func(t *testing.T) {
			config := strings.Replace(base, "session:", "session:\n  driver: "+driver, 1)
			if driver == "redis" {
				if _, err := loadConfig(writeConfig(t, config)); err == nil {
					t.Fatal("header mode accepted missing Redis settings")
				}
			}
			config = strings.Replace(config, "header, name: X-Auth-Token", "cookie, name: SESSION", 1)
			gateway := handler{File: writeConfig(t, config)}
			if err := gateway.Provision(ctx); err != nil {
				t.Fatal(err)
			}
			defer gateway.Cleanup()
			if gateway.store != nil {
				t.Fatal("cookie mode initialized a gateway session store")
			}
			response := httptest.NewRecorder()
			gateway.control(response, httptest.NewRequest(http.MethodPost, sessionPath, nil), "admin.example.com")
			if response.Code != http.StatusNotFound {
				t.Fatalf("cookie mode session endpoint returned %d", response.Code)
			}
		})
	}
}

func TestRevokeDuringAuthorization(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		close(started)
		<-release
		response.Header().Set("X-Bonda-User", "alice")
		response.WriteHeader(204)
	}))
	defer auth.Close()
	var cfg config
	cfg.Auth.URL = auth.URL
	cfg.Auth.Method = "GET"
	cfg.Auth.Credential.Type = "header"
	store := newSessions(time.Minute)
	gateway := handler{cfg: &cfg, store: store, client: auth.Client()}
	key := store.create("grafana", http.Header{"X-Auth-Token": {"token"}}, identity{user: "alice"})
	request := httptest.NewRequest("GET", "/grafana/", nil)
	request.AddCookie(&http.Cookie{Name: cookiePrefix + "grafana", Value: key})
	request.AddCookie(&http.Cookie{Name: cookiePrefix + "dbx", Value: key})
	if store.lookup(request, "dbx") != nil {
		t.Fatal("session reused across services")
	}
	result := make(chan int, 1)
	go func() {
		_, status := gateway.access(request, "grafana")
		result <- status
	}()
	<-started
	store.remove(store.lookup(request, "grafana"))
	close(release)
	if status := <-result; status != 401 {
		t.Fatalf("revoked access returned %d", status)
	}
}

func TestExpiredSession(t *testing.T) {
	store := newSessions(time.Nanosecond)
	key := store.create("dbx", nil, identity{})
	request := httptest.NewRequest("GET", "/", nil)
	request.AddCookie(&http.Cookie{Name: cookiePrefix + "dbx", Value: key})
	if store.lookup(request, "dbx") != nil {
		t.Fatal("expired session accepted")
	}
}

func TestSharedHost(t *testing.T) {
	t.Run("preserve", func(t *testing.T) { testSharedHost(t, false) })
	t.Run("mixed", func(t *testing.T) { testSharedHost(t, true) })
}

func testSharedHost(t *testing.T, strip bool) {
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		id := request.Header.Get("X-Bonda-Service")
		path := request.Header.Get("X-Forwarded-Uri")
		if request.Header.Get("X-Auth-Token") != id+"-token" ||
			!strings.HasPrefix(path, "/apps/"+id+"/") || strings.Contains(path, "?") ||
			request.Header.Get("X-Forwarded-Prefix") != "" {
			t.Error("authorization used another service's credentials or path")
			response.WriteHeader(http.StatusForbidden)
			return
		}
		if path == "/apps/reports/denied" {
			response.WriteHeader(http.StatusForbidden)
			return
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.WriteHeader(http.StatusNoContent)
	}))
	defer auth.Close()

	example, err := os.ReadFile("../../bonda.header.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	config := strings.Replace(string(example), "https://auth.example.com", auth.URL, 1)
	if !strip {
		config = strings.Replace(config, "stripPrefix: true", "stripPrefix: false", 1)
	}
	for _, id := range []string{"reports", "files"} {
		tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.Header.Get("Cookie") != "" || request.Header.Get("X-Auth-Token") != "" {
				t.Error("browser credentials reached the app")
			}
			prefix := ""
			if strip && id == "reports" {
				prefix = "/apps/reports"
			}
			if request.Header.Get("X-Forwarded-Prefix") != prefix {
				t.Error("unexpected forwarded prefix")
			}
			switch prefix + request.URL.Path {
			case "/apps/reports/denied":
				t.Error("denied request reached the app")
			case "/apps/reports/redirect":
				response.Header().Set("Location", "/apps/files/")
				response.WriteHeader(http.StatusFound)
				return
			case "/apps/reports/views/list":
				response.Header().Set("Location", "detail?id=2#row")
				response.WriteHeader(http.StatusTemporaryRedirect)
				return
			case "/apps/reports/submit":
				body, err := io.ReadAll(request.Body)
				if err != nil || request.Method != "POST" || string(body) != "payload" {
					t.Error("upstream request lost its method or body")
				}
			}
			response.Header().Set("X-Test-App", id)
			response.Header().Set("X-Test-Path", request.RequestURI)
		}))
		t.Cleanup(tool.Close)
		config = strings.Replace(config, "http://"+id+":8080", tool.URL, 1)
	}
	base := startGateway(t, config)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var cookies []*http.Cookie
	send := func(method, path, token string, status int) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+path, strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "admin.example.com"
		request.Header.Set("Origin", "https://admin.example.com")
		request.Header.Set("X-Forwarded-Prefix", "/forged")
		request.Header.Set("Referer", "https://admin.example.com/apps/reports/")
		if token != "" {
			request.Header.Set("X-Auth-Token", token)
		}
		for _, cookie := range cookies {
			request.AddCookie(cookie)
		}
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("%s %s: got %d, want %d", method, path, response.StatusCode, status)
		}
		return response
	}
	for _, id := range []string{"reports", "files"} {
		created := send("POST", "/_bonda/api/v1/services/"+id+"/session", id+"-token", 204)
		cookies = append(cookies, created.Cookies()...)
	}
	for _, id := range []string{"reports", "files"} {
		for _, suffix := range []string{"", "assets/app.js", "api/list?page=1", "apps/reports/a%20b%2B%41?tag=x&tag=y"} {
			path := "/apps/" + id + "/" + suffix
			response := send("GET", path, "", 200)
			want := path
			if strip && id == "reports" {
				want = "/" + suffix
			}
			if response.Header.Get("X-Test-App") != id || response.Header.Get("X-Test-Path") != want {
				t.Fatalf("incorrect routing for %s", path)
			}
		}
	}
	send("POST", "/apps/reports/submit", "", 200)
	send("GET", "/assets/app.js", "", 404)
	send("GET", "/api/list", "", 404)
	send("GET", "/apps/reports2/", "", 404)
	if response := send("GET", "/apps/reports/redirect", "", 502); response.Header.Get("Location") != "" {
		t.Error("unsafe redirect exposed")
	}
	if strip {
		response := send("GET", "/apps/reports/views/list", "", 307)
		if response.Header.Get("Location") != "/apps/reports/views/detail?id=2#row" {
			t.Error("incorrect relative redirect")
		}
	} else {
		send("GET", "/apps/reports/views/list", "", 502)
	}
	send("DELETE", "/_bonda/api/v1/services/reports/session", "", 204)
	send("GET", "/apps/reports/", "", 401)
	send("GET", "/apps/files/", "", 200)
	created := send("POST", "/_bonda/api/v1/services/reports/session", "reports-token", 204)
	cookies[0] = created.Cookies()[0]
	send("GET", "/apps/reports/denied", "", 403)
	send("GET", "/apps/reports/", "", 401)
}

func TestRedirectMapping(t *testing.T) {
	const host = "admin.example.com"
	cfg := &config{Services: map[string]service{
		"root":    {Host: host, Path: "/", StripPrefix: true},
		"reports": {Host: host, Path: "/apps/reports/", StripPrefix: true},
		"files":   {Host: host, Path: "/apps/files/"},
		"private": {Host: host, Path: "/apps/reports/private/"},
	}}
	transport := toolTransport{cfg: cfg, id: "reports", target: &url.URL{Scheme: "http", Host: "reports:80"}}
	request := &url.URL{Path: "/views/list", RawQuery: "page=2"}
	for raw, want := range map[string]string{
		"/":                           "/apps/reports/",
		"/login?next=home#form":       "/apps/reports/login?next=home#form",
		"http://reports:80/login":     "/apps/reports/login",
		"http://reports":              "/apps/reports/",
		"/apps/reports/login":         "/apps/reports/login",
		"detail%20a%41?id=2#row":      "/apps/reports/views/detail%20a%41?id=2#row",
		"?page=3":                     "/apps/reports/views/list?page=3",
		"#row":                        "/apps/reports/views/list?page=2#row",
		"//reports/login":             "",
		"http://reports:81/login":     "",
		"https://reports/login":       "",
		"http://user@reports/login":   "",
		"http://other/login":          "",
		"javascript:alert(1)":         "",
		"/apps/files/login":           "",
		"/private/login":              "",
		"/apps/reports/private/login": "",
		"/_bonda/control":             "",
		"/healthz":                    "",
		"../login":                    "",
		"/%2e%2e/login":               "",
		"/%2flogin":                   "",
		"/%5clogin":                   "",
		"/bad%":                       "",
		"":                            "",
	} {
		headers := http.Header{"Location": {raw}}
		ok := transport.mapLocation(request, headers)
		if ok != (want != "") || ok && headers.Get("Location") != want {
			t.Errorf("%q mapped to %q (allowed %t), want %q", raw, headers.Get("Location"), ok, want)
		}
	}
	if transport.mapLocation(request, http.Header{"Location": {"/login", "/logout"}}) {
		t.Error("accepted multiple locations")
	}
	transport.id = "root"
	headers := http.Header{"Location": {"detail"}}
	if !transport.mapLocation(request, headers) || headers.Get("Location") != "/views/detail" {
		t.Error("root route changed redirect path")
	}
}

func TestRejectAmbiguousCredentials(t *testing.T) {
	var cfg config
	cfg.Auth.Credential.Type = "header"
	cfg.Auth.Credential.Name = "X-Auth-Token"
	cfg.Auth.ContextHeaders = []string{"X-Acting-Tenant-Id"}
	for _, headers := range []http.Header{
		{"X-Auth-Token": {"one", "two"}},
		{"X-Auth-Token": {"one,two"}},
		{"X-Auth-Token": {"one"}, "X-Acting-Tenant-Id": {"one", "two"}},
	} {
		if _, status := cfg.credentials(&http.Request{Header: headers}); status != http.StatusBadRequest {
			t.Fatalf("ambiguous header returned %d", status)
		}
	}
	cfg.Auth.Credential.Type = "cookie"
	cfg.Auth.Credential.Name = "SESSION"
	request := httptest.NewRequest("GET", "/", nil)
	request.Header.Set("Cookie", "SESSION=one; SESSION=two")
	if _, status := cfg.credentials(request); status != http.StatusBadRequest {
		t.Fatalf("ambiguous cookie returned %d", status)
	}
}

func startGateway(t *testing.T, contents string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	if err := Start(address, writeConfig(t, contents)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := caddy.Stop(); err != nil {
			t.Error(err)
		}
	})
	return "http://" + address
}

func TestGateway(t *testing.T) {
	var authCalls, toolCalls atomic.Int32
	var tenant atomic.Value
	tenant.Store("acme")
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		authCalls.Add(1)
		headers := request.Header
		if request.Method != "POST" || request.RequestURI != "/check/v2/?fixed=1" ||
			request.ContentLength != 0 || headers.Get("X-Auth-Token") != "token" ||
			headers.Get("X-Acting-Tenant-Id") != "acme" || headers.Get("Cookie") != "" ||
			headers.Get("X-Bonda-Service") != "grafana" || headers.Get("X-Bonda-Action") != "access" {
			t.Error("incorrect authorization request")
		}
		switch headers.Get("X-Forwarded-Uri") {
		case "/grafana/":
			if headers.Get("X-Forwarded-Method") != "GET" {
				t.Error("expected entry GET")
			}
		case "/grafana/query":
			if headers.Get("X-Forwarded-Method") != "POST" {
				t.Error("expected query POST")
			}
		default:
			t.Error("unexpected authorization path")
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", tenant.Load().(string))
		response.Header().Set("Set-Cookie", "auth=secret")
		response.WriteHeader(204)
	}))
	defer auth.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		toolCalls.Add(1)
		body, _ := io.ReadAll(request.Body)
		if request.RequestURI != "/grafana/query?limit=2" || string(body) != "payload" ||
			request.Header.Get("X-WEBAUTH-USER") != "alice" {
			t.Error("incorrect tool request")
		}
		for _, key := range []string{"X-Auth-Token", "Authorization", "Cookie", "X-Acting-Tenant-Id", "X-Bonda-Service"} {
			if request.Header.Get(key) != "" {
				t.Errorf("unexpected header %s", key)
			}
		}
		response.Header().Set("Set-Cookie", "__Host-bonda-grafana=invalid")
		response.Header().Set("Access-Control-Allow-Origin", "*")
		response.WriteHeader(201)
	}))
	defer tool.Close()
	base := startGateway(t, fmt.Sprintf(testConfig, auth.URL, tool.URL, tool.URL))
	const control = "/_bonda/api/v1/services/grafana/session"
	const query = "/grafana/query?limit=2"
	const trusted = "https://admin.example.com"
	unknown, err := http.Get(base + query)
	if err != nil {
		t.Fatal(err)
	}
	unknown.Body.Close()
	if unknown.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown host returned %d", unknown.StatusCode)
	}
	send := func(method, path, origin, cookie string, want int) *http.Response {
		t.Helper()
		request, err := http.NewRequest(method, base+path, strings.NewReader("payload"))
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "admin.example.com"
		request.Header.Set("Origin", origin)
		request.Header.Set("X-Auth-Token", "token")
		request.Header.Set("X-Acting-Tenant-Id", "acme")
		request.Header.Set("X-WEBAUTH-USER", "mallory")
		request.Header.Set("X-Bonda-Service", "dbx")
		request.Header.Set("Authorization", "forged")
		request.Header.Set("Cookie", "other=secret; __Host-bonda-grafana="+cookie)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != want {
			t.Fatalf("%s %s: got %d, want %d", method, path, response.StatusCode, want)
		}
		return response
	}
	send("GET", "/healthz", "", "", 204)
	send("GET", "/_bonda/unknown", "", "", 404)
	send("GET", "/grafana%2fquery", "", "", 400)
	send("POST", control, "https://evil.example.com", "", 403)
	preflight := send("OPTIONS", control, trusted, "", 204)
	if preflight.Header.Get("Access-Control-Allow-Headers") != "X-Auth-Token, X-Acting-Tenant-Id" ||
		preflight.Header.Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("wrong preflight headers")
	}
	send("POST", query, trusted, "", 401)
	created := send("POST", control, trusted, "", 204)
	cookies := created.Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode ||
		cookies[0].Path != "/" || cookies[0].MaxAge != 1800 || cookies[0].Name != cookiePrefix+"grafana" ||
		created.Header.Get("Access-Control-Allow-Origin") != trusted {
		t.Fatal("invalid session response")
	}
	key := cookies[0].Value
	send("POST", query, "", key, 403)
	for range 2 {
		result := send("POST", query, trusted, key, 201)
		if len(result.Cookies()) != 0 || result.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Fatal("tool response overwrote gateway policy")
		}
	}
	key2 := send("POST", control, trusted, key, 204).Cookies()[0].Value
	send("POST", query, trusted, key, 401)
	send("DELETE", control, trusted, key2, 204)
	send("DELETE", control, trusted, key2, 204)
	send("POST", query, trusted, key2, 401)
	key3 := send("POST", control, trusted, "", 204).Cookies()[0].Value
	tenant.Store("changed")
	send("POST", query, trusted, key3, 403)
	send("POST", query, trusted, key3, 401)
	if authCalls.Load() != 6 || toolCalls.Load() != 2 {
		t.Fatalf("auth calls %d, tool calls %d", authCalls.Load(), toolCalls.Load())
	}
}

func TestCookieAuthorization(t *testing.T) {
	var calls atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Cookie") != "SESSION=business" {
			t.Error("incorrect business cookie")
		}
		response.Header().Add("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "acme")
		switch request.Header.Get("X-Forwarded-Uri") {
		case "/redirect":
			response.Header().Set("Location", "/ok")
			response.WriteHeader(302)
		case "/duplicate":
			response.Header().Add("X-Bonda-User", "bob")
			response.WriteHeader(204)
		case "/missing":
			response.Header().Del("X-Bonda-User")
			response.WriteHeader(204)
		case "/tenant":
			response.Header().Del("X-Bonda-Tenant")
			response.WriteHeader(204)
		case "/timeout":
			<-request.Context().Done()
		case "/denied":
			response.WriteHeader(403)
		case "/invalid":
			response.WriteHeader(401)
		case "/failure":
			response.WriteHeader(500)
		case "/json":
			response.WriteHeader(200)
		default:
			response.WriteHeader(204)
		}
	}))
	defer auth.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		calls.Add(1)
		if request.Header.Get("Cookie") != "" || request.Header.Get("X-WEBAUTH-USER") != "" || request.Header.Get("X-Forwarded-Prefix") != "" {
			t.Error("unexpected identity")
		}
		if request.URL.Path == "/external" {
			response.Header().Set("Location", "https://internal.example.com")
			response.WriteHeader(302)
		}
	}))
	defer tool.Close()
	config := strings.Replace(testConfig, "header, name: X-Auth-Token", "cookie, name: SESSION", 1)
	config = strings.Replace(config, "path: /\n", "path: /\n    stripPrefix: true\n", 1)
	config = strings.Replace(config, "timeout: 1s", "timeout: 250ms", 1)
	base := startGateway(t, fmt.Sprintf(config, auth.URL, tool.URL, tool.URL))
	client := &http.Client{Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for path, expected := range map[string]int{
		"/ok": 200, "/redirect": 502, "/timeout": 504, "/duplicate": 502, "/denied": 403,
		"/invalid": 401, "/failure": 503, "/json": 502, "/external": 502,
		"/missing": 502, "/tenant": 502,
	} {
		request, err := http.NewRequest("GET", base+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "admin.example.com"
		request.Header.Set("Cookie", "SESSION=business; unrelated=private")
		request.Header.Set("X-WEBAUTH-USER", "forged")
		response, err := client.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != expected {
			t.Errorf("%s: got %d, want %d", path, response.StatusCode, expected)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("tool calls %d", calls.Load())
	}
}
