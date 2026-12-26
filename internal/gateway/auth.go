package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

type identity struct {
	user   string
	tenant string
}

func single(headers http.Header, name string) string {
	values := headers.Values(name)
	if len(values) != 1 || strings.Contains(values[0], ",") {
		return ""
	}
	return strings.TrimSpace(values[0])
}

func (cfg *config) credentials(request *http.Request) (http.Header, int) {
	headers := make(http.Header)
	credential := cfg.Auth.Credential
	if credential.Type == "cookie" {
		cookies := request.CookiesNamed(credential.Name)
		if len(cookies) > 1 {
			return nil, http.StatusBadRequest
		}
		if len(cookies) == 0 || cookies[0].Value == "" {
			return nil, http.StatusUnauthorized
		}
		headers.Set("Cookie", cookies[0].String())
	} else {
		value := single(request.Header, credential.Name)
		if len(request.Header.Values(credential.Name)) > 1 || strings.Contains(request.Header.Get(credential.Name), ",") {
			return nil, http.StatusBadRequest
		}
		if value == "" {
			return nil, http.StatusUnauthorized
		}
		headers.Set(credential.Name, value)
	}
	for _, name := range cfg.Auth.ContextHeaders {
		if len(request.Header.Values(name)) == 0 {
			continue
		}
		value := single(request.Header, name)
		if value == "" {
			return nil, http.StatusBadRequest
		}
		headers.Set(name, value)
	}
	return headers, http.StatusNoContent
}

func (gateway *handler) authorize(ctx context.Context, id, method, path string, credentials http.Header) (identity, int) {
	auth := gateway.cfg.Auth
	check, err := http.NewRequestWithContext(ctx, auth.Method, auth.URL, nil)
	if err != nil {
		return identity{}, http.StatusBadGateway
	}
	check.Header = credentials.Clone()
	if requestID := auditRequestID(ctx); requestID != "" {
		check.Header.Set("X-Request-ID", requestID)
	}
	check.Header.Set("X-Bonda-Service", id)
	check.Header.Set("X-Bonda-Action", "access")
	check.Header.Set("X-Forwarded-Method", method)
	check.Header.Set("X-Forwarded-Uri", path)
	check.Header.Set("Cache-Control", "no-store")
	defer auditAuth(ctx)()
	response, err := gateway.client.Do(check)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return identity{}, http.StatusGatewayTimeout
		}
		return identity{}, http.StatusServiceUnavailable
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNoContent:
		subject := identity{single(response.Header, "X-Bonda-User"), single(response.Header, "X-Bonda-Tenant")}
		if subject.user == "" || subject.tenant == "" && (auth.TenantRequired || len(response.Header.Values("X-Bonda-Tenant")) > 0) {
			return identity{}, http.StatusBadGateway
		}
		return subject, http.StatusNoContent
	case http.StatusUnauthorized, http.StatusForbidden:
		return identity{}, response.StatusCode
	default:
		if response.StatusCode >= 500 {
			return identity{}, http.StatusServiceUnavailable
		}
		return identity{}, http.StatusBadGateway
	}
}

type accessGrant struct {
	subject     identity
	bound       *session
	credentials http.Header
}

func (gateway *handler) access(request *http.Request, id string) (accessGrant, int) {
	if status := streamRequestStatus(request, gateway.cfg.Services[id].Streams, gateway.cfg.Session.AllowedOrigins); status != http.StatusNoContent {
		return accessGrant{}, status
	}
	if request.Method != "GET" && request.Method != "HEAD" &&
		!slices.Contains(gateway.cfg.Session.AllowedOrigins, single(request.Header, "Origin")) {
		return accessGrant{}, http.StatusForbidden
	}
	var credentials http.Header
	var bound *session
	if gateway.cfg.Auth.Credential.Type == "header" {
		var err error
		bound, err = gateway.store.lookupSession(request, id)
		if err != nil {
			return accessGrant{}, http.StatusServiceUnavailable
		}
		if bound == nil {
			return accessGrant{}, http.StatusUnauthorized
		}
		credentials = bound.credentials
	} else {
		var status int
		credentials, status = gateway.cfg.credentials(request)
		if status != http.StatusNoContent {
			return accessGrant{}, status
		}
	}
	subject, status := gateway.authorize(request.Context(), id, request.Method, request.URL.EscapedPath(), credentials)
	if bound != nil {
		if status == http.StatusNoContent && subject != bound.subject {
			status = http.StatusForbidden
		}
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			if err := gateway.store.revoke(bound); err != nil {
				return accessGrant{}, http.StatusServiceUnavailable
			}
		} else if status == http.StatusNoContent {
			current, err := gateway.store.lookupSession(request, id)
			if err != nil {
				return accessGrant{}, http.StatusServiceUnavailable
			}
			if current == nil || current.key != bound.key || current.subject != bound.subject {
				return accessGrant{}, http.StatusUnauthorized
			}
		}
	}
	return accessGrant{subject, bound, credentials}, status
}

func (gateway *handler) guard(request, tool *http.Request, id string, grant accessGrant) (*http.Request, func()) {
	cfg := gateway.cfg.Services[id].Streams
	if !cfg.SSE && !cfg.WebSocket {
		return tool, func() {}
	}
	publicURL := *request.URL
	snapshot := &http.Request{Method: request.Method, URL: &publicURL, Header: grant.credentials.Clone()}
	var watch func(func()) func()
	var expiry time.Time
	if bound := grant.bound; bound != nil {
		snapshot.Header = make(http.Header)
		snapshot.AddCookie(&http.Cookie{Name: gateway.store.cookieName(id), Value: bound.key})
		expiry = bound.expires
		watch = func(cancel func()) func() {
			return gateway.store.watch(bound.key, cancel)
		}
	}
	snapshot.Header.Set("Origin", single(request.Header, "Origin"))
	check := func(ctx context.Context) bool {
		current, status := gateway.access(snapshot.WithContext(ctx), id)
		return status == http.StatusNoContent && current.subject == grant.subject
	}
	return withStreamGuard(tool, cfg, check, watch, expiry)
}
