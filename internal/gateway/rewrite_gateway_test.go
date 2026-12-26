package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const aliasSessionPath = "/_bonda/api/v1/services/grafana/session"

func aliasRequest(t *testing.T, base, method, path string, want int, cookies ...*http.Cookie) *http.Response {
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

func TestRootPaths(t *testing.T) {
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Bonda-Service") != "grafana" {
			t.Error("wrong alias owner")
		}
		switch request.Header.Get("X-Forwarded-Uri") {
		case "/grafana/", "/api/v1/%41":
		case "/api/deny":
			response.WriteHeader(403)
			return
		default:
			t.Error("unexpected public path")
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "acme")
		response.WriteHeader(204)
	}))
	defer auth.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.RequestURI != "/" && request.RequestURI != "/api/v1/%41?a=1" {
			t.Error("unexpected upstream request", request.RequestURI)
		}
		if request.Header.Get("Cookie") != "" || request.Header.Get("X-Auth-Token") != "" || request.Header.Get("X-Forwarded-Prefix") != "/grafana" || request.Header.Get("Accept-Encoding") != "identity" {
			t.Error("invalid alias headers")
		}
		response.Header().Set("Content-Type", "text/html")
		io.WriteString(response, `<img src="/asset">`)
	}))
	defer tool.Close()
	config := fmt.Sprintf(testConfig, auth.URL, tool.URL, tool.URL)
	config = strings.Replace(config, "  grafana:", "  grafana:\n    stripPrefix: true\n    rewrite: true\n    rootPaths: [/api/]", 1)
	for _, change := range [][2]string{{"/api/", "/_bonda/"}, {"/api/", "/grafana/"}, {"/api/", "/"}, {"/api/", "/api/, /api/v2/"}, {"/api/", "/api/, /api/"}, {"/api/", "/api"}, {"stripPrefix: true", "stripPrefix: false"}, {"gateway_only", "gateway_only\n    stripPrefix: true\n    rewrite: true"}} {
		if _, err := loadConfig(writeConfig(t, strings.Replace(config, change[0], change[1], 1))); err == nil {
			t.Fatalf("accepted %v", change)
		}
	}
	base := startGateway(t, config)
	cookie := aliasRequest(t, base, "POST", aliasSessionPath, 204).Cookies()[0]
	page := aliasRequest(t, base, "GET", "/grafana/", 200, cookie)
	if data, err := io.ReadAll(page.Body); err != nil || string(data) != `<img src="/grafana/asset">` {
		t.Fatal("incorrect page rewrite")
	}
	aliasRequest(t, base, "GET", "/api/v1/%41?a=1", 200, cookie)
	aliasRequest(t, base, "GET", "/api/deny", 403, cookie)
	aliasRequest(t, base, "GET", "/api/v1/list", 401, cookie)
}
