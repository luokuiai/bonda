package gateway

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

var errSessionStore = errors.New("session store unavailable")

const cookiePrefix = "__Host-bonda-"
const devCookiePrefix = "bonda-"

func cookiePrefixFor(secure bool) string {
	if secure {
		return cookiePrefix
	}
	return devCookiePrefix
}

func reservedCookie(name string, secure bool) bool {
	return strings.HasPrefix(name, cookiePrefix) || !secure && strings.HasPrefix(name, devCookiePrefix)
}

type session struct {
	key         string
	service     string
	credentials http.Header
	subject     identity
	expires     time.Time
	timer       *time.Timer
}

type sessions struct {
	mu       sync.Mutex
	ttl      time.Duration
	secure   bool
	entries  map[string]*session
	redis    *redisSessions
	watchers map[string]map[*sessionWatch]struct{}
}

type sessionWatch struct {
	closeStream func()
	timer       *time.Timer
}

func newSessions(ttl time.Duration) *sessions {
	return &sessions{
		ttl: ttl, secure: true, entries: make(map[string]*session),
		watchers: make(map[string]map[*sessionWatch]struct{}),
	}
}

func (store *sessions) lookup(request *http.Request, id string) *session {
	entry, _ := store.lookupSession(request, id)
	return entry
}

func (store *sessions) cookieName(id string) string {
	return cookiePrefixFor(store.secure) + id
}

func (store *sessions) lookupSession(request *http.Request, id string) (*session, error) {
	cookies := request.CookiesNamed(store.cookieName(id))
	if len(cookies) != 1 || cookies[0].Value == "" {
		return nil, nil
	}
	entry, err := store.load(request.Context(), cookies[0].Value)
	if entry != nil && entry.service != id {
		return nil, nil
	}
	return entry, err
}

func (store *sessions) load(ctx context.Context, key string) (*session, error) {
	if store.redis != nil {
		return store.redis.load(ctx, key)
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	entry := store.entries[key]
	if entry == nil || !time.Now().Before(entry.expires) {
		return nil, nil
	}
	return entry, nil
}

func (store *sessions) create(id string, credentials http.Header, subject identity) string {
	key, _ := store.rotate(context.Background(), nil, id, credentials, subject)
	return key
}

func (store *sessions) rotate(ctx context.Context, previous *session, id string, credentials http.Header, subject identity) (string, error) {
	entry := &session{
		key: rand.Text(), service: id, credentials: credentials,
		subject: subject, expires: time.Now().Add(store.ttl),
	}
	if store.redis != nil {
		if err := store.redis.save(ctx, entry, previous); err != nil {
			return "", err
		}
	} else {
		store.mu.Lock()
		if store.entries == nil || previous != nil && store.entries[previous.key] != previous {
			store.mu.Unlock()
			return "", errSessionStore
		}
		if previous != nil {
			previous.timer.Stop()
			delete(store.entries, previous.key)
		}
		store.entries[entry.key] = entry
		entry.timer = time.AfterFunc(time.Until(entry.expires), func() { store.remove(entry) })
		store.mu.Unlock()
	}
	if previous != nil {
		store.notify(sessionDigest(previous.key))
	}
	return entry.key, nil
}

func (store *sessions) remove(entry *session) {
	_ = store.revoke(entry)
}

func (store *sessions) revoke(entry *session) error {
	if entry == nil {
		return nil
	}
	digest := sessionDigest(entry.key)
	var err error
	if store.redis != nil {
		err = store.redis.revoke(digest)
	} else {
		store.mu.Lock()
		entry.timer.Stop()
		delete(store.entries, entry.key)
		store.mu.Unlock()
	}
	store.notify(digest)
	return err
}

func (store *sessions) watch(key string, closeStream func()) func() {
	digest := sessionDigest(key)
	watcher := &sessionWatch{closeStream: closeStream}
	store.mu.Lock()
	if store.watchers == nil {
		store.mu.Unlock()
		closeStream()
		return func() {}
	}
	if store.watchers[digest] == nil {
		store.watchers[digest] = make(map[*sessionWatch]struct{})
	}
	store.watchers[digest][watcher] = struct{}{}
	store.mu.Unlock()

	entry, err := store.load(context.Background(), key)
	if err != nil || entry == nil {
		store.notify(digest)
	} else if store.redis != nil {
		store.mu.Lock()
		if _, active := store.watchers[digest][watcher]; active {
			watcher.timer = time.AfterFunc(time.Until(entry.expires), func() { store.notify(digest) })
		}
		store.mu.Unlock()
	}
	return func() {
		store.mu.Lock()
		defer store.mu.Unlock()
		if watcher.timer != nil {
			watcher.timer.Stop()
		}
		delete(store.watchers[digest], watcher)
		if len(store.watchers[digest]) == 0 {
			delete(store.watchers, digest)
		}
	}
}

func (store *sessions) notify(digest string) {
	store.mu.Lock()
	watchers := store.watchers[digest]
	delete(store.watchers, digest)
	store.mu.Unlock()
	closeStreams(watchers)
}

func closeStreams(watchers map[*sessionWatch]struct{}) {
	for watcher := range watchers {
		if watcher.timer != nil {
			watcher.timer.Stop()
		}
		watcher.closeStream()
	}
}

func (store *sessions) clear() {
	store.mu.Lock()
	if store.watchers == nil {
		store.mu.Unlock()
		return
	}
	for _, entry := range store.entries {
		entry.timer.Stop()
	}
	store.entries = nil
	watchers := store.watchers
	store.watchers = nil
	store.mu.Unlock()
	if store.redis != nil {
		store.redis.close()
	}
	for _, group := range watchers {
		closeStreams(group)
	}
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
		Name: gateway.store.cookieName(id), Path: "/", HttpOnly: true, Secure: gateway.store.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: -1,
	}
	if (request.Method == http.MethodPost || request.Method == http.MethodDelete) && len(request.CookiesNamed(cookie.Name)) > 1 {
		response.WriteHeader(http.StatusBadRequest)
		return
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
		previous, err := gateway.store.lookupSession(request, id)
		if err != nil {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		subject, status := gateway.authorize(request.Context(), id, "GET", svc.Path, credentials)
		if status != http.StatusNoContent {
			if status == http.StatusUnauthorized || status == http.StatusForbidden {
				if err := gateway.store.revoke(previous); err != nil {
					status = http.StatusServiceUnavailable
				}
			}
			response.WriteHeader(status)
			return
		}
		cookie.Value, err = gateway.store.rotate(request.Context(), previous, id, credentials, subject)
		if err != nil {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		cookie.MaxAge = int(cfg.Session.TTL.Seconds())
		auditAllow(request.Context(), subject)
		http.SetCookie(response, cookie)
	case http.MethodDelete:
		entry, err := gateway.store.lookupSession(request, id)
		if err != nil || gateway.store.revoke(entry) != nil {
			response.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		http.SetCookie(response, cookie)
	default:
		headers.Set("Allow", methods)
		response.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	response.WriteHeader(http.StatusNoContent)
}
