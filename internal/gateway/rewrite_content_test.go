package gateway

import "testing"

func TestRewriteContent(t *testing.T) {
	const prefix = "/apps/reports/"
	for _, test := range []struct {
		name, mediaType, input, want string
	}{
		{
			"navigation", "text/html",
			`<base href="/"><A HREF='/view?a=1&amp;b=2#top'>go</A><a href="/apps/reports-old">`,
			`<base href="/apps/reports/"><a href="/apps/reports/view?a=1&amp;b=2#top">go</A><a href="/apps/reports/apps/reports-old">`,
		},
		{
			"assets", "text/html",
			`<link href=/app.css><script src="/app.js"></script><video poster="/thumb"><object data="/pdf"><use xlink:href="/icons.svg#home"/>`,
			`<link href="/apps/reports/app.css"><script src="/apps/reports/app.js"></script><video poster="/apps/reports/thumb"><object data="/apps/reports/pdf"><use xlink:href="/apps/reports/icons.svg#home"/>`,
		},
		{
			"forms and API", "text/html",
			`<form action="/api/save"><button formaction="/api/publish" data-url="/api/preview" data-api="/api" data-other="/keep">`,
			`<form action="/apps/reports/api/save"><button formaction="/apps/reports/api/publish" data-url="/apps/reports/api/preview" data-api="/apps/reports/api" data-other="/keep">`,
		},
		{
			"candidates", "text/html",
			`<source srcset="data:image/png;base64,/abc 1x, /big.png 2x, //cdn.example/a 3x"><link imagesrcset="/a, /b?q=1,2 400w">`,
			`<source srcset="data:image/png;base64,/abc 1x, /apps/reports/big.png 2x, //cdn.example/a 3x"><link imagesrcset="/apps/reports/a, /apps/reports/b?q=1,2 400w">`,
		},
		{
			"inline CSS", "text/html",
			`<STYLE>body{background:URL( '/a b.png' )}</STYLE><div style="background:url(&quot;/b.png&quot;)">`,
			`<STYLE>body{background:URL( '/apps/reports/a b.png' )}</STYLE><div style="background:url(&#34;/apps/reports/b.png&#34;)">`,
		},
		{
			"stylesheet", "text/css",
			`@import "/a.css" screen; @import url(/more.css);a{src:url( /font?v=1#abc );mask:url(#icon)}`,
			`@import "/apps/reports/a.css" screen; @import url(/apps/reports/more.css);a{src:url( /apps/reports/font?v=1#abc );mask:url(#icon)}`,
		},
		{
			"preserve raw text and incomplete tags", "text/html",
			`<!DOCTYPE html><!-- <img src="/keep"> --><script>fetch('/api');let img='<img src="/keep">'</script><img src="/ok"><a href="/unfinished`,
			`<!DOCTYPE html><!-- <img src="/keep"> --><script>fetch('/api');let img='<img src="/keep">'</script><img src="/apps/reports/ok"><a href="/unfinished`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := rewriteContent(test.input, test.mediaType, prefix)
			if got != test.want {
				t.Fatalf("got %s, want %s", got, test.want)
			}
			if twice := rewriteContent(got, test.mediaType, prefix); twice != got {
				t.Fatalf("second pass changed %q to %q", got, twice)
			}
		})
	}
}

func TestRewriteContentUnchanged(t *testing.T) {
	for _, value := range []string{
		"//cdn.example/a", "/\\host/a", "https://example.com", "data:image/png;base64,/a", "blob:abc",
		"../relative", "file", "?next=/x", "#anchor", "javascript:alert('/x')", "/../x", "/%2e%2e/y",
		"/apps/reports", "/apps/reports?q", "/apps/reports#top", "/apps/%72eports/x", "/%2Fhost",
	} {
		input := `<A HREF="` + value + `">`
		if got := rewriteContent(input, "text/html", "/apps/reports/"); got != input {
			t.Errorf("changed %q to %q", input, got)
		}
	}
	for _, input := range []string{
		`/* url(/ignored) */ a{content:"\"url(/ignored)";background:my-url(/ignored)}`,
		`url(data:image/svg+xml,/img) url("data:image/svg+xml,url(/ignore)") url(//cdn/a) url(https://cdn/a)`,
		`url(#icon) url(/escaped\)name) url("/unterminated)`,
		`@import "https://example.com/s.css"; @import 'rel.css'; url(`,
	} {
		if got := rewriteContent(input, "text/css", "/apps/reports/"); got != input {
			t.Errorf("changed %q to %q", input, got)
		}
	}
}

func TestRewriteContentEscapedPrefix(t *testing.T) {
	const input = `url('/logo')`
	const want = `url('/a%20b%27%29/logo')`
	if got := rewriteContent(input, "text/css", "/a b')/"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
