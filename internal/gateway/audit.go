package gateway

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

type auditKey struct{}

type auditState struct {
	auditEvent
	authNanos atomic.Int64
}

type auditEvent struct {
	Event       string    `json:"event"`
	Time        time.Time `json:"time"`
	RequestID   string    `json:"request_id"`
	Method      string    `json:"method"`
	Service     string    `json:"service,omitempty"`
	User        string    `json:"user,omitempty"`
	Tenant      string    `json:"tenant,omitempty"`
	Decision    string    `json:"decision"`
	Status      int       `json:"status"`
	DurationMS  float64   `json:"duration_ms"`
	AuthMS      float64   `json:"auth_ms"`
	CloseReason string    `json:"close_reason,omitempty"`
}

func beginAudit(response http.ResponseWriter, request *http.Request, enabled bool) (http.ResponseWriter, *http.Request, func()) {
	if !enabled {
		return response, request, func() {}
	}
	return startAudit(response, request, os.Stderr)
}

func startAudit(response http.ResponseWriter, request *http.Request, output io.Writer) (http.ResponseWriter, *http.Request, func()) {
	start := time.Now()
	state := &auditState{}
	event := &state.auditEvent
	event.Event = "access"
	event.RequestID = rand.Text()
	switch request.Method {
	case "GET", "HEAD", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "CONNECT", "TRACE":
		event.Method = request.Method
	default:
		event.Method = "OTHER"
	}
	ctx := context.WithValue(request.Context(), auditKey{}, state)
	response.Header().Set("X-Request-ID", event.RequestID)
	writer := &auditWriter{ResponseWriter: response, requestID: event.RequestID}
	return writer, request.WithContext(ctx), func() {
		failure := recover()
		event.AuthMS = float64(state.authNanos.Load()) / float64(time.Millisecond)
		event.Time = time.Now().UTC()
		event.DurationMS = float64(time.Since(start)) / float64(time.Millisecond)
		event.Status = int(writer.status.Load())
		if event.Status == 0 && failure == nil && !writer.stream.Load() {
			event.Status = http.StatusOK
		}
		if event.Decision == "" {
			switch {
			case failure != nil || event.Status >= 500:
				event.Decision = "error"
			case event.Status >= 400:
				event.Decision = "deny"
			default:
				event.Decision = "control"
			}
		}
		switch {
		case ctx.Err() != nil:
			event.CloseReason = "canceled"
		case writer.writeError.Load():
			event.CloseReason = "write_error"
		case failure != nil:
			event.CloseReason = "aborted"
		case writer.stream.Load():
			event.CloseReason = "completed"
		}
		_ = json.NewEncoder(output).Encode(event)
		if failure != nil {
			panic(failure)
		}
	}
}

func auditRequestID(ctx context.Context) string {
	if event, ok := ctx.Value(auditKey{}).(*auditState); ok {
		return event.RequestID
	}
	return ""
}

func auditService(ctx context.Context, id string) {
	if event, ok := ctx.Value(auditKey{}).(*auditState); ok && serviceID.MatchString(id) {
		event.Service = id
	}
}

func auditAuth(ctx context.Context) func() {
	state, ok := ctx.Value(auditKey{}).(*auditState)
	if !ok {
		return func() {}
	}
	start := time.Now()
	return func() {
		state.authNanos.Add(time.Since(start).Nanoseconds())
	}
}

func auditAllow(ctx context.Context, subject identity) {
	if event, ok := ctx.Value(auditKey{}).(*auditState); ok {
		event.Decision = "allow"
		event.User = auditIdentifier(subject.user)
		event.Tenant = auditIdentifier(subject.tenant)
	}
}

func auditIdentifier(value string) string {
	if len(value) > 256 || !utf8.ValidString(value) {
		return ""
	}
	for _, character := range value {
		if !unicode.IsPrint(character) {
			return ""
		}
	}
	return value
}

type auditWriter struct {
	http.ResponseWriter
	requestID  string
	status     atomic.Int32
	stream     atomic.Bool
	writeError atomic.Bool
}

func (writer *auditWriter) Unwrap() http.ResponseWriter {
	return writer.ResponseWriter
}

func (writer *auditWriter) prepareHeader() {
	if writer.status.Load() == 0 {
		writer.Header().Set("X-Request-ID", writer.requestID)
	}
}

func (writer *auditWriter) record(status int) {
	if (status < 200 && status != http.StatusSwitchingProtocols) || !writer.status.CompareAndSwap(0, int32(status)) {
		return
	}
	mediaType, _, _ := strings.Cut(writer.Header().Get("Content-Type"), ";")
	if status == http.StatusSwitchingProtocols || strings.EqualFold(strings.TrimSpace(mediaType), "text/event-stream") {
		writer.stream.Store(true)
	}
}

func (writer *auditWriter) WriteHeader(status int) {
	writer.prepareHeader()
	writer.ResponseWriter.WriteHeader(status)
	writer.record(status)
}

func (writer *auditWriter) Write(data []byte) (int, error) {
	writer.prepareHeader()
	count, err := writer.ResponseWriter.Write(data)
	writer.record(http.StatusOK)
	if err != nil {
		writer.writeError.Store(true)
	}
	return count, err
}

func (writer *auditWriter) FlushError() error {
	writer.prepareHeader()
	err := http.NewResponseController(writer.ResponseWriter).Flush()
	if errors.Is(err, http.ErrNotSupported) {
		return err
	}
	writer.record(http.StatusOK)
	if err != nil {
		writer.writeError.Store(true)
	}
	return err
}

func (writer *auditWriter) Flush() {
	_ = writer.FlushError()
}

func (writer *auditWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	connection, buffer, err := http.NewResponseController(writer.ResponseWriter).Hijack()
	if err == nil {
		writer.stream.Store(true)
	} else if !errors.Is(err, http.ErrNotSupported) || writer.status.Load() == http.StatusSwitchingProtocols {
		writer.writeError.Store(true)
	}
	return connection, buffer, err
}
