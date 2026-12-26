package gateway

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUpstreamCookieNames(t *testing.T) {
	if !validUpstreamCookies([]string{"sid", "SID", "__Host-session", "csrf.token", "bonda-legacy"}, "business", true) {
		t.Fatal("valid cookie names rejected")
	}
	if validUpstreamCookies([]string{"bonda-up.files.sid"}, "business", false) {
		t.Fatal("accepted reserved development cookie")
	}
	for _, names := range [][]string{
		nil, {""}, {"sid", "sid"}, {"sid", "bad name"}, {"a;b"}, {"*"}, {"sid*"},
		{"business"}, {cookiePrefix + "reports"}, {cookiePrefix + "up.files.sid"},
	} {
		if validUpstreamCookies(names, "business", true) {
			t.Errorf("accepted %q", names)
		}
	}
}

func upstreamTestRequest(id string, subject identity, login string, secret []byte, cookies ...*http.Cookie) *http.Request {
	in := httptest.NewRequest("POST", "https://admin.example.com/login", strings.NewReader("username=alice"))
	in.Header.Set("Origin", "https://admin.example.com")
	in.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, cookie := range cookies {
		in.AddCookie(cookie)
	}
	return upstreamRequest(in, in.Clone(in.Context()), id, []string{"sid", "csrf"}, subject, login, secret, true)
}

func upstreamTestResponse(request *http.Request, lines ...string) *http.Response {
	response := &http.Response{Header: make(http.Header)}
	for _, line := range lines {
		response.Header.Add("Set-Cookie", line)
	}
	response.Header.Set("Clear-Site-Data", `"cookies"`)
	response.Header.Set("Set-Cookie2", "other=wrong")
	upstreamResponse(request, response)
	return response
}

func TestUpstreamLoginAndRenewal(t *testing.T) {
	secret := bytes.Repeat([]byte{1}, 32)
	subject := identity{"alice", "tenant-a"}
	request := upstreamTestRequest("reports", subject, "login-a", secret)
	response := upstreamTestResponse(request,
		"sid=native-session; Domain=example.com; Path=/private; Max-Age=600; SameSite=None",
		"csrf=form-token; SameSite=Strict", "SID=wrong", "business=wrong", "bad name=invalid",
		"__Host-bonda-reports=wrong", "__Host-bonda-up.files.sid=wrong", "other=wrong; Max-Age=0")
	cookies := response.Cookies()
	if len(cookies) != 2 || len(response.Header.Values("Set-Cookie")) != 2 ||
		response.Header.Get("Clear-Site-Data") != "" || response.Header.Get("Set-Cookie2") != "" {
		t.Fatal("unrestricted upstream cookie operation")
	}
	for _, cookie := range cookies {
		if cookie.Domain != "" || cookie.Path != "/" || !cookie.Secure || !cookie.HttpOnly ||
			strings.Contains(cookie.Value, "native-session") || strings.Contains(cookie.Value, "login-a") {
			t.Fatal("unsafe cookie scope or exposed credential")
		}
	}
	if cookies[0].Name != "__Host-bonda-up.reports.sid" || cookies[0].SameSite != http.SameSiteLaxMode ||
		cookies[0].MaxAge != 600 || cookies[1].SameSite != http.SameSiteStrictMode || !cookies[1].Expires.IsZero() {
		t.Fatal("wrong namespace, lifetime or SameSite")
	}
	files := upstreamTestRequest("files", subject, "login-a", secret)
	other := upstreamTestResponse(files, "sid=files-session").Cookies()[0]
	submit := upstreamTestRequest("reports", subject, "login-a", bytes.Clone(secret),
		other, cookies[0], cookies[1], &http.Cookie{Name: "sid", Value: "client"},
		&http.Cookie{Name: "business", Value: "secret"}, &http.Cookie{Name: cookiePrefix + "reports", Value: "login-a"})
	if submit.Header.Get("Cookie") != "sid=native-session; csrf=form-token" ||
		submit.Header.Get("Origin") != "https://admin.example.com" || submit.PostFormValue("username") != "alice" {
		t.Fatal("form submission lost trusted data or included unrelated credentials")
	}
	renewed := upstreamTestResponse(submit, "sid=updated; Max-Age=1200; Expires=Thu, 01 Jan 1970 00:00:00 GMT").Cookies()[0]
	if renewed.Name != cookies[0].Name || renewed.MaxAge != 1200 || renewed.Value == cookies[0].Value ||
		upstreamTestRequest("reports", subject, "login-a", secret, renewed).Header.Get("Cookie") != "sid=updated" {
		t.Fatal("renewal did not replace the native cookie")
	}
	for _, line := range []string{"sid=secret; Max-Age=0", "sid=secret; Expires=Thu, 01 Jan 1970 00:00:00 GMT"} {
		deleted := upstreamTestResponse(submit, line).Cookies()[0]
		if deleted.Name != renewed.Name || deleted.Value != "" || deleted.MaxAge >= 0 ||
			!deleted.Expires.Before(time.Now()) || deleted.Domain != "" || deleted.Path != "/" || !deleted.HttpOnly || !deleted.Secure {
			t.Fatal("deletion failed to target just the wrapped cookie")
		}
	}
}

func TestUpstreamRejectReplay(t *testing.T) {
	secret := bytes.Repeat([]byte{1}, 32)
	subject := identity{"alice", "tenant-a"}
	request := upstreamTestRequest("reports", subject, "login-a", secret)
	cookie := upstreamTestResponse(request, "sid=authenticated").Cookies()[0]
	for _, test := range []struct {
		label   string
		id      string
		subject identity
		login   string
		key     []byte
	}{
		{"user", "reports", identity{"bob", "tenant-a"}, "login-a", secret},
		{"tenant", "reports", identity{"alice", "tenant-b"}, "login-a", secret},
		{"service", "files", subject, "login-a", secret},
		{"session", "reports", subject, "login-b", secret},
		{"key rotation", "reports", subject, "login-a", bytes.Repeat([]byte{2}, 32)},
		{"missing key", "reports", subject, "login-a", nil},
		{"missing login", "reports", subject, "", secret},
		{"missing user", "reports", identity{}, "login-a", secret},
	} {
		renamed := &http.Cookie{Name: "__Host-bonda-up." + test.id + ".sid", Value: cookie.Value}
		out := upstreamTestRequest(test.id, test.subject, test.login, test.key, renamed)
		if out.Header.Get("Cookie") != "" {
			t.Errorf("replay accepted after change to %s", test.label)
		}
	}
	for _, cookies := range [][]*http.Cookie{
		{cookie, cookie},
		{{Name: "__Host-bonda-up.reports.csrf", Value: cookie.Value}},
		{{Name: cookie.Name, Value: "!"}},
		{{Name: cookie.Name, Value: "AA"}},
		{{Name: cookie.Name, Value: cookie.Value[1:] + cookie.Value[:1]}},
	} {
		if upstreamTestRequest("reports", subject, "login-a", secret, cookies...).Header.Get("Cookie") != "" {
			t.Error("accepted ambiguous or tampered cookie")
		}
	}
}

func TestUpstreamExpiry(t *testing.T) {
	request := upstreamTestRequest("reports", identity{"alice", ""}, "login-a", bytes.Repeat([]byte{1}, 32))
	binding := request.Context().Value(upstreamContextKey{}).(upstreamCookies)
	now := time.Now()
	for _, cookie := range []*http.Cookie{
		{Name: "sid", Value: "abc", MaxAge: 60},
		{Name: "sid", Value: "abc", Expires: now.Add(time.Minute)},
	} {
		wrapped := binding.wrap(cookie, now)
		if value, ok := binding.open(wrapped, now); !ok || value != "abc" {
			t.Error("fresh cookie rejected")
		}
		if _, ok := binding.open(wrapped, now.Add(time.Minute)); ok {
			t.Error("expired cookie accepted")
		}
	}
}

func TestUpstreamDefaultIsolation(t *testing.T) {
	in := httptest.NewRequest("GET", "https://admin.example.com/", nil)
	in.Header.Set("Origin", "https://untrusted.example.com")
	if response := upstreamTestResponse(in, "sid=wrong"); len(response.Header.Values("Set-Cookie")) != 0 {
		t.Fatal("unbound request allowed tool cookie")
	}
	out := upstreamRequest(in, in.Clone(in.Context()), "reports", []string{"sid"}, identity{"alice", ""}, "login", bytes.Repeat([]byte{1}, 32), true)
	if out.Header.Get("Origin") != "" {
		t.Fatal("forwarded unchecked origin")
	}
}
