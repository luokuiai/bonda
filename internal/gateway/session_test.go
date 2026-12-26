package gateway

import (
	"net/http"
	"net/http/httptest"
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
