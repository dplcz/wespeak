package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// tomlValue represents a parsed TOML value:
// string, int64, bool, []any, or map[string]any.
type tomlParser struct {
	src  string
	pos  int
	line int
}

func parseTOML(src string) (map[string]any, error) {
	// Strip UTF-8 BOM if present.
	src = strings.TrimPrefix(src, "\xef\xbb\xbf")
	p := &tomlParser{src: src, line: 1}
	root := make(map[string]any)
	cur := root

	for {
		p.skipWSAndComments()
		if p.eof() {
			break
		}
		if p.peek() == '[' {
			if p.peekAt(1) == '[' {
				// [[array_of_tables]]
				p.advance(2)
				p.skipInlineWS()
				name, err := p.parseKey()
				if err != nil {
					return nil, err
				}
				p.skipInlineWS()
				if !p.consume("]]") {
					return nil, p.errorf("expected ']]' after table array %q", name)
				}
				tbl := make(map[string]any)
				var arr []any
				if existing, ok := root[name]; ok {
					arr, ok = existing.([]any)
					if !ok {
						return nil, p.errorf("key %q already defined as non-array", name)
					}
				}
				arr = append(arr, tbl)
				root[name] = arr
				cur = tbl
				continue
			}
			// [table]
			p.advance(1)
			p.skipInlineWS()
			name, err := p.parseKey()
			if err != nil {
				return nil, err
			}
			p.skipInlineWS()
			if !p.consume("]") {
				return nil, p.errorf("expected ']' after table %q", name)
			}
			tbl := make(map[string]any)
			root[name] = tbl
			cur = tbl
			continue
		}

		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		p.skipInlineWS()
		if !p.consume("=") {
			return nil, p.errorf("expected '=' after key %q", key)
		}
		p.skipInlineWS()
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		cur[key] = val
		p.skipInlineWS()
		if !p.eof() && p.peek() == '#' {
			p.skipComment()
		}
		if !p.eof() && p.peek() != '\n' && p.peek() != '\r' {
			return nil, p.errorf("unexpected trailing character %q after key %q", p.peek(), key)
		}
	}

	return root, nil
}

func (p *tomlParser) eof() bool {
	return p.pos >= len(p.src)
}

func (p *tomlParser) peek() byte {
	if p.pos >= len(p.src) {
		return 0
	}
	return p.src[p.pos]
}

func (p *tomlParser) peekAt(offset int) byte {
	i := p.pos + offset
	if i >= len(p.src) {
		return 0
	}
	return p.src[i]
}

func (p *tomlParser) advance(n int) {
	for i := 0; i < n && p.pos < len(p.src); i++ {
		if p.src[p.pos] == '\n' {
			p.line++
		}
		p.pos++
	}
}

func (p *tomlParser) consume(lit string) bool {
	if strings.HasPrefix(p.src[p.pos:], lit) {
		p.advance(len(lit))
		return true
	}
	return false
}

func (p *tomlParser) skipInlineWS() {
	for !p.eof() {
		c := p.peek()
		if c == ' ' || c == '\t' {
			p.advance(1)
		} else {
			break
		}
	}
}

func (p *tomlParser) skipComment() {
	for !p.eof() && p.peek() != '\n' {
		p.advance(1)
	}
}

func (p *tomlParser) skipWSAndComments() {
	for !p.eof() {
		c := p.peek()
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			p.advance(1)
		} else if c == '#' {
			p.skipComment()
		} else {
			break
		}
	}
}

func (p *tomlParser) errorf(format string, args ...any) error {
	return fmt.Errorf("toml line %d: %s", p.line, fmt.Sprintf(format, args...))
}

func (p *tomlParser) parseKey() (string, error) {
	if p.eof() {
		return "", p.errorf("unexpected EOF expecting key")
	}
	if p.peek() == '"' {
		return p.parseBasicString()
	}
	start := p.pos
	for !p.eof() {
		c := rune(p.peek())
		if unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_' || c == '-' {
			p.advance(1)
		} else {
			break
		}
	}
	if p.pos == start {
		return "", p.errorf("invalid key starting with %q", p.peek())
	}
	return p.src[start:p.pos], nil
}

func (p *tomlParser) parseValue() (any, error) {
	if p.eof() {
		return nil, p.errorf("unexpected EOF expecting value")
	}
	switch p.peek() {
	case '"':
		return p.parseBasicString()
	case '\'':
		return p.parseLiteralString()
	case '[':
		return p.parseArray()
	case '{':
		return p.parseInlineTable()
	default:
		if strings.HasPrefix(p.src[p.pos:], "true") && isDelim(p.peekAt(4)) {
			p.advance(4)
			return true, nil
		}
		if strings.HasPrefix(p.src[p.pos:], "false") && isDelim(p.peekAt(5)) {
			p.advance(5)
			return false, nil
		}
		return p.parseNumber()
	}
}

func isDelim(c byte) bool {
	return c == 0 || c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' || c == ']' || c == '}' || c == '#'
}

func (p *tomlParser) parseBasicString() (string, error) {
	if !p.consume(`"`) {
		return "", p.errorf("expected '\"'")
	}
	var b strings.Builder
	for !p.eof() {
		c := p.peek()
		p.advance(1)
		if c == '"' {
			return b.String(), nil
		}
		if c == '\\' {
			if p.eof() {
				return "", p.errorf("unterminated escape sequence")
			}
			esc := p.peek()
			p.advance(1)
			switch esc {
			case '"':
				b.WriteByte('"')
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			default:
				return "", p.errorf("unsupported escape \\%c", esc)
			}
			continue
		}
		b.WriteByte(c)
	}
	return "", p.errorf("unterminated string")
}

func (p *tomlParser) parseLiteralString() (string, error) {
	if !p.consume("'") {
		return "", p.errorf("expected \"'\"")
	}
	start := p.pos
	for !p.eof() {
		if p.peek() == '\'' {
			s := p.src[start:p.pos]
			p.advance(1)
			return s, nil
		}
		p.advance(1)
	}
	return "", p.errorf("unterminated literal string")
}

func (p *tomlParser) parseNumber() (int64, error) {
	start := p.pos
	if p.peek() == '+' || p.peek() == '-' {
		p.advance(1)
	}
	for !p.eof() && !isDelim(p.peek()) {
		p.advance(1)
	}
	raw := strings.ReplaceAll(p.src[start:p.pos], "_", "")
	if raw == "" {
		return 0, p.errorf("expected number")
	}
	v, err := strconv.ParseInt(raw, 0, 64)
	if err != nil {
		return 0, p.errorf("invalid integer %q: %v", raw, err)
	}
	return v, nil
}

func (p *tomlParser) parseArray() ([]any, error) {
	if !p.consume("[") {
		return nil, p.errorf("expected '['")
	}
	var out []any
	for {
		p.skipWSAndComments()
		if p.eof() {
			return nil, p.errorf("unterminated array")
		}
		if p.peek() == ']' {
			p.advance(1)
			return out, nil
		}
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out = append(out, val)
		p.skipWSAndComments()
		if p.peek() == ',' {
			p.advance(1)
			continue
		}
		if p.peek() == ']' {
			p.advance(1)
			return out, nil
		}
		return nil, p.errorf("expected ',' or ']' in array, got %q", p.peek())
	}
}

func (p *tomlParser) parseInlineTable() (map[string]any, error) {
	if !p.consume("{") {
		return nil, p.errorf("expected '{'")
	}
	out := make(map[string]any)
	for {
		p.skipWSAndComments()
		if p.eof() {
			return nil, p.errorf("unterminated inline table")
		}
		if p.peek() == '}' {
			p.advance(1)
			return out, nil
		}
		key, err := p.parseKey()
		if err != nil {
			return nil, err
		}
		p.skipWSAndComments()
		if !p.consume("=") {
			return nil, p.errorf("expected '=' in inline table after key %q", key)
		}
		p.skipWSAndComments()
		val, err := p.parseValue()
		if err != nil {
			return nil, err
		}
		out[key] = val
		p.skipWSAndComments()
		if p.peek() == ',' {
			p.advance(1)
			continue
		}
		if p.peek() == '}' {
			p.advance(1)
			return out, nil
		}
		return nil, p.errorf("expected ',' or '}' in inline table, got %q", p.peek())
	}
}
