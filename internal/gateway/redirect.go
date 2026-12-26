package gateway

import (
	"net/http"
	"net/url"
	"strings"
)

func effectivePort(target *url.URL) string {
	if port := target.Port(); port != "" {
		return port
	}
	if target.Scheme == "https" {
		return "443"
	}
	return "80"
}

func (transport *toolTransport) mapLocation(request *url.URL, headers http.Header) bool {
	values := headers.Values("Location")
	if len(values) == 0 {
		return true
	}
	if len(values) != 1 || values[0] == "" || strings.HasPrefix(values[0], "//") {
		return false
	}
	location, err := url.Parse(values[0])
	if err != nil || location.User != nil || location.Opaque != "" || AmbiguousPath(location) {
		return false
	}
	svc := transport.cfg.Services[transport.id]
	if !svc.StripPrefix {
		return strings.HasPrefix(values[0], "/") && !reserved(location.Path) &&
			transport.cfg.match(svc.Host, location.Path) == transport.id
	}
	if location.IsAbs() {
		if location.Scheme != transport.target.Scheme || !strings.EqualFold(location.Hostname(), transport.target.Hostname()) ||
			effectivePort(location) != effectivePort(transport.target) || strings.HasSuffix(location.Host, ":") {
			return false
		}
		if location.Path == "" {
			location.Path = "/"
		}
	}
	location = request.ResolveReference(location)
	if reserved(location.Path) || AmbiguousPath(location) {
		return false
	}
	matched := transport.cfg.match(svc.Host, location.Path)
	if matched != transport.id {
		if matched != "" && transport.cfg.Services[matched].Path != "/" {
			return false
		}
		prefix := strings.TrimSuffix(svc.Path, "/")
		location.RawPath = (&url.URL{Path: prefix}).EscapedPath() + location.EscapedPath()
		location.Path = prefix + location.Path
	}
	if transport.cfg.match(svc.Host, location.Path) != transport.id {
		return false
	}
	location.Scheme, location.Host = "", ""
	headers.Set("Location", location.String())
	return true
}
