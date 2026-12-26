package gateway

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp"
	"github.com/caddyserver/caddy/v2/modules/caddyhttp/reverseproxy"
)

func init() {
	caddy.RegisterModule(handler{})
}

func Start(address, file string) error {
	server := map[string]any{
		"listen":              []string{address},
		"automatic_https":     map[string]bool{"disable": true},
		"read_header_timeout": "5s",
		"routes": []any{map[string]any{
			"handle": []any{map[string]string{"handler": "bonda", "file": file}},
		}},
	}
	data, err := json.Marshal(map[string]any{
		"admin": map[string]any{"disabled": true, "config": map[string]bool{"persist": false}},
		"apps":  map[string]any{"http": map[string]any{"servers": map[string]any{"gateway": server}}},
	})
	if err != nil {
		return err
	}
	return caddy.Load(data, true)
}

type handler struct {
	File string `json:"file"`

	cfg     *config
	proxies map[string]*reverseproxy.Handler
	client  *http.Client
	store   *sessions
}

func (handler) CaddyModule() caddy.ModuleInfo {
	return caddy.ModuleInfo{
		ID:  "http.handlers.bonda",
		New: func() caddy.Module { return new(handler) },
	}
}

func (gateway *handler) Provision(ctx caddy.Context) error {
	cfg, err := loadConfig(gateway.File)
	if err != nil {
		return err
	}
	gateway.cfg = cfg
	gateway.client = &http.Client{
		Timeout: cfg.Auth.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if cfg.Auth.Credential.Type == "header" {
		if cfg.Session.Driver == "redis" {
			gateway.store, err = newRedisSessions(cfg.Session.Redis, cfg.Session.TTL)
			if err != nil {
				return err
			}
		} else {
			gateway.store = newSessions(cfg.Session.TTL)
		}
		gateway.store.secure = cfg.Session.Secure
	}
	gateway.proxies = make(map[string]*reverseproxy.Handler)
	for id, svc := range cfg.Services {
		target, err := url.Parse(svc.Upstream)
		if err != nil {
			return err
		}
		transport := &toolTransport{HTTPTransport: new(reverseproxy.HTTPTransport), cfg: cfg, id: id, target: target}
		if target.Scheme == "https" {
			transport.TLS = new(reverseproxy.TLSConfig)
		}
		if err := transport.Provision(ctx); err != nil {
			return err
		}
		proxy := &reverseproxy.Handler{
			Upstreams: reverseproxy.UpstreamPool{{Dial: net.JoinHostPort(target.Hostname(), effectivePort(target))}},
			Transport: transport,
		}
		gateway.proxies[id] = proxy
		if err := proxy.Provision(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (gateway *handler) Cleanup() error {
	var result error
	for _, proxy := range gateway.proxies {
		result = errors.Join(result, proxy.Cleanup(), proxy.Transport.(*toolTransport).Cleanup())
	}
	if gateway.store != nil {
		gateway.store.clear()
	}
	return result
}

type toolTransport struct {
	*reverseproxy.HTTPTransport
	cfg    *config
	id     string
	target *url.URL
}

func (transport *toolTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	response, err := transport.HTTPTransport.RoundTrip(request)
	if err != nil {
		return nil, err
	}
	if !transport.mapLocation(request.URL, response.Header) || guardStreamResponse(response) != nil {
		response.Body.Close()
		return nil, errors.New("unsupported tool response")
	}
	upstreamResponse(request, response)
	for name := range response.Header {
		if strings.HasPrefix(name, "Access-Control-") || name == "Refresh" {
			response.Header.Del(name)
		}
	}
	svc := transport.cfg.Services[transport.id]
	if svc.Rewrite && response.StatusCode != http.StatusSwitchingProtocols {
		if err := rewriteResponse(response, svc.Path); err != nil {
			response.Body.Close()
			return nil, err
		}
	}
	response.Header.Set("Cache-Control", "no-store")
	if transport.cfg.Audit.Enabled {
		response.Header.Del("X-Request-ID")
	}
	return response, nil
}

func (gateway *handler) ServeHTTP(response http.ResponseWriter, request *http.Request, next caddyhttp.Handler) error {
	response, request, finish := beginAudit(response, request, gateway.cfg.Audit.Enabled)
	defer finish()
	path := request.URL.Path
	host := request.Host
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	host = strings.ToLower(host)
	switch {
	case AmbiguousPath(request.URL) || request.URL.IsAbs():
		response.WriteHeader(http.StatusBadRequest)
	case path == "/healthz":
		if request.Method == "GET" || request.Method == "HEAD" {
			response.WriteHeader(http.StatusNoContent)
		} else {
			response.WriteHeader(http.StatusMethodNotAllowed)
		}
	case reserved(path):
		gateway.control(response, request, host)
	default:
		id := gateway.cfg.match(host, path)
		if id == "" {
			response.WriteHeader(http.StatusNotFound)
			return nil
		}
		auditService(request.Context(), id)
		grant, status := gateway.access(request, id)
		if status != http.StatusNoContent {
			response.Header().Set("Cache-Control", "no-store")
			response.WriteHeader(status)
			return nil
		}
		auditAllow(request.Context(), grant.subject)
		toolRequest := request.Clone(request.Context())
		toolRequest.Header = make(http.Header)
		toolRequest.Trailer = nil
		for _, name := range []string{"Accept", "Accept-Encoding", "Accept-Language", "Content-Type", "Content-Encoding", "Range", "If-Range", "If-Match", "If-None-Match", "If-Modified-Since", "User-Agent"} {
			if values := request.Header.Values(name); len(values) > 0 {
				toolRequest.Header[name] = values
			}
		}
		svc := gateway.cfg.Services[id]
		if svc.Rewrite {
			toolRequest.Header.Set("Accept-Encoding", "identity")
		}
		if svc.StripPrefix && svc.Path != "/" {
			prefix := strings.TrimSuffix(svc.Path, "/")
			if strings.HasPrefix(path, svc.Path) {
				parts := strings.SplitN(toolRequest.URL.EscapedPath(), "/", strings.Count(svc.Path, "/")+1)
				toolRequest.URL.Path = strings.TrimPrefix(path, prefix)
				toolRequest.URL.RawPath = "/" + parts[len(parts)-1]
			}
			toolRequest.Header.Set("X-Forwarded-Prefix", prefix)
		}
		switch svc.Mode {
		case "auth_proxy":
			toolRequest.Header.Set(svc.IdentityHeader, grant.subject.user)
			if svc.TenantHeader != "" {
				toolRequest.Header.Set(svc.TenantHeader, grant.subject.tenant)
			}
		case "passthrough":
			toolRequest = upstreamRequest(request, toolRequest, id, svc.UpstreamCookies, grant.subject,
				grant.login(gateway.cfg.Auth.Credential.Name), gateway.cfg.upstreamCookieKey, gateway.cfg.Session.Secure)
		}
		copyStreamHeaders(toolRequest.Header, request.Header)
		toolRequest, cancel := gateway.guard(request, toolRequest, id, grant)
		defer cancel()
		if err := gateway.proxies[id].ServeHTTP(response, toolRequest, next); err != nil {
			response.WriteHeader(http.StatusBadGateway)
		}
	}
	return nil
}
