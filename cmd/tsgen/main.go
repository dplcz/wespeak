package main

import (
	"bytes"
	"encoding/csv"
	"flag"
	"fmt"
	"go/format"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

type EnumVariant struct {
	Name  string
	Doc   string
	Value int64
}

type EnumDef struct {
	Name      string
	Doc       string
	IsBitflag bool
	Variants  []EnumVariant
}

type ErrorDef struct {
	Name    string
	GoName  string
	Doc     string
	Code    uint16
	CodeHex string
}

type PermDef struct {
	Name   string
	GoName string
	Doc    string
}

type FieldDef struct {
	Map    string
	TS     string
	Pretty string
	Type   string
	Mod    string
}

type MsgAttr struct {
	Field    FieldDef
	GoField  string
	Optional bool
}

type MsgDef struct {
	Name     string
	Notify   string
	S2C      bool
	C2S      bool
	Response bool
	Low      bool
	NP       bool
	Attrs    []MsgAttr
}

var domainTypes = map[string]string{
	"ClientId":                  "uint16",
	"ClientDbId":                "uint64",
	"ChannelId":                 "uint64",
	"ServerGroupId":             "uint64",
	"ChannelGroupId":            "uint64",
	"IconId":                    "iconid",
	"PermissionId":              "uint32",
	"Uid":                       "string",
	"IpAddr":                    "string",
	"ClientType":                "uint8",
	"DateTime":                  "int64",
	"DurationSeconds":           "int64",
	"DurationMilliseconds":      "int64",
	"DurationMillisecondsFloat": "float64",
	"Ts3ErrorCode":              "uint16",
}

func main() {
	target := flag.String("target", "protocol", "generation target: protocol | book")
	inDir := flag.String("in", "../tsdeclarations", "path to tsdeclarations directory")
	outDir := flag.String("out", ".", "output directory for generated Go files")
	pkgName := flag.String("pkg", "protocol", "Go package name")
	flag.Parse()

	var err error
	switch *target {
	case "protocol":
		err = run(*inDir, *outDir, *pkgName)
	case "book":
		err = runBook(*inDir, *outDir, *pkgName)
	default:
		err = fmt.Errorf("unknown target %q (want protocol|book)", *target)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "tsgen: %v\n", err)
		os.Exit(1)
	}
}

func run(inDir, outDir, pkgName string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	enums, enumMap, err := loadEnums(filepath.Join(inDir, "Enums.toml"))
	if err != nil {
		return fmt.Errorf("load Enums.toml: %w", err)
	}
	errs, err := loadErrors(filepath.Join(inDir, "Errors.csv"))
	if err != nil {
		return fmt.Errorf("load Errors.csv: %w", err)
	}
	perms, err := loadPermissions(filepath.Join(inDir, "Permissions.csv"))
	if err != nil {
		return fmt.Errorf("load Permissions.csv: %w", err)
	}
	msgs, err := loadMessages(filepath.Join(inDir, "Messages.toml"), enumMap)
	if err != nil {
		return fmt.Errorf("load Messages.toml: %w", err)
	}

	if err := writeFormatted(filepath.Join(outDir, "enums_gen.go"), genEnums(pkgName, enums)); err != nil {
		return err
	}
	if err := writeFormatted(filepath.Join(outDir, "errors_gen.go"), genErrors(pkgName, errs)); err != nil {
		return err
	}
	if err := writeFormatted(filepath.Join(outDir, "permissions_gen.go"), genPermissions(pkgName, perms)); err != nil {
		return err
	}
	if err := writeFormatted(filepath.Join(outDir, "messages_gen.go"), genMessages(pkgName, msgs, enumMap)); err != nil {
		return err
	}

	fmt.Printf("tsgen: generated %d enums/bitflags, %d errors, %d permissions, %d messages into %s\n",
		len(enums), len(errs), len(perms), len(msgs), outDir)
	return nil
}

func writeFormatted(path string, src []byte) error {
	formatted, err := format.Source(src)
	if err != nil {
		// Write raw output to temp diagnostic hint on format failure.
		return fmt.Errorf("gofmt %s failed: %w\n--- source snippet ---\n%s", path, err, firstLines(src, 40))
	}
	return os.WriteFile(path, formatted, 0o644)
}

func firstLines(b []byte, n int) string {
	lines := strings.Split(string(b), "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// --- Loaders ---

func loadEnums(path string) ([]EnumDef, map[string]EnumDef, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	doc, err := parseTOML(string(raw))
	if err != nil {
		return nil, nil, err
	}

	var out []EnumDef
	byName := make(map[string]EnumDef)

	parseGroup := func(key string, isBitflag bool) error {
		arr, _ := doc[key].([]any)
		for _, item := range arr {
			tbl, ok := item.(map[string]any)
			if !ok {
				return fmt.Errorf("%s entry is not a table", key)
			}
			def := EnumDef{
				Name:      asString(tbl["name"]),
				Doc:       asString(tbl["doc"]),
				IsBitflag: isBitflag,
			}
			variants, _ := tbl["variants"].([]any)
			var nextVal int64
			for _, vi := range variants {
				vt, ok := vi.(map[string]any)
				if !ok {
					return fmt.Errorf("enum %s variant is not a table", def.Name)
				}
				val := nextVal
				if v, exists := vt["value"]; exists {
					val = asInt64(v)
				}
				def.Variants = append(def.Variants, EnumVariant{
					Name:  asString(vt["name"]),
					Doc:   asString(vt["doc"]),
					Value: val,
				})
				nextVal = val + 1
			}
			out = append(out, def)
			byName[def.Name] = def
		}
		return nil
	}

	if err := parseGroup("enum", false); err != nil {
		return nil, nil, err
	}
	if err := parseGroup("bitflag", true); err != nil {
		return nil, nil, err
	}
	return out, byName, nil
}

func loadErrors(path string) ([]ErrorDef, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	if len(header) < 3 || strings.TrimPrefix(header[0], "\xef\xbb\xbf") != "name" {
		return nil, fmt.Errorf("unexpected Errors.csv header: %v", header)
	}

	var out []ErrorDef
	seenGo := make(map[string]bool)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 3 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		doc := strings.TrimSpace(rec[1])
		numStr := strings.TrimSpace(rec[2])
		code64, err := strconv.ParseUint(numStr, 0, 16)
		if err != nil {
			return nil, fmt.Errorf("error %q invalid code %q: %w", name, numStr, err)
		}
		goName := "Err" + snakeToPascal(name)
		if seenGo[goName] {
			return nil, fmt.Errorf("duplicate Go error name %q", goName)
		}
		seenGo[goName] = true
		out = append(out, ErrorDef{
			Name:    name,
			GoName:  goName,
			Doc:     doc,
			Code:    uint16(code64),
			CodeHex: fmt.Sprintf("0x%04x", uint16(code64)),
		})
	}
	return out, nil
}

func loadPermissions(path string) ([]PermDef, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	r := csv.NewReader(f)
	header, err := r.Read()
	if err != nil {
		return nil, err
	}
	if len(header) < 2 || strings.TrimPrefix(header[0], "\xef\xbb\xbf") != "name" {
		return nil, fmt.Errorf("unexpected Permissions.csv header: %v", header)
	}

	var out []PermDef
	seenGo := make(map[string]bool)
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 2 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		doc := strings.TrimSpace(rec[1])
		goName := "Perm" + snakeToPascal(name)
		if seenGo[goName] {
			return nil, fmt.Errorf("duplicate Go permission name %q", goName)
		}
		seenGo[goName] = true
		out = append(out, PermDef{
			Name:   name,
			GoName: goName,
			Doc:    doc,
		})
	}
	return out, nil
}

func loadMessages(path string, enumMap map[string]EnumDef) ([]MsgDef, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseTOML(string(raw))
	if err != nil {
		return nil, err
	}

	fieldArr, ok := doc["fields"].([]any)
	if !ok {
		return nil, fmt.Errorf("missing fields array")
	}
	fields := make(map[string]FieldDef, len(fieldArr))
	for _, fi := range fieldArr {
		ft, ok := fi.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("field entry is not a table")
		}
		fd := FieldDef{
			Map:    asString(ft["map"]),
			TS:     asString(ft["ts"]),
			Pretty: asString(ft["pretty"]),
			Type:   asString(ft["type"]),
			Mod:    asString(ft["mod"]),
		}
		if fd.Map == "" || fd.TS == "" || fd.Pretty == "" || fd.Type == "" {
			return nil, fmt.Errorf("incomplete field definition: %+v", fd)
		}
		if err := validateFieldType(fd.Type, enumMap); err != nil {
			return nil, fmt.Errorf("field %q: %w", fd.Map, err)
		}
		if fd.Mod != "" && fd.Mod != "array" {
			return nil, fmt.Errorf("field %q: unsupported mod %q", fd.Map, fd.Mod)
		}
		fields[fd.Map] = fd
	}

	groups, ok := doc["msg_group"].([]any)
	if !ok {
		return nil, fmt.Errorf("missing msg_group array")
	}

	var out []MsgDef
	seenNames := make(map[string]bool)
	for gi, giItem := range groups {
		gt, ok := giItem.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("msg_group[%d] is not a table", gi)
		}
		defMap, _ := gt["default"].(map[string]any)
		defS2C := asBool(defMap["s2c"])
		defC2S := asBool(defMap["c2s"])
		defResp := asBool(defMap["response"])
		defLow := asBool(defMap["low"])
		defNP := asBool(defMap["np"])

		msgArr, _ := gt["msg"].([]any)
		for _, mi := range msgArr {
			mt, ok := mi.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("msg_group[%d] msg entry is not a table", gi)
			}
			m := MsgDef{
				Name:     asString(mt["name"]),
				Notify:   asString(mt["notify"]),
				S2C:      boolOrDefault(mt, "s2c", defS2C),
				C2S:      boolOrDefault(mt, "c2s", defC2S),
				Response: boolOrDefault(mt, "response", defResp),
				Low:      boolOrDefault(mt, "low", defLow),
				NP:       boolOrDefault(mt, "np", defNP),
			}
			if m.Name == "" {
				return nil, fmt.Errorf("msg_group[%d]: empty message name", gi)
			}
			if seenNames[m.Name] {
				return nil, fmt.Errorf("duplicate message name %q", m.Name)
			}
			seenNames[m.Name] = true

			attrArr, _ := mt["attributes"].([]any)
			seenFieldNames := make(map[string]int)
			for _, ai := range attrArr {
				rawAttr := asString(ai)
				opt := strings.HasSuffix(rawAttr, "?")
				mapName := strings.TrimSuffix(rawAttr, "?")
				fd, ok := fields[mapName]
				if !ok {
					return nil, fmt.Errorf("message %s references unknown field %q", m.Name, mapName)
				}
				goField := sanitizeExportedName(fd.Pretty)
				if prevIdx, dup := seenFieldNames[goField]; dup {
					// Disambiguate using TS wire name if two distinct attributes share a Pretty name.
					alt := sanitizeExportedName(snakeToPascal(fd.TS))
					if alt == goField || seenFieldNames[alt] > 0 {
						return nil, fmt.Errorf("message %s has duplicate Go field %q (attrs %d and %q)", m.Name, goField, prevIdx, mapName)
					}
					goField = alt
				}
				seenFieldNames[goField] = len(m.Attrs) + 1
				m.Attrs = append(m.Attrs, MsgAttr{
					Field:    fd,
					GoField:  goField,
					Optional: opt,
				})
			}
			out = append(out, m)
		}
	}

	return out, nil
}

func validateFieldType(t string, enumMap map[string]EnumDef) error {
	switch t {
	case "str", "bool", "i8", "i16", "i32", "i64", "u8", "u16", "u32", "u64", "f32", "f64":
		return nil
	}
	if _, ok := domainTypes[t]; ok {
		return nil
	}
	if _, ok := enumMap[t]; ok {
		return nil
	}
	return fmt.Errorf("unknown field type %q", t)
}

// --- Code Generators ---

func genEnums(pkg string, enums []EnumDef) []byte {
	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/Enums.toml. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n\t\"fmt\"\n\t\"strings\"\n)\n\n")

	for _, e := range enums {
		if e.Doc != "" {
			fmt.Fprintf(&b, "// %s: %s\n", e.Name, e.Doc)
		}
		if e.IsBitflag {
			fmt.Fprintf(&b, "type %s uint32\n\n", e.Name)
		} else {
			fmt.Fprintf(&b, "type %s int32\n\n", e.Name)
		}

		b.WriteString("const (\n")
		for _, v := range e.Variants {
			constName := e.Name + sanitizeExportedName(v.Name)
			if v.Doc != "" {
				fmt.Fprintf(&b, "\t%s %s = %d // %s\n", constName, e.Name, v.Value, cleanComment(v.Doc))
			} else {
				fmt.Fprintf(&b, "\t%s %s = %d\n", constName, e.Name, v.Value)
			}
		}
		b.WriteString(")\n\n")

		if e.IsBitflag {
			fmt.Fprintf(&b, "// Has reports whether all bits in flag are set in v.\n")
			fmt.Fprintf(&b, "func (v %s) Has(flag %s) bool {\n\treturn v&flag == flag\n}\n\n", e.Name, e.Name)

			fmt.Fprintf(&b, "func (v %s) String() string {\n", e.Name)
			b.WriteString("\tif v == 0 {\n\t\treturn \"None\"\n\t}\n")
			b.WriteString("\tvar parts []string\n")
			for _, v := range e.Variants {
				constName := e.Name + sanitizeExportedName(v.Name)
				fmt.Fprintf(&b, "\tif v.Has(%s) {\n\t\tparts = append(parts, %q)\n\t}\n", constName, v.Name)
			}
			b.WriteString("\tif len(parts) == 0 {\n")
			fmt.Fprintf(&b, "\t\treturn fmt.Sprintf(\"%s(0x%%x)\", uint32(v))\n", e.Name)
			b.WriteString("\t}\n\treturn strings.Join(parts, \"|\")\n}\n\n")
		} else {
			fmt.Fprintf(&b, "func (v %s) String() string {\n\tswitch v {\n", e.Name)
			for _, v := range e.Variants {
				constName := e.Name + sanitizeExportedName(v.Name)
				fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %q\n", constName, v.Name)
			}
			fmt.Fprintf(&b, "\tdefault:\n\t\treturn fmt.Sprintf(\"%s(%%d)\", int32(v))\n\t}\n}\n\n", e.Name)

			fmt.Fprintf(&b, "func (v %s) Valid() bool {\n\tswitch v {\n\tcase ", e.Name)
			for i, v := range e.Variants {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(e.Name + sanitizeExportedName(v.Name))
			}
			b.WriteString(":\n\t\treturn true\n\tdefault:\n\t\treturn false\n\t}\n}\n\n")
		}
	}

	return b.Bytes()
}

func genErrors(pkg string, errs []ErrorDef) []byte {
	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/Errors.csv. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import \"fmt\"\n\n")
	b.WriteString("// ErrorCode represents a TeamSpeak 3 protocol error code.\n")
	b.WriteString("type ErrorCode uint16\n\n")

	b.WriteString("const (\n")
	for _, e := range errs {
		if e.Doc != "" {
			fmt.Fprintf(&b, "\t%s ErrorCode = %s // %s\n", e.GoName, e.CodeHex, cleanComment(e.Doc))
		} else {
			fmt.Fprintf(&b, "\t%s ErrorCode = %s\n", e.GoName, e.CodeHex)
		}
	}
	b.WriteString(")\n\n")

	// Deduplicate by numeric value in switch statements just in case CSV ever aliases a code.
	seenCode := make(map[uint16]bool, len(errs))
	uniqueErrs := make([]ErrorDef, 0, len(errs))
	for _, e := range errs {
		if !seenCode[e.Code] {
			seenCode[e.Code] = true
			uniqueErrs = append(uniqueErrs, e)
		}
	}

	b.WriteString("// Name returns the canonical snake_case TS3 error identifier.\n")
	b.WriteString("func (c ErrorCode) Name() string {\n\tswitch c {\n")
	for _, e := range uniqueErrs {
		fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %q\n", e.GoName, e.Name)
	}
	b.WriteString("\tdefault:\n\t\treturn fmt.Sprintf(\"unknown_error_0x%04x\", uint16(c))\n\t}\n}\n\n")

	b.WriteString("// Description returns the human-readable error description from Errors.csv.\n")
	b.WriteString("func (c ErrorCode) Description() string {\n\tswitch c {\n")
	for _, e := range uniqueErrs {
		if e.Doc != "" {
			fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %q\n", e.GoName, e.Doc)
		}
	}
	b.WriteString("\tdefault:\n\t\treturn c.Name()\n\t}\n}\n\n")

	b.WriteString("// Error implements the error interface so errors.Is(err, protocol.ErrXxx) works directly.\n")
	b.WriteString("func (c ErrorCode) Error() string {\n")
	b.WriteString("\tdesc := c.Description()\n")
	b.WriteString("\tif desc != \"\" && desc != c.Name() {\n")
	b.WriteString("\t\treturn fmt.Sprintf(\"ts3 error %d (%s): %s\", uint16(c), c.Name(), desc)\n")
	b.WriteString("\t}\n")
	b.WriteString("\treturn fmt.Sprintf(\"ts3 error %d (%s)\", uint16(c), c.Name())\n")
	b.WriteString("}\n")

	return b.Bytes()
}

func genPermissions(pkg string, perms []PermDef) []byte {
	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/Permissions.csv. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("// PermissionName identifies a TeamSpeak 3 permission by its canonical string name.\n")
	b.WriteString("type PermissionName string\n\n")

	b.WriteString("const (\n")
	for _, p := range perms {
		if p.Doc != "" {
			fmt.Fprintf(&b, "\t%s PermissionName = %q // %s\n", p.GoName, p.Name, cleanComment(p.Doc))
		} else {
			fmt.Fprintf(&b, "\t%s PermissionName = %q\n", p.GoName, p.Name)
		}
	}
	b.WriteString(")\n\n")

	b.WriteString("// Description returns the permission description from Permissions.csv.\n")
	b.WriteString("func (p PermissionName) Description() string {\n\tswitch p {\n")
	for _, p := range perms {
		if p.Doc != "" {
			fmt.Fprintf(&b, "\tcase %s:\n\t\treturn %q\n", p.GoName, p.Doc)
		}
	}
	b.WriteString("\tdefault:\n\t\treturn \"\"\n\t}\n}\n")

	return b.Bytes()
}

func genMessages(pkg string, msgs []MsgDef, enumMap map[string]EnumDef) []byte {
	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/Messages.toml. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n\t\"fmt\"\n\n\t\"ts3client/internal/command\"\n)\n\n")

	// Emit each message struct + S2C parser / C2S encoder.
	for _, m := range msgs {
		var dirParts []string
		if m.S2C {
			dirParts = append(dirParts, "S2C")
		}
		if m.C2S {
			dirParts = append(dirParts, "C2S")
		}
		if m.Low {
			dirParts = append(dirParts, "Low")
		}
		if m.Response {
			dirParts = append(dirParts, "Response")
		}
		if m.Notify != "" {
			fmt.Fprintf(&b, "// %s represents the %q command (%s).\n", m.Name, m.Notify, strings.Join(dirParts, ", "))
		} else {
			fmt.Fprintf(&b, "// %s represents a response-only message (%s).\n", m.Name, strings.Join(dirParts, ", "))
		}

		fmt.Fprintf(&b, "type %s struct {\n", m.Name)
		for _, a := range m.Attrs {
			goType := attrGoType(a)
			jsonTag := lowerCamel(a.GoField)
			if a.Optional {
				jsonTag += ",omitempty"
			}
			fmt.Fprintf(&b, "\t%s %s `json:%q` // ts: %s\n", a.GoField, goType, jsonTag, a.Field.TS)
		}
		b.WriteString("}\n\n")

		fmt.Fprintf(&b, "func (m *%s) CommandName() string { return %q }\n\n", m.Name, m.Notify)

		if m.S2C {
			writeS2CParser(&b, m, enumMap)
		}
		if m.C2S {
			writeC2SEncoder(&b, m, enumMap)
		}
	}

	// Emit unified S2C dispatcher DecodeS2C.
	type notifyEntry struct {
		normal *MsgDef
		low    *MsgDef
	}
	byNotify := make(map[string]*notifyEntry)
	for i := range msgs {
		m := &msgs[i]
		if !m.S2C || m.Notify == "" {
			continue
		}
		e := byNotify[m.Notify]
		if e == nil {
			e = &notifyEntry{}
			byNotify[m.Notify] = e
		}
		if m.Low {
			e.low = m
		} else {
			e.normal = m
		}
	}
	notifyKeys := make([]string, 0, len(byNotify))
	for k := range byNotify {
		notifyKeys = append(notifyKeys, k)
	}
	sort.Strings(notifyKeys)

	b.WriteString("// DecodeS2C decodes a server-to-client command into typed S2CMessage structs.\n")
	b.WriteString("// Unknown command names return (nil, false, nil) so callers can safely ignore new server notifications.\n")
	b.WriteString("func DecodeS2C(cmd *command.Command) ([]S2CMessage, bool, error) {\n")
	b.WriteString("\tif cmd == nil || cmd.Name == \"\" {\n\t\treturn nil, false, nil\n\t}\n")
	b.WriteString("\tswitch cmd.Name {\n")
	for _, k := range notifyKeys {
		e := byNotify[k]
		fmt.Fprintf(&b, "\tcase %q:\n", k)
		if e.low != nil && e.normal != nil {
			b.WriteString("\t\tif cmd.IsLow {\n")
			writeDispatchBody(&b, e.low.Name, "\t\t\t")
			b.WriteString("\t\t}\n")
			writeDispatchBody(&b, e.normal.Name, "\t\t")
		} else if e.low != nil {
			writeDispatchBody(&b, e.low.Name, "\t\t")
		} else {
			writeDispatchBody(&b, e.normal.Name, "\t\t")
		}
	}
	b.WriteString("\tdefault:\n\t\treturn nil, false, nil\n\t}\n}\n")

	return b.Bytes()
}

func writeDispatchBody(b *bytes.Buffer, msgName, indent string) {
	fmt.Fprintf(b, "%sitems, err := Parse%s(cmd)\n", indent, msgName)
	fmt.Fprintf(b, "%sif err != nil {\n%s\treturn nil, true, err\n%s}\n", indent, indent, indent)
	fmt.Fprintf(b, "%sout := make([]S2CMessage, len(items))\n", indent)
	fmt.Fprintf(b, "%sfor i := range items {\n%s\tout[i] = &items[i]\n%s}\n", indent, indent, indent)
	fmt.Fprintf(b, "%sreturn out, true, nil\n", indent)
}

func writeS2CParser(b *bytes.Buffer, m MsgDef, enumMap map[string]EnumDef) {
	fmt.Fprintf(b, "// Parse%sRow decodes a single row of %s. Missing required fields inherit from row 0 if provided.\n", m.Name, m.Name)
	fmt.Fprintf(b, "func Parse%sRow(row command.Row, inherited command.Row) (%s, error) {\n", m.Name, m.Name)
	fmt.Fprintf(b, "\tvar out %s\n", m.Name)
	if len(m.Attrs) == 0 {
		b.WriteString("\treturn out, nil\n}\n\n")
	} else {
		for _, a := range m.Attrs {
			if a.Optional {
				fmt.Fprintf(b, "\tif raw, ok := row.Get(%q); ok {\n", a.Field.TS)
			} else {
				fmt.Fprintf(b, "\tif raw, ok := lookupField(row, inherited, %q); ok {\n", a.Field.TS)
			}
			writeParseFieldAssign(b, m.Name, a, enumMap)
			b.WriteString("\t}\n")
		}
		b.WriteString("\treturn out, nil\n}\n\n")
	}

	fmt.Fprintf(b, "// Parse%s decodes all `|`-delimited rows of a %s command.\n", m.Name, m.Name)
	fmt.Fprintf(b, "func Parse%s(cmd *command.Command) ([]%s, error) {\n", m.Name, m.Name)
	b.WriteString("\tif cmd == nil || len(cmd.Rows) == 0 {\n\t\treturn nil, nil\n\t}\n")
	fmt.Fprintf(b, "\tout := make([]%s, len(cmd.Rows))\n", m.Name)
	b.WriteString("\tvar row0 command.Row\n")
	b.WriteString("\tfor i, row := range cmd.Rows {\n")
	b.WriteString("\t\tif i == 0 {\n\t\t\trow0 = row\n\t\t}\n")
	b.WriteString("\t\tvar inh command.Row\n\t\tif i > 0 {\n\t\t\tinh = row0\n\t\t}\n")
	fmt.Fprintf(b, "\t\titem, err := Parse%sRow(row, inh)\n", m.Name)
	b.WriteString("\t\tif err != nil {\n")
	fmt.Fprintf(b, "\t\t\treturn nil, fmt.Errorf(\"%s row %%d: %%w\", i, err)\n", m.Name)
	b.WriteString("\t\t}\n\t\tout[i] = item\n\t}\n\treturn out, nil\n}\n\n")
}

func writeParseFieldAssign(b *bytes.Buffer, msgName string, a MsgAttr, enumMap map[string]EnumDef) {
	baseGoType := goBaseType(a.Field.Type)
	if a.Field.Mod == "array" {
		parseElem := elemParseFuncExpr(a.Field.Type, enumMap)
		fmt.Fprintf(b, "\t\tv, err := parseArray(raw, %s)\n", parseElem)
		fmt.Fprintf(b, "\t\tif err != nil {\n\t\t\treturn out, fmt.Errorf(\"%s.%s (%s): %%w\", err)\n\t\t}\n", msgName, a.GoField, a.Field.TS)
		if a.Optional {
			fmt.Fprintf(b, "\t\tout.%s = &v\n", a.GoField)
		} else {
			fmt.Fprintf(b, "\t\tout.%s = v\n", a.GoField)
		}
		return
	}

	if a.Field.Type == "str" || a.Field.Type == "Uid" || a.Field.Type == "IpAddr" {
		expr := "raw"
		if baseGoType != "string" {
			expr = fmt.Sprintf("%s(raw)", baseGoType)
		}
		if a.Optional {
			fmt.Fprintf(b, "\t\tv := %s\n\t\tout.%s = &v\n", expr, a.GoField)
		} else {
			fmt.Fprintf(b, "\t\tout.%s = %s\n", a.GoField, expr)
		}
		return
	}

	parseExpr := scalarParseCall(a.Field.Type, "raw", enumMap)
	fmt.Fprintf(b, "\t\tv, err := %s\n", parseExpr)
	fmt.Fprintf(b, "\t\tif err != nil {\n\t\t\treturn out, fmt.Errorf(\"%s.%s (%s): %%w\", err)\n\t\t}\n", msgName, a.GoField, a.Field.TS)
	if a.Optional {
		fmt.Fprintf(b, "\t\tout.%s = &v\n", a.GoField)
	} else {
		fmt.Fprintf(b, "\t\tout.%s = v\n", a.GoField)
	}
}

func writeC2SEncoder(b *bytes.Buffer, m MsgDef, enumMap map[string]EnumDef) {
	fmt.Fprintf(b, "func (m *%s) IsLow() bool { return %v }\n\n", m.Name, m.Low)
	fmt.Fprintf(b, "// Encode serializes %s into a TS3 command preserving attribute order.\n", m.Name)
	fmt.Fprintf(b, "func (m *%s) Encode() *command.Command {\n", m.Name)
	if len(m.Attrs) == 0 {
		fmt.Fprintf(b, "\treturn &command.Command{Name: %q, IsLow: %v}\n", m.Notify, m.Low)
		b.WriteString("}\n\n")
	} else {
		fmt.Fprintf(b, "\trow := make(command.Row, 0, %d)\n", len(m.Attrs))
		for _, a := range m.Attrs {
			if a.Optional {
				fmt.Fprintf(b, "\tif m.%s != nil {\n", a.GoField)
				writeEncodeFieldAppend(b, a, "*m."+a.GoField, enumMap, "\t\t")
				b.WriteString("\t}\n")
			} else {
				writeEncodeFieldAppend(b, a, "m."+a.GoField, enumMap, "\t")
			}
		}
		fmt.Fprintf(b, "\treturn &command.Command{Name: %q, Rows: []command.Row{row}, IsLow: %v}\n", m.Notify, m.Low)
		b.WriteString("}\n\n")
	}
	fmt.Fprintf(b, "// EncodeString serializes %s directly to its wire command string.\n", m.Name)
	fmt.Fprintf(b, "func (m *%s) EncodeString() string { return m.Encode().String() }\n\n", m.Name)
}

func writeEncodeFieldAppend(b *bytes.Buffer, a MsgAttr, valExpr string, enumMap map[string]EnumDef, indent string) {
	if a.Field.Mod == "array" {
		fmtFn := elemFormatFuncExpr(a.Field.Type, enumMap)
		fmt.Fprintf(b, "%srow = appendFieldString(row, %q, formatArray(%s, %s))\n", indent, a.Field.TS, valExpr, fmtFn)
		return
	}
	switch a.Field.Type {
	case "str":
		fmt.Fprintf(b, "%srow = appendFieldString(row, %q, %s)\n", indent, a.Field.TS, valExpr)
	case "Uid", "IpAddr":
		fmt.Fprintf(b, "%srow = appendFieldString(row, %q, string(%s))\n", indent, a.Field.TS, valExpr)
	case "bool":
		fmt.Fprintf(b, "%srow = appendFieldBool(row, %q, %s)\n", indent, a.Field.TS, valExpr)
	case "f32":
		fmt.Fprintf(b, "%srow = appendFieldFloat(row, %q, float64(%s))\n", indent, a.Field.TS, valExpr)
	case "f64", "DurationMillisecondsFloat":
		fmt.Fprintf(b, "%srow = appendFieldFloat(row, %q, float64(%s))\n", indent, a.Field.TS, valExpr)
	case "i8", "i16", "i32", "i64", "DateTime", "DurationSeconds", "DurationMilliseconds":
		fmt.Fprintf(b, "%srow = appendFieldInt(row, %q, int64(%s))\n", indent, a.Field.TS, valExpr)
	case "u8", "u16", "u32", "u64", "ClientId", "ClientDbId", "ChannelId", "ServerGroupId", "ChannelGroupId", "IconId", "PermissionId", "ClientType", "Ts3ErrorCode":
		fmt.Fprintf(b, "%srow = appendFieldUint(row, %q, uint64(%s))\n", indent, a.Field.TS, valExpr)
	default:
		if ed, ok := enumMap[a.Field.Type]; ok {
			if ed.IsBitflag {
				fmt.Fprintf(b, "%srow = appendFieldUint(row, %q, uint64(%s))\n", indent, a.Field.TS, valExpr)
			} else {
				fmt.Fprintf(b, "%srow = appendFieldInt(row, %q, int64(%s))\n", indent, a.Field.TS, valExpr)
			}
			return
		}
		fmt.Fprintf(b, "%srow = appendFieldString(row, %q, fmt.Sprint(%s))\n", indent, a.Field.TS, valExpr)
	}
}

func attrGoType(a MsgAttr) string {
	t := goBaseType(a.Field.Type)
	if a.Field.Mod == "array" {
		t = "[]" + t
	}
	if a.Optional {
		t = "*" + t
	}
	return t
}

func goBaseType(specType string) string {
	switch specType {
	case "str":
		return "string"
	case "bool":
		return "bool"
	case "i8":
		return "int8"
	case "i16":
		return "int16"
	case "i32":
		return "int32"
	case "i64":
		return "int64"
	case "u8":
		return "uint8"
	case "u16":
		return "uint16"
	case "u32":
		return "uint32"
	case "u64":
		return "uint64"
	case "f32":
		return "float32"
	case "f64":
		return "float64"
	default:
		return specType
	}
}

func scalarParseCall(specType, rawVar string, enumMap map[string]EnumDef) string {
	switch specType {
	case "bool":
		return fmt.Sprintf("parseBool(%s)", rawVar)
	case "i8":
		return fmt.Sprintf("parseSigned[int8](%s, 8)", rawVar)
	case "i16":
		return fmt.Sprintf("parseSigned[int16](%s, 16)", rawVar)
	case "i32":
		return fmt.Sprintf("parseSigned[int32](%s, 32)", rawVar)
	case "i64", "DateTime", "DurationSeconds", "DurationMilliseconds":
		return fmt.Sprintf("parseSigned[%s](%s, 64)", goBaseType(specType), rawVar)
	case "u8", "ClientType":
		return fmt.Sprintf("parseUnsigned[%s](%s, 8)", goBaseType(specType), rawVar)
	case "u16", "ClientId", "Ts3ErrorCode":
		return fmt.Sprintf("parseUnsigned[%s](%s, 16)", goBaseType(specType), rawVar)
	case "u32", "PermissionId":
		return fmt.Sprintf("parseUnsigned[%s](%s, 32)", goBaseType(specType), rawVar)
	case "u64", "ClientDbId", "ChannelId", "ServerGroupId", "ChannelGroupId":
		return fmt.Sprintf("parseUnsigned[%s](%s, 64)", goBaseType(specType), rawVar)
	case "IconId":
		return fmt.Sprintf("parseIconId(%s)", rawVar)
	case "f32":
		return fmt.Sprintf("parseFloat[float32](%s, 32)", rawVar)
	case "f64", "DurationMillisecondsFloat":
		return fmt.Sprintf("parseFloat[%s](%s, 64)", goBaseType(specType), rawVar)
	default:
		if ed, ok := enumMap[specType]; ok {
			if ed.IsBitflag {
				return fmt.Sprintf("parseUnsigned[%s](%s, 32)", specType, rawVar)
			}
			return fmt.Sprintf("parseSigned[%s](%s, 32)", specType, rawVar)
		}
		panic("unsupported scalar parse type: " + specType)
	}
}

func elemParseFuncExpr(specType string, enumMap map[string]EnumDef) string {
	switch specType {
	case "str":
		return "func(s string) (string, error) { return s, nil }"
	case "Uid":
		return "func(s string) (Uid, error) { return Uid(s), nil }"
	case "IpAddr":
		return "func(s string) (IpAddr, error) { return IpAddr(s), nil }"
	default:
		return fmt.Sprintf("func(s string) (%s, error) { return %s }", goBaseType(specType), scalarParseCall(specType, "s", enumMap))
	}
}

func elemFormatFuncExpr(specType string, enumMap map[string]EnumDef) string {
	switch specType {
	case "str":
		return "func(v string) string { return v }"
	case "Uid", "IpAddr":
		return fmt.Sprintf("func(v %s) string { return string(v) }", specType)
	default:
		if ed, ok := enumMap[specType]; ok && !ed.IsBitflag {
			return fmt.Sprintf("func(v %s) string { return formatInt(int64(v)) }", specType)
		}
		return fmt.Sprintf("func(v %s) string { return formatUint(uint64(v)) }", goBaseType(specType))
	}
}

// --- Helpers ---

func asString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func asInt64(v any) int64 {
	if n, ok := v.(int64); ok {
		return n
	}
	return 0
}

func asBool(v any) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return false
}

func boolOrDefault(m map[string]any, key string, def bool) bool {
	if v, ok := m[key]; ok {
		return asBool(v)
	}
	return def
}

func snakeToPascal(s string) string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == '_' || r == '-' || r == ' '
	})
	var b strings.Builder
	for _, p := range parts {
		if p == "" {
			continue
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		b.WriteString(string(runes))
	}
	return b.String()
}

func sanitizeExportedName(s string) string {
	if s == "" {
		return "Field"
	}
	runes := []rune(s)
	runes[0] = unicode.ToUpper(runes[0])
	return string(runes)
}

func lowerCamel(s string) string {
	if s == "" {
		return ""
	}
	runes := []rune(s)
	runes[0] = unicode.ToLower(runes[0])
	return string(runes)
}

func cleanComment(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r", ""), "\n", " ")
}
