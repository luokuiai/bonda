package gateway

import (
	"crypto/rand"
	"encoding/base64"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sessionRequest(key string) *http.Request {
	request := httptest.NewRequest("GET", "/", nil)
	request.AddCookie(&http.Cookie{Name: cookiePrefix + "reports", Value: key})
	return request
}

func waitForStream(t *testing.T, closed <-chan struct{}) {
	t.Helper()
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not close")
	}
}

func TestSessionWatch(t *testing.T) {
	store := newSessions(time.Minute)
	defer store.clear()
	key := store.create("reports", nil, identity{})
	entry := store.lookup(sessionRequest(key), "reports")
	off := store.watch(key, func() { t.Error("unregistered stream closed") })
	off()
	off()
	closed := make(chan struct{})
	var unregister func()
	unregister = store.watch(key, func() {
		unregister()
		close(closed)
	})
	go store.remove(entry)
	waitForStream(t, closed)
	late := make(chan struct{})
	store.watch(key, func() { close(late) })()
	waitForStream(t, late)

	short := newSessions(50 * time.Millisecond)
	defer short.clear()
	expired := make(chan struct{})
	short.watch(short.create("reports", nil, identity{}), func() { close(expired) })
	waitForStream(t, expired)
}

func TestSessionWatchConcurrentCleanup(t *testing.T) {
	store := newSessions(time.Minute)
	key := store.create("reports", nil, identity{})
	entry := store.lookup(sessionRequest(key), "reports")
	var calls atomic.Int32
	var workers sync.WaitGroup
	for range 32 {
		workers.Go(func() {
			store.watch(key, func() { calls.Add(1) })
		})
		workers.Go(func() {
			stop := store.watch(key, func() {})
			stop()
		})
	}
	workers.Go(store.clear)
	workers.Go(func() { store.remove(entry) })
	workers.Wait()
	store.clear()
	if calls.Load() != 32 {
		t.Fatalf("expected one close per watcher, got %d", calls.Load())
	}
}

func redisSessionSettings(t *testing.T) redisConfig {
	t.Helper()
	key := make([]byte, 32)
	rand.Read(key)
	t.Setenv("BONDA_TEST_KEY", base64.StdEncoding.EncodeToString(key))
	return redisConfig{Addr: "127.0.0.1:6379", Namespace: rand.Text(), KeyEnv: "BONDA_TEST_KEY"}
}

func TestRedisSessionConfig(t *testing.T) {
	valid := redisSessionSettings(t)
	if err := valid.validate(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BONDA_BAD_KEY", "malformed")
	t.Setenv("BONDA_EMPTY", "")
	for _, change := range []func(*redisConfig){
		func(settings *redisConfig) { settings.Namespace = "" },
		func(settings *redisConfig) { settings.Namespace = "bad:namespace" },
		func(settings *redisConfig) { settings.KeyEnv = "BONDA_BAD_KEY" },
		func(settings *redisConfig) { settings.KeyEnv = "BONDA_EMPTY" },
		func(settings *redisConfig) { settings.PasswordEnv = "BONDA_EMPTY" },
		func(settings *redisConfig) { settings.Username = "default" },
		func(settings *redisConfig) { settings.Addr = "redis://user@localhost:6379" },
		func(settings *redisConfig) { settings.Addr = "redis.example.com:6379" },
	} {
		settings := valid
		change(&settings)
		if settings.validate() == nil {
			t.Errorf("accepted invalid config %+v", settings)
		}
	}
	valid.Addr = "redis.example.com:6379"
	valid.TLS = true
	options, _, err := valid.options()
	if err != nil || options.TLSConfig == nil || options.TLSConfig.InsecureSkipVerify || options.TLSConfig.ServerName != "redis.example.com" {
		t.Fatal("expected certificate verification for remote Redis")
	}
}

func TestRedisSessionStartupTimeout(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	settings := redisSessionSettings(t)
	settings.Addr = listener.Addr().String()
	start := time.Now()
	store, err := newRedisSessions(settings, time.Minute)
	if err == nil {
		store.clear()
		t.Fatal("started without subscription confirmation")
	}
	if elapsed := time.Since(start); elapsed > redisTimeout+time.Second {
		t.Fatalf("startup exceeded its deadline: %v", elapsed)
	}
}

func openRedisSessionStore(t *testing.T, settings redisConfig, ttl time.Duration) *sessions {
	t.Helper()
	settings.Addr = os.Getenv("BONDA_TEST_REDIS_ADDR")
	if settings.Addr == "" {
		t.Skip("set BONDA_TEST_REDIS_ADDR to run with a local Redis")
	}
	store, err := newRedisSessions(settings, ttl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.clear)
	return store
}

func TestRedisSessionSharing(t *testing.T) {
	settings := redisSessionSettings(t)
	first := openRedisSessionStore(t, settings, time.Minute)
	second := openRedisSessionStore(t, settings, time.Minute)
	credentials := http.Header{"Authorization": {"Bearer test-credential"}, "X-Tenant": {"tenant-context"}}
	subject := identity{user: "alice", tenant: "tenant-id"}
	key, err := first.rotate(t.Context(), nil, "reports", credentials, subject)
	if err != nil {
		t.Fatal(err)
	}
	request := sessionRequest(key)
	entry, err := second.lookupSession(request, "reports")
	if err != nil || entry == nil || entry.subject != subject || entry.key != key ||
		entry.credentials.Get("Authorization") != credentials.Get("Authorization") || entry.credentials.Get("X-Tenant") != "tenant-context" {
		t.Fatal("session did not round trip")
	}
	request.AddCookie(&http.Cookie{Name: cookiePrefix + "other", Value: key})
	if cross, err := second.lookupSession(request, "other"); err != nil || cross != nil {
		t.Fatal("cross-service reuse")
	}
	settings.Namespace = rand.Text()
	other := openRedisSessionStore(t, settings, time.Minute)
	if cross, err := other.lookupSession(request, "reports"); err != nil || cross != nil {
		t.Fatal("cross-namespace reuse")
	}
	name := first.redis.prefix + sessionDigest(key)
	client := first.redis.client
	data, err := client.Get(t.Context(), name).Result()
	if err != nil || data == "" {
		t.Fatalf("expected stored record, got %v", err)
	}
	for _, secret := range []string{key, "test-credential", "tenant-context", "alice", "tenant-id"} {
		if strings.Contains(name+data, secret) {
			t.Fatal("session information exposed in Redis")
		}
	}
	copyKey := rand.Text()
	if err := client.Set(t.Context(), first.redis.prefix+sessionDigest(copyKey), data, time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if swapped, err := second.lookupSession(sessionRequest(copyKey), "reports"); err == nil || swapped != nil {
		t.Fatal("accepted ciphertext under another key")
	}
	local, remote := make(chan struct{}), make(chan struct{})
	first.watch(key, func() { close(remote) })
	second.watch(key, func() { close(local) })
	next, err := second.rotate(t.Context(), entry, "reports", credentials, subject)
	if err != nil || next == key || next == "" {
		t.Fatalf("rotation failed: %v", err)
	}
	waitForStream(t, local)
	waitForStream(t, remote)
	if old, err := first.lookupSession(request, "reports"); err != nil || old != nil {
		t.Fatal("old session survived rotation")
	}
	if _, err := first.rotate(t.Context(), entry, "reports", credentials, subject); err == nil {
		t.Fatal("stale rotation succeeded")
	}
	first.clear()
	current, err := second.lookupSession(sessionRequest(next), "reports")
	if err != nil || current == nil {
		t.Fatal("cleanup deleted a shared session")
	}
	if err := second.redis.client.Set(t.Context(), second.redis.prefix+sessionDigest(next), "invalid", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if corrupted, err := second.lookupSession(sessionRequest(next), "reports"); err == nil || corrupted != nil {
		t.Fatal("corrupt record accepted")
	}
}

func TestRedisSessionExpiryAndRevoke(t *testing.T) {
	settings := redisSessionSettings(t)
	first := openRedisSessionStore(t, settings, time.Second)
	second := openRedisSessionStore(t, settings, time.Minute)
	credentials := http.Header{"Authorization": {"test"}}
	subject := identity{user: "alice"}
	key := second.create("reports", credentials, subject)
	closed := make(chan struct{}, 2)
	for range 2 {
		first.watch(key, func() { closed <- struct{}{} })
	}
	entry := second.lookup(sessionRequest(key), "reports")
	if entry == nil || second.revoke(entry) != nil || second.revoke(entry) != nil {
		t.Fatal("repeated revoke failed")
	}
	waitForStream(t, closed)
	waitForStream(t, closed)
	key = first.create("reports", credentials, subject)
	name := first.redis.prefix + sessionDigest(key)
	ttl, err := first.redis.client.PTTL(t.Context(), name).Result()
	if err != nil || ttl <= 0 || ttl > time.Second {
		t.Fatalf("incorrect Redis TTL: %v, %v", ttl, err)
	}
	expired := make(chan struct{})
	second.watch(key, func() { close(expired) })
	waitForStream(t, expired)
	if current, err := second.lookupSession(sessionRequest(key), "reports"); err != nil || current != nil {
		t.Fatal("expired session accepted")
	}
}

func TestRedisSessionControl(t *testing.T) {
	store := openRedisSessionStore(t, redisSessionSettings(t), time.Minute)
	auth := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") == "denied" {
			response.WriteHeader(http.StatusForbidden)
			return
		}
		response.Header().Set("X-Bonda-User", "alice")
		response.WriteHeader(http.StatusNoContent)
	}))
	defer auth.Close()
	var cfg config
	cfg.Auth.URL = auth.URL
	cfg.Auth.Method = "GET"
	cfg.Auth.Credential.Type = "header"
	cfg.Auth.Credential.Name = "Authorization"
	cfg.Session.AllowedOrigins = []string{"https://admin.example.com"}
	cfg.Session.TTL = time.Minute
	cfg.Services = map[string]service{"reports": {Host: "admin.example.com", Path: "/"}}
	gateway := handler{cfg: &cfg, store: store, client: auth.Client()}
	control := func(method, token, key string, want int) string {
		t.Helper()
		request := httptest.NewRequest(method, "/_bonda/api/v1/services/reports/session", nil)
		request.Header.Set("Origin", cfg.Session.AllowedOrigins[0])
		request.Header.Set("Authorization", token)
		if key != "" {
			request.AddCookie(&http.Cookie{Name: cookiePrefix + "reports", Value: key})
		}
		response := httptest.NewRecorder()
		gateway.control(response, request, "admin.example.com")
		if response.Code != want {
			t.Fatalf("%s returned %d, want %d", method, response.Code, want)
		}
		if want != 204 {
			if response.Header().Get("Set-Cookie") != "" {
				t.Fatal("cookie changed on failure")
			}
			return ""
		}
		return response.Result().Cookies()[0].Value
	}
	key := control("POST", "valid", "", 204)
	next := control("POST", "valid", key, 204)
	if next == key || store.lookup(sessionRequest(key), "reports") != nil {
		t.Fatal("control failed to rotate session")
	}
	control("POST", "denied", next, 403)
	if store.lookup(sessionRequest(next), "reports") != nil {
		t.Fatal("failed authorization kept the previous session")
	}
	key = control("POST", "valid", "", 204)
	store.clear()
	control("POST", "valid", "", 503)
	control("POST", "valid", key, 503)
	control("DELETE", "", key, 503)
}
