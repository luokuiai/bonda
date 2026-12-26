package gateway

import (
	"crypto/rand"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const cookiePrefix = "__Host-bonda-"

type session struct {
	key         string
	service     string
	credentials http.Header
	subject     identity
	expires     time.Time
	timer       *time.Timer
}

type sessions struct {
	mu      sync.Mutex
	ttl     time.Duration
	entries map[string]*session
}

func newSessions(ttl time.Duration) *sessions {
	return &sessions{ttl: ttl, entries: make(map[string]*session)}
}

func (store *sessions) lookup(request *http.Request, id string) *session {
	cookies := request.CookiesNamed(cookiePrefix + id)
	if len(cookies) != 1 {
		return nil
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	entry := store.entries[cookies[0].Value]
	if entry == nil || entry.service != id || !time.Now().Before(entry.expires) {
		return nil
	}
	return entry
}

func (store *sessions) create(id string, credentials http.Header, subject identity) string {
	store.mu.Lock()
	defer store.mu.Unlock()
	entry := &session{
		key: rand.Text(), service: id, credentials: credentials,
		subject: subject, expires: time.Now().Add(store.ttl),
	}
	store.entries[entry.key] = entry
	entry.timer = time.AfterFunc(store.ttl, func() { store.remove(entry) })
	return entry.key
}

func (store *sessions) remove(entry *session) {
	if entry == nil {
		return
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	entry.timer.Stop()
	delete(store.entries, entry.key)
}

func (store *sessions) clear() {
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, entry := range store.entries {
		entry.timer.Stop()
	}
	clear(store.entries)
}

func (gateway *handler) control(response http.ResponseWriter, request *http.Request, host string) {
	cfg := gateway.cfg
	headers := response.Header()
	headers.Set("Cache-Control", "no-store")
	remainder, prefix := strings.CutPrefix(request.URL.Path, "/_bonda/api/v1/services/")
	id, suffix := strings.CutSuffix(remainder, "/session")
	svc, exists := cfg.Services[id]
	if !prefix || !suffix || !exists || svc.Host != host || cfg.Auth.Credential.Type != "header" {
		response.WriteHeader(http.StatusNotFound)
		return
	}
	auditService(request.Context(), id)
	origin := single(request.Header, "Origin")
	headers.Add("Vary", "Origin")
	if !slices.Contains(cfg.Session.AllowedOrigins, origin) {
		response.WriteHeader(http.StatusForbidden)
		return
	}
	headers.Set("Access-Control-Allow-Origin", origin)
	headers.Set("Access-Control-Allow-Credentials", "true")
	const methods = "POST, DELETE, OPTIONS"
	cookie := &http.Cookie{
		Name: cookiePrefix + id, Path: "/", HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	}
	switch request.Method {
	case http.MethodOptions:
		names := append([]string{cfg.Auth.Credential.Name}, cfg.Auth.ContextHeaders...)
		headers.Set("Access-Control-Allow-Methods", methods)
		headers.Set("Access-Control-Allow-Headers", strings.Join(names, ", "))
	case http.MethodPost:
		credentials, status := cfg.credentials(request)
		if status != http.StatusNoContent {
			response.WriteHeader(status)
			return
		}
		subject, status := gateway.authorize(request.Context(), id, "GET", svc.Path, credentials)
		if status != http.StatusNoContent {
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				gateway.store.remove(gateway.store.lookup(request, id))
			}
			response.WriteHeader(status)
			return
		}
		gateway.store.remove(gateway.store.lookup(request, id))
		cookie.Value = gateway.store.create(id, credentials, subject)
		cookie.MaxAge = int(cfg.Session.TTL.Seconds())
		auditAllow(request.Context(), subject)
		http.SetCookie(response, cookie)
	case http.MethodDelete:
		gateway.store.remove(gateway.store.lookup(request, id))
		http.SetCookie(response, cookie)
	default:
		headers.Set("Allow", methods)
		response.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}
