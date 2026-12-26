package gateway

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGatewayAuditID(t *testing.T) {
	id := make(chan string, 1)
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		id <- request.Header.Get("X-Request-ID")
		response.Header().Set("X-Bonda-User", "alice")
		response.Header().Set("X-Bonda-Tenant", "verified")
		response.WriteHeader(204)
	}))
	defer auth.Close()
	tool := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		response.Header().Set("X-Request-ID", "upstream")
	}))
	defer tool.Close()
	config := "audit: {enabled: true}\n" + fmt.Sprintf(testConfig, auth.URL, tool.URL, tool.URL)
	config = strings.Replace(config, "type: header, name: X-Auth-Token", "type: cookie, name: SESSION", 1)
	if _, err := loadConfig(writeConfig(t, strings.Replace(config, "X-Acting-Tenant-Id", "X-Request-ID", 1))); err == nil {
		t.Fatal("accepted conflicting header")
	}
	base := startGateway(t, config)
	request, err := http.NewRequest("GET", base+"/grafana/", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "admin.example.com"
	request.Header.Set("Cookie", "SESSION=business")
	request.Header.Set("X-Request-ID", "forged")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	values := response.Header.Values("X-Request-ID")
	if response.StatusCode != 200 || len(values) != 1 || values[0] == "" || values[0] == "forged" || values[0] != <-id {
		t.Fatal("request ID mismatch")
	}
}
