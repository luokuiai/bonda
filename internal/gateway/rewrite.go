package gateway

import (
	"bytes"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"
)

func rewriteResponse(response *http.Response, prefix string) error {
	headers := response.Header
	if prefix == "" || prefix == "/" || response.StatusCode != http.StatusOK ||
		response.Body == nil || response.Body == http.NoBody || response.ContentLength > maxRewriteInput ||
		response.Request != nil && response.Request.Method == http.MethodHead ||
		headers.Get("Content-Range") != "" || len(response.Trailer) != 0 || headers.Get("Trailer") != "" ||
		strings.EqualFold(headers.Get("X-Accel-Buffering"), "no") {
		return nil
	}
	for _, encoding := range headers.Values("Content-Encoding") {
		if !strings.EqualFold(strings.TrimSpace(encoding), "identity") {
			return nil
		}
	}
	for _, directive := range headers.Values("Cache-Control") {
		if strings.Contains(strings.ToLower(directive), "no-transform") {
			return nil
		}
	}
	if disposition := headers.Get("Content-Disposition"); disposition != "" {
		if kind, _, err := mime.ParseMediaType(disposition); err != nil || kind != "inline" {
			return nil
		}
	}
	mediaType, params, err := mime.ParseMediaType(headers.Get("Content-Type"))
	if err != nil || (mediaType != "text/html" && mediaType != "text/css") {
		return nil
	}
	switch strings.ToLower(params["charset"]) {
	case "", "utf-8", "utf8", "us-ascii":
	default:
		return nil
	}

	original := response.Body
	data, err := io.ReadAll(io.LimitReader(original, maxRewriteInput+1))
	if err == nil && int64(len(data)) < response.ContentLength {
		err = io.ErrUnexpectedEOF
	}
	if err != nil {
		original.Close()
		return err
	}
	if len(data) > maxRewriteInput {
		response.Body = struct {
			io.Reader
			io.Closer
		}{io.MultiReader(bytes.NewReader(data), original), original}
		return nil
	}
	original.Close()
	response.Body = io.NopCloser(bytes.NewReader(data))
	if !utf8.Valid(data) || len(response.Trailer) != 0 {
		return nil
	}
	body := string(data)
	result := rewriteContent(body, mediaType, prefix)
	if result == body {
		return nil
	}
	response.Body = io.NopCloser(strings.NewReader(result))
	response.ContentLength = int64(len(result))
	response.TransferEncoding = nil
	for _, name := range []string{
		"Transfer-Encoding", "Accept-Ranges", "ETag", "Last-Modified",
		"Content-MD5", "Digest", "Content-Digest", "Repr-Digest",
	} {
		headers.Del(name)
	}
	headers.Set("Content-Length", strconv.Itoa(len(result)))
	headers.Set("Cache-Control", "no-store")
	return nil
}
