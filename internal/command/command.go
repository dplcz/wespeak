package command

import (
	"strconv"
	"strings"
)

// Escape applies TeamSpeak 3 command parameter escaping.
func Escape(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			b.WriteString(`\\`)
		case '/':
			b.WriteString(`\/`)
		case ' ':
			b.WriteString(`\s`)
		case '|':
			b.WriteString(`\p`)
		case '\a':
			b.WriteString(`\a`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		case '\v':
			b.WriteString(`\v`)
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String()
}

// Unescape reverses TeamSpeak 3 command parameter escaping.
func Unescape(s string) string {
	if !strings.ContainsRune(s, '\\') {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			switch s[i] {
			case '\\':
				b.WriteByte('\\')
			case '/':
				b.WriteByte('/')
			case 's':
				b.WriteByte(' ')
			case 'p':
				b.WriteByte('|')
			case 'a':
				b.WriteByte('\a')
			case 'b':
				b.WriteByte('\b')
			case 'f':
				b.WriteByte('\f')
			case 'n':
				b.WriteByte('\n')
			case 'r':
				b.WriteByte('\r')
			case 't':
				b.WriteByte('\t')
			case 'v':
				b.WriteByte('\v')
			default:
				b.WriteByte('\\')
				b.WriteByte(s[i])
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Field is a single ordered key/value pair (or bare empty key) in a TS3 command row.
type Field struct {
	Key      string
	Value    string
	HasValue bool // false => rendered as bare `key` without `=` (e.g. empty clientinit params)
}

// Row is a list of ordered fields in one `|`-delimited record.
type Row []Field

// Get returns the first matching field value in the row.
func (r Row) Get(key string) (string, bool) {
	for _, f := range r {
		if f.Key == key {
			return f.Value, true
		}
	}
	return "", false
}

// GetString returns the value or empty string if absent.
func (r Row) GetString(key string) string {
	v, _ := r.Get(key)
	return v
}

// GetInt returns the integer value or 0 if absent/invalid.
func (r Row) GetInt(key string) int64 {
	v, ok := r.Get(key)
	if !ok || v == "" {
		return 0
	}
	n, _ := strconv.ParseInt(v, 10, 64)
	return n
}

// Command represents a parsed or constructed TS3 text command/notification.
type Command struct {
	Name  string
	Rows  []Row
	IsLow bool // true if received/sent via PacketTypeCommandLow
}

// First returns the first row (or an empty Row if none exist).
func (c *Command) First() Row {
	if len(c.Rows) == 0 {
		return nil
	}
	return c.Rows[0]
}

// String serializes the command back into a TS3 wire string, preserving row order and bare empty keys.
func (c *Command) String() string {
	var b strings.Builder
	if c.Name != "" {
		b.WriteString(c.Name)
	}
	for i, row := range c.Rows {
		if i > 0 {
			b.WriteByte('|')
		}
		for j, f := range row {
			if (i == 0 && (c.Name != "" || j > 0)) || (i > 0 && j > 0) {
				b.WriteByte(' ')
			}
			b.WriteString(f.Key)
			if f.HasValue {
				b.WriteByte('=')
				b.WriteString(Escape(f.Value))
			}
		}
	}
	return b.String()
}

// Bytes returns the UTF-8 serialized command bytes.
func (c *Command) Bytes() []byte {
	return []byte(c.String())
}

// WithReturnCode returns a shallow copy of the command with `return_code=<rc>` appended to row 0.
func (c *Command) WithReturnCode(rc string) *Command {
	if rc == "" {
		return c
	}
	out := &Command{
		Name:  c.Name,
		IsLow: c.IsLow,
		Rows:  make([]Row, len(c.Rows)),
	}
	copy(out.Rows, c.Rows)
	rcField := Field{Key: "return_code", Value: rc, HasValue: true}
	if len(out.Rows) == 0 {
		out.Rows = []Row{{rcField}}
	} else {
		row0 := make(Row, len(out.Rows[0])+1)
		copy(row0, out.Rows[0])
		row0[len(row0)-1] = rcField
		out.Rows[0] = row0
	}
	return out
}

// AppendReturnCode attaches `return_code=<rc>` to a raw TS3 command string on row 0 (before any `|`).
func AppendReturnCode(raw, rc string) string {
	if rc == "" {
		return raw
	}
	suffix := " return_code=" + Escape(rc)
	if idx := strings.IndexByte(raw, '|'); idx >= 0 {
		return raw[:idx] + suffix + raw[idx:]
	}
	return raw + suffix
}

// Parse parses a TS3 command string (such as `initivexpand2 l=... beta=...` or `channellist cid=1 ...|cid=2 ...`).
func Parse(raw string) *Command {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return &Command{}
	}

	cmd := &Command{}
	segments := strings.Split(raw, "|")
	for idx, seg := range segments {
		tokens := strings.Fields(seg)
		if len(tokens) == 0 {
			continue
		}
		start := 0
		if idx == 0 && !strings.ContainsRune(tokens[0], '=') && !strings.HasPrefix(tokens[0], "-") {
			cmd.Name = tokens[0]
			start = 1
		}
		var row Row
		for _, tok := range tokens[start:] {
			if eq := strings.IndexByte(tok, '='); eq >= 0 {
				row = append(row, Field{
					Key:      tok[:eq],
					Value:    Unescape(tok[eq+1:]),
					HasValue: true,
				})
			} else {
				row = append(row, Field{
					Key:      tok,
					Value:    "",
					HasValue: false,
				})
			}
		}
		cmd.Rows = append(cmd.Rows, row)
	}
	return cmd
}

// Builder builds TS3 command wire strings preserving parameter order and bare empty keys.
type Builder struct {
	buf strings.Builder
}

// NewBuilder starts a new command with the given name.
func NewBuilder(name string) *Builder {
	b := &Builder{}
	b.buf.WriteString(name)
	return b
}

// Param writes `key=escaped(value)` if value is non-empty, or bare `key` (without `=`) if empty,
// matching ts3protocol.md §3.3 ("Parameters which are empty or not used must be declared but left without value and the '=' character").
func (b *Builder) Param(key, value string) *Builder {
	b.buf.WriteByte(' ')
	b.buf.WriteString(key)
	if value != "" {
		b.buf.WriteByte('=')
		b.buf.WriteString(Escape(value))
	}
	return b
}

// ParamInt writes `key=value`.
func (b *Builder) ParamInt(key string, value int64) *Builder {
	b.buf.WriteByte(' ')
	b.buf.WriteString(key)
	b.buf.WriteByte('=')
	b.buf.WriteString(strconv.FormatInt(value, 10))
	return b
}

// ParamUint writes `key=value`.
func (b *Builder) ParamUint(key string, value uint64) *Builder {
	b.buf.WriteByte(' ')
	b.buf.WriteString(key)
	b.buf.WriteByte('=')
	b.buf.WriteString(strconv.FormatUint(value, 10))
	return b
}

// ParamBool writes `key=1` or `key=0`.
func (b *Builder) ParamBool(key string, value bool) *Builder {
	b.buf.WriteByte(' ')
	b.buf.WriteString(key)
	if value {
		b.buf.WriteString("=1")
	} else {
		b.buf.WriteString("=0")
	}
	return b
}

// ParamFloat writes `key=<fixed precision float>`.
func (b *Builder) ParamFloat(key string, value float64, prec int) *Builder {
	b.buf.WriteByte(' ')
	b.buf.WriteString(key)
	b.buf.WriteByte('=')
	b.buf.WriteString(strconv.FormatFloat(value, 'f', prec, 64))
	return b
}

// Flag writes a bare TS3 query option flag such as `-names` or `-uid`.
func (b *Builder) Flag(flag string) *Builder {
	if flag == "" {
		return b
	}
	b.buf.WriteByte(' ')
	if !strings.HasPrefix(flag, "-") {
		b.buf.WriteByte('-')
	}
	b.buf.WriteString(flag)
	return b
}

// String returns the serialized UTF-8 command string.
func (b *Builder) String() string {
	return b.buf.String()
}

// Bytes returns the serialized UTF-8 command bytes.
func (b *Builder) Bytes() []byte {
	return []byte(b.buf.String())
}
