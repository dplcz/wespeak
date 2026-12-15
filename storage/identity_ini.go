package storage

import (
	"bufio"
	"bytes"
	"fmt"
	"strings"
)

// TS3IdentityINI represents the fields inside an official TeamSpeak 3 exported identity .ini file.
type TS3IdentityINI struct {
	Name             string // INI key: id
	Nickname         string // INI key: nickname
	PhoneticNickname string // INI key: phonetic_nickname
	IdentityString   string // INI key: identity (<key_offset>V<obfuscated_base64>)
}

// ParseTS3IdentityINI parses an official TeamSpeak 3 identity .ini payload.
// It supports both Qt QSettings quoted values (e.g. identity="...") and unquoted values,
// optional UTF-8 BOM, and CRLF or LF line endings.
func ParseTS3IdentityINI(data []byte) (TS3IdentityINI, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var (
		doc            TS3IdentityINI
		inIdentitySec  bool
		sawAnySection  bool
		sawIdentitySec bool
	)

	sc := bufio.NewScanner(bytes.NewReader(data))
	// Allow long identity lines comfortably.
	sc.Buffer(make([]byte, 0, 4096), 256*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.TrimSpace(line[1 : len(line)-1])
			sawAnySection = true
			inIdentitySec = strings.EqualFold(sec, "Identity")
			if inIdentitySec {
				sawIdentitySec = true
			}
			continue
		}
		if sawAnySection && !inIdentitySec {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(key))
		val = unquoteINIValue(val)
		switch key {
		case "id":
			doc.Name = val
		case "identity":
			doc.IdentityString = val
		case "nickname":
			doc.Nickname = val
		case "phonetic_nickname":
			doc.PhoneticNickname = val
		}
	}
	if err := sc.Err(); err != nil {
		return TS3IdentityINI{}, fmt.Errorf("storage: scan identity ini: %w", err)
	}
	if sawAnySection && !sawIdentitySec {
		return TS3IdentityINI{}, fmt.Errorf("%w: missing [Identity] section in ini", ErrInvalidArgument)
	}
	if strings.TrimSpace(doc.IdentityString) == "" {
		return TS3IdentityINI{}, fmt.Errorf("%w: missing identity field in ini", ErrInvalidArgument)
	}
	return doc, nil
}

// FormatTS3IdentityINI formats a TS3IdentityINI into official TeamSpeak 3 .ini syntax.
func FormatTS3IdentityINI(doc TS3IdentityINI) ([]byte, error) {
	if strings.TrimSpace(doc.IdentityString) == "" {
		return nil, fmt.Errorf("%w: empty identity string", ErrInvalidArgument)
	}
	name := doc.Name
	if name == "" {
		name = "Default"
	}

	var b strings.Builder
	b.WriteString("[Identity]\n")
	b.WriteString("id=")
	b.WriteString(formatINIValue(name))
	b.WriteByte('\n')
	b.WriteString("identity=")
	b.WriteString(formatINIValue(doc.IdentityString))
	b.WriteByte('\n')
	b.WriteString("nickname=")
	b.WriteString(formatINIValue(doc.Nickname))
	b.WriteByte('\n')
	if doc.PhoneticNickname != "" {
		b.WriteString("phonetic_nickname=")
		b.WriteString(formatINIValue(doc.PhoneticNickname))
		b.WriteByte('\n')
	}
	return []byte(b.String()), nil
}

// unquoteINIValue handles Qt QSettings::IniFormat quoting and escaping as well as bare values.
func unquoteINIValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	inner := s[1 : len(s)-1]
	var b strings.Builder
	b.Grow(len(inner))
	for i := 0; i < len(inner); i++ {
		if inner[i] != '\\' || i+1 >= len(inner) {
			b.WriteByte(inner[i])
			continue
		}
		i++
		switch inner[i] {
		case '\\':
			b.WriteByte('\\')
		case '"':
			b.WriteByte('"')
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		default:
			b.WriteByte('\\')
			b.WriteByte(inner[i])
		}
	}
	return b.String()
}

// formatINIValue quotes values containing INI-special characters (including '=' base64 padding)
// matching Qt QSettings::IniFormat conventions used by the official TeamSpeak 3 client.
func formatINIValue(val string) string {
	if val == "" {
		return ""
	}
	needsQuote := strings.HasPrefix(val, " ") || strings.HasPrefix(val, "\t") ||
		strings.HasSuffix(val, " ") || strings.HasSuffix(val, "\t") ||
		strings.ContainsAny(val, "\"\\=,;#\r\n\t")
	if !needsQuote {
		return val
	}
	var b strings.Builder
	b.Grow(len(val) + 4)
	b.WriteByte('"')
	for i := 0; i < len(val); i++ {
		switch val[i] {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteByte(val[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}
