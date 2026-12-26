package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const sessionPath = "/_bonda/api/v1/services/grafana/session"

func gatewayRequest(t *testing.T, base, method, path string, want int, cookies ...*http.Cookie) *http.Response {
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

func TestRedisGateways(t *testing.T) {
	settings := redisSessionSettings(t)
	store := openRedisSessionStore(t, settings, time.Minute)
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("X-Auth-Token") != "token" {
			t.Error("missing stored credential")
		}
		if request.Header.Get("X-Forwarded-Uri") == "/grafana/deny" {
			response.WriteHeader(403)
			return
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "acme")
		response.WriteHeader(204)
	}))
	t.Cleanup(auth.Close)
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/grafana/query" {
			t.Error("unexpected upstream request")
			return
		}
		response.WriteHeader(200)
	}))
	t.Cleanup(tool.Close)
	config := fmt.Sprintf(testConfig, auth.URL, tool.URL, tool.URL)
	config = strings.Replace(config, "session:", fmt.Sprintf(`session:
  driver: redis
  redis: {addr: %s, namespace: %s, keyEnv: BONDA_TEST_KEY}`, os.Getenv("BONDA_TEST_REDIS_ADDR"), settings.Namespace), 1)
	cfg, err := loadConfig(writeConfig(t, config))
	if err != nil {
		t.Fatal(err)
	}
	first := handler{cfg: cfg, client: auth.Client(), store: store}
	control := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if err := first.ServeHTTP(response, request, nil); err != nil {
			t.Error(err)
		}
	}))
	t.Cleanup(control.Close)
	second := startGateway(t, config)

	cookie := gatewayRequest(t, control.URL, "POST", sessionPath, 204).Cookies()[0]
	gatewayRequest(t, second, "GET", "/grafana/query", 200, cookie)
	rotated := gatewayRequest(t, second, "POST", sessionPath, 204, cookie).Cookies()[0]
	gatewayRequest(t, control.URL, "GET", "/grafana/query", 401, cookie)
	gatewayRequest(t, second, "GET", "/grafana/deny", 403, rotated)
	gatewayRequest(t, control.URL, "GET", "/grafana/query", 401, rotated)
	cookie = gatewayRequest(t, second, "POST", sessionPath, 204).Cookies()[0]
	gatewayRequest(t, control.URL, "DELETE", sessionPath, 204, cookie)
	gatewayRequest(t, second, "GET", "/grafana/query", 401, cookie)
	cookie = gatewayRequest(t, second, "POST", sessionPath, 204).Cookies()[0]
	store.clear()
	gatewayRequest(t, control.URL, "GET", "/grafana/query", 503, cookie)
	gatewayRequest(t, second, "DELETE", sessionPath, 204, cookie)
}
