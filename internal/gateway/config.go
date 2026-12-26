package gateway

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

type config struct {
	Auth struct {
		URL        string
		Method     string
		Timeout    time.Duration
		Credential struct {
			Type string
			Name string
		}
		ContextHeaders []string `yaml:"contextHeaders"`
		TenantRequired bool     `yaml:"tenantRequired"`
	}
	Session struct {
		Driver         string
		TTL            time.Duration
		AllowedOrigins []string `yaml:"allowedOrigins"`
	}
	Services map[string]service
}

type service struct {
	Host           string
	Path           string
	StripPrefix    bool `yaml:"stripPrefix"`
	Rewrite        bool
	RootPaths      []string `yaml:"rootPaths"`
	Upstream       string
	Mode           string
	IdentityHeader string `yaml:"identityHeader"`
}

var (
	serviceID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	fieldName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*$`)
	hostname  = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?$`)
)

func AmbiguousPath(target *url.URL) bool {
	if strings.Contains(target.Path, "//") || strings.ContainsAny(target.Path, "\\%\x00\r\n") ||
		strings.Contains(strings.ToLower(target.RawPath), "%2f") {
		return true
	}
	for segment := range strings.SplitSeq(target.Path, "/") {
		if segment == "." || segment == ".." {
			return true
		}
	}
	return false
}

func reserved(path string) bool {
	return path == "/healthz" || strings.HasPrefix(path, "/healthz/") ||
		path == "/_bonda" || strings.HasPrefix(path, "/_bonda/")
}

func endpoint(raw string, originOnly bool) bool {
	target, err := url.Parse(raw)
	if err != nil || target.Hostname() == "" || target.User != nil || strings.ContainsAny(raw, "#{}") ||
		(target.Scheme != "http" && target.Scheme != "https") {
		return false
	}
	if port := target.Port(); port != "" {
		if number, err := net.LookupPort("tcp", port); err != nil || number == 0 {
			return false
		}
	}
	return !strings.HasSuffix(target.Host, ":") && (!originOnly || raw == target.Scheme+"://"+target.Host)
}

func loadConfig(file string) (*config, error) {
	input, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer input.Close()
	var cfg config
	cfg.Auth.Method = "GET"
	cfg.Auth.Timeout = 3 * time.Second
	cfg.Session.Driver = "memory"
	cfg.Session.TTL = 30 * time.Minute
	decoder := yaml.NewDecoder(input)
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return nil, err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	return &cfg, cfg.validate()
}

func (cfg *config) validate() error {
	auth := cfg.Auth
	if !endpoint(auth.URL, false) || (auth.Method != "GET" && auth.Method != "POST") || auth.Timeout <= 0 {
		return errors.New("invalid auth URL, method or timeout")
	}
	if cfg.Session.Driver != "memory" || cfg.Session.TTL < time.Second || len(cfg.Session.AllowedOrigins) == 0 {
		return errors.New("expected memory sessions, positive TTL and allowedOrigins")
	}
	for _, origin := range cfg.Session.AllowedOrigins {
		if !endpoint(origin, true) {
			return errors.New("invalid session origin")
		}
	}
	credential := auth.Credential
	names := make(map[string]bool)
	switch credential.Type {
	case "header":
		if !customHeader(credential.Name) && !strings.EqualFold(credential.Name, "Authorization") {
			return errors.New("invalid credential header")
		}
		names[http.CanonicalHeaderKey(credential.Name)] = true
	case "cookie":
		if (&http.Cookie{Name: credential.Name}).Valid() != nil || strings.HasPrefix(credential.Name, "__Host-bonda-") {
			return errors.New("invalid credential cookie")
		}
	default:
		return errors.New("unknown credential type")
	}
	for _, name := range auth.ContextHeaders {
		key := http.CanonicalHeaderKey(name)
		if !customHeader(name) || names[key] {
			return fmt.Errorf("invalid or conflicting context header %q", name)
		}
		names[key] = true
	}
	if len(cfg.Services) == 0 {
		return errors.New("at least one service is required")
	}
	routes := make(map[string]bool)
	for id, svc := range cfg.Services {
		if !serviceID.MatchString(id) || !hostname.MatchString(svc.Host) || !endpoint(svc.Upstream, true) ||
			!validRoute(svc.Path) || routes[svc.Host+svc.Path] {
			return fmt.Errorf("invalid or duplicate route for %q", id)
		}
		if (svc.Rewrite || len(svc.RootPaths) > 0) && (!svc.StripPrefix || svc.Path == "/") {
			return fmt.Errorf("rewrite and rootPaths require a stripped subpath for %q", id)
		}
		routes[svc.Host+svc.Path] = true
		switch svc.Mode {
		case "auth_proxy":
			if !customHeader(svc.IdentityHeader) || names[http.CanonicalHeaderKey(svc.IdentityHeader)] {
				return fmt.Errorf("invalid identity header for %q", id)
			}
		case "gateway_only":
			if svc.IdentityHeader != "" {
				return fmt.Errorf("unexpected identity header for %q", id)
			}
		default:
			return fmt.Errorf("unsupported mode for %q", id)
		}
	}
	for id, svc := range cfg.Services {
		for _, path := range svc.RootPaths {
			if !validRoute(path) || path == "/" {
				return fmt.Errorf("invalid root path for %q", id)
			}
			alias := svc.Host + path
			for route := range routes {
				if route != svc.Host+"/" && (strings.HasPrefix(route, alias) || strings.HasPrefix(alias, route)) {
					return fmt.Errorf("overlapping root path for %q", id)
				}
			}
			routes[alias] = true
		}
	}
	return nil
}

func validRoute(raw string) bool {
	path, err := url.ParseRequestURI(raw)
	return err == nil && path.Path == raw && strings.HasPrefix(raw, "/") &&
		strings.HasSuffix(raw, "/") && !AmbiguousPath(path) && !reserved(raw)
}

func customHeader(name string) bool {
	key := strings.ToLower(name)
	return fieldName.MatchString(name) && strings.HasPrefix(key, "x-") &&
		!strings.HasPrefix(key, "x-bonda-") && !strings.HasPrefix(key, "x-forwarded-") &&
		key != "x-real-ip" && key != "x-original-url" && key != "x-http-method-override"
}

func (cfg *config) match(host, path string) string {
	var selected string
	for id, svc := range cfg.Services {
		if svc.Host != host {
			continue
		}
		for _, root := range svc.RootPaths {
			if strings.HasPrefix(path, root) {
				return id
			}
		}
		if strings.HasPrefix(path, svc.Path) && len(svc.Path) > len(cfg.Services[selected].Path) {
			selected = id
		}
	}
	return selected
}
