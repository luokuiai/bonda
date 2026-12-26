package gateway

import (
	"net/url"
	"strings"

	"golang.org/x/net/html"
)

const (
	maxRewriteInput  = 2 << 20
	maxRewriteOutput = 4 << 20
	urlWhitespace    = " \t\r\n\f"
)

type pathRewriter struct {
	prefix  string
	escaped string
	budget  int
}

func rewriteContent(body, mediaType, prefix string) string {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" || len(body) > maxRewriteInput {
		return body
	}
	rewriter := pathRewriter{
		prefix:  prefix,
		escaped: strings.ReplaceAll(url.PathEscape(prefix), "%2F", "/"),
		budget:  maxRewriteOutput - len(body),
	}
	var result string
	switch mediaType {
	case "text/html":
		result = rewriter.html(body)
	case "text/css":
		result = rewriter.css(body)
	default:
		return body
	}
	if rewriter.budget < 0 || len(result) > maxRewriteOutput {
		return body
	}
	return result
}

func (rewriter *pathRewriter) reference(value string) string {
	address := strings.TrimLeft(value, urlWhitespace)
	if !strings.HasPrefix(address, "/") || strings.HasPrefix(address, "//") {
		return value
	}
	raw, _, _ := strings.Cut(strings.TrimRight(address, urlWhitespace), "?")
	raw, _, _ = strings.Cut(raw, "#")
	path, err := url.PathUnescape(raw)
	if err != nil || strings.Contains(path, "\t") || AmbiguousPath(&url.URL{Path: path, RawPath: raw}) {
		return value
	}
	if suffix, found := strings.CutPrefix(path, rewriter.prefix); found && (suffix == "" || suffix[0] == '/') {
		return value
	}
	rewriter.budget -= len(rewriter.escaped)
	if rewriter.budget < 0 {
		return value
	}
	return value[:len(value)-len(address)] + rewriter.escaped + address
}

func (rewriter *pathRewriter) html(body string) string {
	tokens := html.NewTokenizer(strings.NewReader(body))
	var output strings.Builder
	inStyle := false
	offset := 0
	for {
		kind := tokens.Next()
		if kind == html.ErrorToken {
			output.WriteString(body[offset:])
			return output.String()
		}
		end := offset + len(tokens.Raw())
		raw := body[offset:end]
		switch kind {
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := tokens.Token()
			inStyle = tag.Data == "style"
			changed := false
			for index, attr := range tag.Attr {
				value := attr.Val
				switch attr.Key {
				case "href", "xlink:href", "src", "action", "formaction", "poster",
					"data-src", "data-href", "data-url", "data-api", "data-api-url", "data-api-base", "data-endpoint":
					value = rewriter.reference(value)
				case "data":
					if tag.Data == "object" {
						value = rewriter.reference(value)
					}
				case "srcset", "imagesrcset":
					value = rewriter.srcset(value)
				case "style":
					value = rewriter.css(value)
				}
				if value != attr.Val {
					tag.Attr[index].Val = value
					changed = true
				}
			}
			if changed {
				raw = tag.String()
			}
		case html.EndTagToken:
			inStyle = false
		case html.TextToken:
			if inStyle {
				raw = rewriter.css(raw)
			}
		}
		if rewriter.budget < 0 || output.Len()+len(raw) > maxRewriteOutput {
			return body
		}
		output.WriteString(raw)
		offset = end
	}
}

func (rewriter *pathRewriter) srcset(value string) string {
	var output strings.Builder
	for len(value) > 0 {
		candidate := strings.TrimLeft(value, urlWhitespace+",")
		output.WriteString(value[:len(value)-len(candidate)])
		end := strings.IndexAny(candidate, urlWhitespace)
		if end < 0 {
			end = len(candidate)
		}
		address := strings.TrimRight(candidate[:end], ",")
		output.WriteString(rewriter.reference(address))
		value = candidate[len(address):]
		if len(address) == end {
			descriptor, rest, found := strings.Cut(value, ",")
			output.WriteString(descriptor)
			if !found {
				break
			}
			output.WriteByte(',')
			value = rest
		}
	}
	return output.String()
}
