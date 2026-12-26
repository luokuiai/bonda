package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"net/http"
	"slices"
	"strings"
	"time"
)

func (grant accessGrant) login(credential string) string {
	if grant.bound != nil {
		return grant.bound.key
	}
	cookie, err := (&http.Request{Header: grant.credentials}).Cookie(credential)
	if err != nil {
		return ""
	}
	return cookie.Value
}

func validUpstreamCookies(names []string, credential string, secure bool) bool {
	for index, name := range names {
		if (&http.Cookie{Name: name}).Valid() != nil || strings.Contains(name, "*") ||
			reservedCookie(name, secure) || name == credential || slices.Contains(names[:index], name) {
			return false
		}
	}
	return len(names) > 0
}

type upstreamContextKey struct{}

type upstreamCookies struct {
	prefix string
	names  []string
	aead   cipher.AEAD
	secure bool
}

func upstreamRequest(in, out *http.Request, id string, names []string, subject identity, login string, secret []byte, secure bool) *http.Request {
	out.Header.Del("Cookie")
	out.Header.Del("Origin")
	if len(secret) != 32 || subject.user == "" || login == "" {
		return out
	}
	mac := hmac.New(sha256.New, secret)
	for _, field := range []string{"bonda-upstream-v1", id, subject.user, subject.tenant, login} {
		mac.Write(binary.AppendUvarint(nil, uint64(len(field))))
		mac.Write([]byte(field))
	}
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return out
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return out
	}
	binding := upstreamCookies{cookiePrefixFor(secure) + "up." + id + ".", names, aead, secure}
	for _, name := range names {
		cookies := in.CookiesNamed(binding.prefix + name)
		if len(cookies) == 1 {
			if value, ok := binding.open(cookies[0], time.Now()); ok {
				out.AddCookie(&http.Cookie{Name: name, Value: value})
			}
		}
	}
	if in.Method != http.MethodGet && in.Method != http.MethodHead {
		if origin := single(in.Header, "Origin"); origin != "" {
			out.Header.Set("Origin", origin)
		}
	}
	return out.WithContext(context.WithValue(out.Context(), upstreamContextKey{}, binding))
}

func (binding upstreamCookies) open(cookie *http.Cookie, now time.Time) (string, bool) {
	data, err := base64.RawURLEncoding.Strict().DecodeString(cookie.Value)
	if err != nil {
		return "", false
	}
	plain, err := binding.aead.Open(nil, nil, data, []byte(cookie.Name))
	if err != nil || len(plain) < 8 {
		return "", false
	}
	expires := int64(binary.BigEndian.Uint64(plain))
	return string(plain[8:]), expires == 0 || expires > now.Unix()
}

func (binding upstreamCookies) wrap(cookie *http.Cookie, now time.Time) *http.Cookie {
	wrapped := &http.Cookie{
		Name: binding.prefix + cookie.Name, Path: "/", Secure: binding.secure, HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: cookie.MaxAge, Expires: cookie.Expires,
	}
	if cookie.SameSite == http.SameSiteStrictMode {
		wrapped.SameSite = http.SameSiteStrictMode
	}
	var expires int64
	switch {
	case cookie.MaxAge < 0 || cookie.MaxAge == 0 && !cookie.Expires.IsZero() && !cookie.Expires.After(now):
		wrapped.MaxAge = -1
		wrapped.Expires = time.Unix(1, 0).UTC()
		return wrapped
	case cookie.MaxAge > 0:
		expires = now.Unix() + int64(cookie.MaxAge)
		wrapped.Expires = time.Time{}
	case !cookie.Expires.IsZero():
		expires = cookie.Expires.Unix()
	}
	plain := append(binary.BigEndian.AppendUint64(nil, uint64(expires)), cookie.Value...)
	data := binding.aead.Seal(nil, nil, plain, []byte(wrapped.Name))
	wrapped.Value = base64.RawURLEncoding.EncodeToString(data)
	return wrapped
}

func upstreamResponse(request *http.Request, response *http.Response) {
	binding, ok := request.Context().Value(upstreamContextKey{}).(upstreamCookies)
	lines := response.Header.Values("Set-Cookie")
	response.Header.Del("Set-Cookie")
	response.Header.Del("Set-Cookie2")
	response.Header.Del("Clear-Site-Data")
	if !ok {
		return
	}
	for _, line := range lines {
		cookie, err := http.ParseSetCookie(line)
		if err == nil && slices.Contains(binding.names, cookie.Name) {
			response.Header.Add("Set-Cookie", binding.wrap(cookie, time.Now()).String())
		}
	}
}
