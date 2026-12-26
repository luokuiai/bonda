package gateway

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

type streamConfig struct {
	WebSocket bool          `yaml:"webSocket"`
	SSE       bool          `yaml:"sse"`
	Recheck   time.Duration `yaml:"recheck"`
}

func (cfg streamConfig) validate() error {
	if cfg.Recheck < 0 {
		return errors.New("negative stream recheck interval")
	}
	return nil
}

func websocketUpgrade(headers http.Header) bool {
	if !strings.EqualFold(single(headers, "Upgrade"), "websocket") {
		return false
	}
	for _, value := range headers.Values("Connection") {
		for token := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(token), "upgrade") {
				return true
			}
		}
	}
	return false
}

func streamRequestStatus(request *http.Request, cfg streamConfig, origins []string) int {
	if request.Method == http.MethodConnect {
		return http.StatusNotImplemented
	}
	headers := request.Header
	if len(headers.Values("Upgrade")) == 0 {
		return http.StatusNoContent
	}
	if !cfg.WebSocket || !strings.EqualFold(single(headers, "Upgrade"), "websocket") {
		return http.StatusNotImplemented
	}
	if !slices.Contains(origins, single(headers, "Origin")) {
		return http.StatusForbidden
	}
	key, err := base64.StdEncoding.Strict().DecodeString(single(headers, "Sec-WebSocket-Key"))
	if request.Method != http.MethodGet || request.Proto != "HTTP/1.1" || request.ContentLength != 0 ||
		!websocketUpgrade(headers) || single(headers, "Sec-WebSocket-Version") != "13" || err != nil || len(key) != 16 {
		return http.StatusBadRequest
	}
	return http.StatusNoContent
}

func copyStreamHeaders(dst, src http.Header) {
	if !websocketUpgrade(src) {
		return
	}
	dst.Set("Connection", "Upgrade")
	dst.Set("Upgrade", "websocket")
	for _, name := range []string{"Origin", "Sec-WebSocket-Key", "Sec-WebSocket-Version"} {
		dst.Set(name, single(src, name))
	}
}

type streamGuardKey struct{}

type streamGuard struct {
	cfg    streamConfig
	key    string
	ctx    context.Context
	cancel context.CancelFunc
	check  func(context.Context) bool
	watch  func(func()) func()
	expiry time.Time
}

func withStreamGuard(request *http.Request, cfg streamConfig, check func(context.Context) bool,
	watch func(func()) func(), expiry time.Time) (*http.Request, func()) {
	if !cfg.WebSocket && !cfg.SSE {
		return request, func() {}
	}
	if cfg.Recheck == 0 {
		cfg.Recheck = time.Minute
	}
	ctx, cancel := context.WithCancel(request.Context())
	guard := &streamGuard{cfg: cfg, ctx: ctx, cancel: cancel, check: check, watch: watch, expiry: expiry}
	if cfg.WebSocket && websocketUpgrade(request.Header) {
		guard.key = single(request.Header, "Sec-WebSocket-Key")
	}
	return request.WithContext(context.WithValue(ctx, streamGuardKey{}, guard)), cancel
}

var errUnsupportedStream = errors.New("unsupported tool stream")

func guardStreamResponse(response *http.Response) error {
	upgrade := response.StatusCode == http.StatusSwitchingProtocols
	if !upgrade {
		if response.StatusCode == http.StatusNoContent || response.StatusCode == http.StatusNotModified ||
			response.Request != nil && response.Request.Method == http.MethodHead {
			return nil
		}
		types := response.Header.Values("Content-Type")
		eventStream := false
		for _, value := range types {
			if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "text/event-stream") {
				continue
			}
			media, _, err := mime.ParseMediaType(value)
			if err != nil || media != "text/event-stream" || len(types) != 1 {
				return errUnsupportedStream
			}
			eventStream = true
		}
		if !eventStream {
			return nil
		}
	}
	if response.Request == nil || response.Body == nil {
		return errUnsupportedStream
	}
	guard, ok := response.Request.Context().Value(streamGuardKey{}).(*streamGuard)
	if !ok || guard.check == nil || guard.cfg.validate() != nil {
		return errUnsupportedStream
	}
	body := &streamBody{Reader: response.Body, close: sync.OnceValue(response.Body.Close), cancel: guard.cancel}
	if upgrade {
		socket, writable := response.Body.(io.ReadWriteCloser)
		digest := sha1.Sum([]byte(guard.key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		if !writable || guard.key == "" || !websocketUpgrade(response.Header) ||
			single(response.Header, "Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(digest[:]) {
			return errUnsupportedStream
		}
		response.Body = &struct {
			io.ReadCloser
			io.Writer
		}{body, socket}
	} else if !guard.cfg.SSE {
		return errUnsupportedStream
	} else {
		response.Body = body
	}
	context.AfterFunc(guard.ctx, func() { body.Close() })
	return guard.start()
}

type streamBody struct {
	io.Reader
	close  func() error
	cancel context.CancelFunc
}

func (body *streamBody) Close() error {
	body.cancel()
	return body.close()
}

func (guard *streamGuard) start() error {
	var unwatch func()
	if guard.watch != nil {
		unwatch = guard.watch(guard.cancel)
	}
	var timer *time.Timer
	if !guard.expiry.IsZero() {
		if remaining := time.Until(guard.expiry); remaining <= 0 {
			guard.cancel()
		} else {
			timer = time.AfterFunc(remaining, guard.cancel)
		}
	}
	cleanup := func() {
		if timer != nil {
			timer.Stop()
		}
		if unwatch != nil {
			unwatch()
		}
	}
	if err := guard.ctx.Err(); err != nil {
		cleanup()
		return err
	}
	go func() {
		defer cleanup()
		ticker := time.NewTicker(guard.cfg.Recheck)
		defer ticker.Stop()
		for {
			select {
			case <-guard.ctx.Done():
				return
			case <-ticker.C:
				if guard.ctx.Err() != nil || !guard.check(guard.ctx) {
					guard.cancel()
					return
				}
			}
		}
	}()
	return nil
}
