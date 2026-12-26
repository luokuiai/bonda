package gateway

import "strings"

func (rewriter *pathRewriter) css(source string) string {
	var output strings.Builder
	last := 0
	for pos := 0; pos < len(source); {
		rest := source[pos:]
		switch {
		case strings.HasPrefix(rest, "/*"):
			end := strings.Index(rest[2:], "*/")
			if end < 0 {
				return source
			}
			pos += end + 4
			continue
		case rest[0] == '\\':
			pos += 2
			continue
		case rest[0] == '"' || rest[0] == '\'':
			pos = cssDelimiter(source, pos+1, rest[0]) + 1
			continue
		case rest[0] == '@' && len(rest) >= 7 && strings.EqualFold(rest[:7], "@import"):
			pos += 7
		case (rest[0] == 'u' || rest[0] == 'U') && len(rest) >= 4 &&
			strings.EqualFold(rest[:4], "url(") && (pos == 0 || !cssNameByte(source[pos-1])):
			pos += 4
		default:
			pos++
			continue
		}
		pos = len(source) - len(strings.TrimLeft(source[pos:], urlWhitespace))
		if pos == len(source) {
			break
		}
		delimiter := byte(')')
		if source[pos] == '"' || source[pos] == '\'' {
			delimiter = source[pos]
			pos++
		} else if rest[0] == '@' {
			continue
		}
		end := cssDelimiter(source, pos, delimiter)
		if end == len(source) {
			break
		}
		value := source[pos:end]
		if !strings.Contains(value, `\`) {
			if updated := rewriter.reference(value); updated != value {
				output.WriteString(source[last:pos])
				output.WriteString(updated)
				last = end
			}
		}
		pos = end + 1
	}
	if last == 0 {
		return source
	}
	output.WriteString(source[last:])
	return output.String()
}

func cssDelimiter(source string, start int, delimiter byte) int {
	for pos := start; pos < len(source); pos++ {
		if source[pos] == delimiter {
			return pos
		}
		if source[pos] == '\\' {
			pos++
		}
	}
	return len(source)
}

func cssNameByte(char byte) bool {
	return char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' ||
		char >= '0' && char <= '9' || char == '-' || char == '_' || char >= 128
}
