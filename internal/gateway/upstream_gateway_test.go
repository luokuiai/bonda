package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const nativeSessionPath = "/_bonda/api/v1/services/grafana/session"

func nativeRequest(t *testing.T, base, method, path string, want int, cookies ...*http.Cookie) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, base+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "admin.example.com"
	request.Header.Set("Origin", "https://admin.example.com")
	request.Header.Set("X-Auth-Token", "token")
	request.Header.Set("X-Verified-Tenant", "forged")
	request.Header.Set("X-Request-ID", "forged")
	for _, cookie := range cookies {
		request.AddCookie(cookie)
	}
	client := http.Client{Timeout: 5 * time.Second}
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

func TestNativeGateway(t *testing.T) {
	secret := make([]byte, 32)
	rand.Read(secret)
	t.Setenv("BONDA_NATIVE_KEY", base64.StdEncoding.EncodeToString(secret))
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Auth-Token") != "token" || request.Header.Get("Cookie") != "" {
			t.Error("invalid business credential")
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "verified")
		response.WriteHeader(204)
	}))
	defer auth.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Auth-Token") != "" {
			t.Error("business credentials reached tool")
		}
		switch request.URL.Path {
		case "/grafana/":
			if request.Header.Get("X-Verified-Tenant") != "verified" || request.Header.Get("Cookie") != "" {
				t.Error("incorrect tenant or cookie")
			}
		case "/login":
			response.Header().Add("Set-Cookie", "sid=native; Path=/")
			response.Header().Add("Set-Cookie", "other=hidden")
		case "/account":
			response.Header().Set("X-Test-Cookie", request.Header.Get("Cookie"))
		}
	}))
	defer tool.Close()
	config := "upstreamCookieKeyEnv: BONDA_NATIVE_KEY\n" + fmt.Sprintf(testConfig, auth.URL, tool.URL, tool.URL)
	config = strings.Replace(config, "  grafana:", "  grafana:\n    tenantHeader: X-Verified-Tenant", 1)
	config = strings.Replace(config, "gateway_only", "passthrough\n    upstreamCookies: [sid]", 1)
	for _, change := range [][2]string{{"tenantRequired: true", "tenantRequired: false"}, {"X-Verified-Tenant", "X-WeBAUTH-user"}, {"X-Verified-Tenant", "X-Acting-Tenant-Id"}, {"BONDA_NATIVE_KEY", ""}, {"passthrough", "gateway_only"}} {
		if _, err := loadConfig(writeConfig(t, strings.Replace(config, change[0], change[1], 1))); err == nil {
			t.Fatalf("accepted %v", change)
		}
	}
	base := startGateway(t, config)
	session := nativeRequest(t, base, "POST", nativeSessionPath, 204).Cookies()[0]
	nativeRequest(t, base, "GET", "/grafana/", 200, session)
	const login = "/_bonda/api/v1/services/dbx/session"
	second := nativeRequest(t, base, "POST", login, 204).Cookies()[0]
	native := nativeRequest(t, base, "POST", "/login", 200, second)
	if len(native.Cookies()) != 1 || native.Cookies()[0].Name != "__Host-bonda-up.dbx.sid" {
		t.Fatal("invalid upstream cookie isolation")
	}
	wrapped := native.Cookies()[0]
	nativeRequest(t, base, "GET", "/account", 401, wrapped)
	if nativeRequest(t, base, "GET", "/account", 200, second, wrapped).Header.Get("X-Test-Cookie") != "sid=native" {
		t.Fatal("native login was lost")
	}
	rotated := nativeRequest(t, base, "POST", login, 204, second).Cookies()[0]
	if nativeRequest(t, base, "GET", "/account", 200, rotated, wrapped).Header.Get("X-Test-Cookie") != "" {
		t.Fatal("native login survived rotation")
	}
}
