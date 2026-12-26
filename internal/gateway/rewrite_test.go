package gateway

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
)

type rewriteBody struct {
	io.Reader
	closed bool
}

func (body *rewriteBody) Close() error {
	body.closed = true
	return nil
}

func TestRewriteResponseMetadata(t *testing.T) {
	const input = `<img src="/图.png">`
	const want = `<img src="/apps/reports/图.png">`
	original := &rewriteBody{Reader: strings.NewReader(input)}
	response := &http.Response{
		StatusCode:       http.StatusOK,
		Header:           make(http.Header),
		Body:             original,
		ContentLength:    -1,
		TransferEncoding: []string{"chunked"},
	}
	response.Header.Set("Content-Type", "Text/HTML; charset=UTF-8")
	response.Header.Set("Content-Encoding", "identity")
	response.Header.Set("Cache-Control", "public")
	response.Header.Set("Vary", "Accept-Language")
	stale := []string{"ETag", "Last-Modified", "Content-MD5", "Content-Digest", "Repr-Digest", "Digest", "Accept-Ranges", "Transfer-Encoding"}
	for _, name := range stale {
		response.Header.Set(name, "old")
	}
	if err := rewriteResponse(response, "/apps/reports/"); err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != want || !original.closed {
		t.Fatalf("body %q, error %v, closed %v", data, err, original.closed)
	}
	if response.ContentLength != int64(len(want)) || response.Header.Get("Content-Length") != strconv.Itoa(len(want)) ||
		len(response.TransferEncoding) != 0 || response.Header.Get("Cache-Control") != "no-store" ||
		response.Header.Get("Vary") != "Accept-Language" {
		t.Fatalf("unexpected metadata: %+v", response)
	}
	for _, name := range stale {
		if response.Header.Get(name) != "" {
			t.Errorf("retained %s", name)
		}
	}
}

func TestRewriteResponseSkipWithoutReading(t *testing.T) {
	for name, configure := range map[string]func(*http.Response){
		"head":       func(resp *http.Response) { resp.Request = &http.Request{Method: http.MethodHead} },
		"partial":    func(resp *http.Response) { resp.StatusCode = http.StatusPartialContent },
		"no content": func(resp *http.Response) { resp.StatusCode = http.StatusNoContent },
		"range":      func(resp *http.Response) { resp.Header.Set("Content-Range", "bytes 0-3/12") },
		"compressed": func(resp *http.Response) { resp.Header.Set("Content-Encoding", "gzip") },
		"multiple encodings": func(resp *http.Response) {
			resp.Header.Add("Content-Encoding", "identity")
			resp.Header.Add("Content-Encoding", "br")
		},
		"attachment":   func(resp *http.Response) { resp.Header.Set("Content-Disposition", "attachment; filename=page.html") },
		"event stream": func(resp *http.Response) { resp.Header.Set("Content-Type", "text/event-stream") },
		"streaming":    func(resp *http.Response) { resp.Header.Set("X-Accel-Buffering", "no") },
		"javascript":   func(resp *http.Response) { resp.Header.Set("Content-Type", "application/javascript") },
		"charset":      func(resp *http.Response) { resp.Header.Set("Content-Type", "text/html; charset=utf-16") },
		"trailers":     func(resp *http.Response) { resp.Trailer = http.Header{"Digest": nil} },
		"no transform": func(resp *http.Response) { resp.Header.Set("Cache-Control", "private, no-transform") },
		"oversize":     func(resp *http.Response) { resp.ContentLength = maxRewriteInput + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			original := &rewriteBody{Reader: iotest.ErrReader(io.ErrUnexpectedEOF)}
			response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: original}
			response.Header.Set("Content-Type", "text/html")
			configure(response)
			if err := rewriteResponse(response, "/apps/reports/"); err != nil || original.closed || response.Body != original {
				t.Fatalf("unexpected read or replacement: %v", err)
			}
		})
	}
}

func TestRewriteResponseLimits(t *testing.T) {
	const input = `url(/a)`
	atLimit := input + strings.Repeat(" ", maxRewriteInput-len(input))
	largePrefix := "/" + strings.Repeat("p", 4096) + "/"
	expanding := strings.Repeat(input, 1024)
	for _, test := range []struct {
		name, body, prefix, want string
	}{
		{"exact limit", atLimit, "/app/", "url(/app/a)" + atLimit[len(input):]},
		{"unknown overflow", atLimit + "more", "/app/", atLimit + "more"},
		{"output overflow", expanding, largePrefix, expanding},
		{"unmodified", "url(#id)", "/app/", "url(#id)"},
		{"invalid UTF-8", input + "\xff", "/app/", input + "\xff"},
		{"root", input, "/", input},
	} {
		t.Run(test.name, func(t *testing.T) {
			reader := strings.NewReader(test.body)
			original := &rewriteBody{Reader: reader}
			response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: original, ContentLength: -1}
			response.Header.Set("Content-Type", "text/css")
			response.Header.Set("ETag", `"original"`)
			if err := rewriteResponse(response, test.prefix); err != nil {
				t.Fatal(err)
			}
			if len(test.body) > maxRewriteInput && (original.closed || reader.Len() != len(test.body)-maxRewriteInput-1) {
				t.Fatal("oversize body was closed or read past probe limit")
			}
			data, err := io.ReadAll(response.Body)
			response.Body.Close()
			if err != nil || !original.closed || string(data) != test.want {
				t.Fatalf("read %d bytes, want %d, error %v, closed %v", len(data), len(test.want), err, original.closed)
			}
			if test.body == test.want && (response.Header.Get("ETag") != `"original"` || response.ContentLength != -1) {
				t.Fatal("metadata changed without rewriting")
			}
		})
	}
}

func TestRewriteResponseReadError(t *testing.T) {
	for _, reader := range []io.Reader{
		strings.NewReader("url(/a)"),
		io.MultiReader(strings.NewReader("url(/a)"), iotest.ErrReader(io.ErrUnexpectedEOF)),
	} {
		original := &rewriteBody{Reader: reader}
		response := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: original, ContentLength: 20}
		response.Header.Set("Content-Type", "text/css")
		if err := rewriteResponse(response, "/app/"); err != io.ErrUnexpectedEOF || !original.closed {
			t.Fatalf("error %v, closed %v", err, original.closed)
		}
	}
}

func TestRewriteResponseKnownLength(t *testing.T) {
	const input = `url(/img)`
	const want = `url(/app/img)`
	response := &http.Response{
		StatusCode:    http.StatusOK,
		Body:          io.NopCloser(strings.NewReader(input)),
		Header:        make(http.Header),
		ContentLength: int64(len(input)),
	}
	response.Header.Set("Content-Type", "text/css")
	response.Header.Set("Content-Length", strconv.Itoa(len(input)))
	if err := rewriteResponse(response, "/app/"); err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != want || response.ContentLength != int64(len(want)) ||
		response.Header.Get("Content-Length") != strconv.Itoa(len(want)) {
		t.Fatalf("body %q, error %v, metadata %+v", data, err, response)
	}
}
