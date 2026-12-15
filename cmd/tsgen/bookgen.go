package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type BookIDRef struct {
	Struct string
	Prop   string
}

type BookProp struct {
	Name string
	Type string
	Mod  string // "", "map", "set", "array"
	Key  string // for mod="map"
	Opt  bool
	Doc  string
}

type BookStruct struct {
	Name       string
	Opt        bool
	Doc        string
	IDs        []BookIDRef
	Properties []BookProp
}

type M2BProp struct {
	From      string
	To        string
	Operation string // "", "add", "remove"
	Function  string
	ToList    []string
}

type M2BRule struct {
	From       string
	IDs        []string
	To         string
	Operation  string // "add", "update", "remove"
	Properties []M2BProp
}

func runBook(inDir, outDir, pkgName string) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}

	_, enumMap, err := loadEnums(filepath.Join(inDir, "Enums.toml"))
	if err != nil {
		return fmt.Errorf("load Enums.toml: %w", err)
	}
	msgs, err := loadMessages(filepath.Join(inDir, "Messages.toml"), enumMap)
	if err != nil {
		return fmt.Errorf("load Messages.toml: %w", err)
	}
	structs, structMap, err := loadBook(filepath.Join(inDir, "Book.toml"))
	if err != nil {
		return fmt.Errorf("load Book.toml: %w", err)
	}
	rules, err := loadMessagesToBook(filepath.Join(inDir, "MessagesToBook.toml"))
	if err != nil {
		return fmt.Errorf("load MessagesToBook.toml: %w", err)
	}

	msgMap := make(map[string]MsgDef, len(msgs))
	for _, m := range msgs {
		msgMap[m.Name] = m
	}

	modelsSrc, err := genBookModels(pkgName, structs, enumMap, structMap)
	if err != nil {
		return fmt.Errorf("genBookModels: %w", err)
	}
	syncSrc, err := genBookSync(pkgName, rules, msgMap, structMap, enumMap)
	if err != nil {
		return fmt.Errorf("genBookSync: %w", err)
	}

	if err := writeFormatted(filepath.Join(outDir, "models_gen.go"), modelsSrc); err != nil {
		return err
	}
	if err := writeFormatted(filepath.Join(outDir, "sync_gen.go"), syncSrc); err != nil {
		return err
	}

	fmt.Printf("tsgen: generated %d book structs and %d sync rules into %s\n", len(structs), len(rules), outDir)
	return nil
}

func loadBook(path string) ([]BookStruct, map[string]BookStruct, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	doc, err := parseTOML(string(raw))
	if err != nil {
		return nil, nil, err
	}
	arr, ok := doc["struct"].([]any)
	if !ok {
		return nil, nil, fmt.Errorf("missing [[struct]] array")
	}

	out := make([]BookStruct, 0, len(arr))
	byName := make(map[string]BookStruct, len(arr))
	for i, item := range arr {
		tbl, ok := item.(map[string]any)
		if !ok {
			return nil, nil, fmt.Errorf("struct[%d] is not a table", i)
		}
		bs := BookStruct{
			Name: asString(tbl["name"]),
			Opt:  asBool(tbl["opt"]),
			Doc:  asString(tbl["doc"]),
		}
		if bs.Name == "" {
			return nil, nil, fmt.Errorf("struct[%d] missing name", i)
		}
		if idArr, ok := tbl["id"].([]any); ok {
			for _, idItem := range idArr {
				idTbl, ok := idItem.(map[string]any)
				if !ok {
					return nil, nil, fmt.Errorf("struct %s id entry is not a table", bs.Name)
				}
				bs.IDs = append(bs.IDs, BookIDRef{
					Struct: asString(idTbl["struct"]),
					Prop:   asString(idTbl["prop"]),
				})
			}
		}
		if propArr, ok := tbl["properties"].([]any); ok {
			for _, pItem := range propArr {
				pt, ok := pItem.(map[string]any)
				if !ok {
					return nil, nil, fmt.Errorf("struct %s property entry is not a table", bs.Name)
				}
				bp := BookProp{
					Name: asString(pt["name"]),
					Type: asString(pt["type"]),
					Mod:  asString(pt["mod"]),
					Key:  asString(pt["key"]),
					Opt:  asBool(pt["opt"]),
					Doc:  asString(pt["doc"]),
				}
				if bp.Name == "" || bp.Type == "" {
					return nil, nil, fmt.Errorf("struct %s incomplete property %+v", bs.Name, bp)
				}
				bs.Properties = append(bs.Properties, bp)
			}
		}
		out = append(out, bs)
		byName[bs.Name] = bs
	}
	return out, byName, nil
}

func loadMessagesToBook(path string) ([]M2BRule, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	doc, err := parseTOML(string(raw))
	if err != nil {
		return nil, err
	}
	arr, ok := doc["rule"].([]any)
	if !ok {
		return nil, fmt.Errorf("missing [[rule]] array")
	}

	out := make([]M2BRule, 0, len(arr))
	for i, item := range arr {
		tbl, ok := item.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("rule[%d] is not a table", i)
		}
		r := M2BRule{
			From:      asString(tbl["from"]),
			To:        asString(tbl["to"]),
			Operation: asString(tbl["operation"]),
		}
		if idArr, ok := tbl["id"].([]any); ok {
			for _, idv := range idArr {
				r.IDs = append(r.IDs, asString(idv))
			}
		}
		if propArr, ok := tbl["properties"].([]any); ok {
			for _, pi := range propArr {
				pt, ok := pi.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("rule[%d] (%s) property is not a table", i, r.From)
				}
				mp := M2BProp{
					From:      asString(pt["from"]),
					To:        asString(pt["to"]),
					Operation: asString(pt["operation"]),
					Function:  asString(pt["function"]),
				}
				if tl, ok := pt["tolist"].([]any); ok {
					for _, tv := range tl {
						mp.ToList = append(mp.ToList, asString(tv))
					}
				}
				r.Properties = append(r.Properties, mp)
			}
		}
		if r.From == "" || r.To == "" || r.Operation == "" {
			return nil, fmt.Errorf("rule[%d] incomplete: %+v", i, r)
		}
		out = append(out, r)
	}
	return out, nil
}

func bookBaseGoType(specType string, enumMap map[string]EnumDef, structMap map[string]BookStruct) (string, error) {
	switch specType {
	case "str":
		return "string", nil
	case "bool":
		return "bool", nil
	case "i8":
		return "int8", nil
	case "i16":
		return "int16", nil
	case "i32":
		return "int32", nil
	case "i64":
		return "int64", nil
	case "u8":
		return "uint8", nil
	case "u16":
		return "uint16", nil
	case "u32":
		return "uint32", nil
	case "u64":
		return "uint64", nil
	case "f32":
		return "float32", nil
	case "f64":
		return "float64", nil
	case "Duration":
		return "time.Duration", nil
	case "MaxClients":
		return "MaxClients", nil
	case "TalkPowerRequest":
		return "TalkPowerRequest", nil
	case "SocketAddr":
		return "SocketAddr", nil
	case "EccKeyPubP256":
		return "PublicKey", nil
	}
	if _, ok := domainTypes[specType]; ok {
		return "protocol." + specType, nil
	}
	if _, ok := enumMap[specType]; ok {
		return "protocol." + specType, nil
	}
	if _, ok := structMap[specType]; ok {
		return specType, nil
	}
	return "", fmt.Errorf("unknown book type %q", specType)
}

func bookPropGoType(p BookProp, enumMap map[string]EnumDef, structMap map[string]BookStruct) (string, error) {
	base, err := bookBaseGoType(p.Type, enumMap, structMap)
	if err != nil {
		return "", err
	}
	switch p.Mod {
	case "":
		if p.Opt {
			return "*" + base, nil
		}
		return base, nil
	case "array":
		if p.Opt {
			return "*[]" + base, nil
		}
		return "[]" + base, nil
	case "set":
		return "Set[" + base + "]", nil
	case "map":
		keyType, err := bookBaseGoType(p.Key, enumMap, structMap)
		if err != nil {
			return "", fmt.Errorf("map key %q: %w", p.Key, err)
		}
		return "map[" + keyType + "]*" + base, nil
	default:
		return "", fmt.Errorf("unsupported book mod %q", p.Mod)
	}
}

func genBookModels(pkg string, structs []BookStruct, enumMap map[string]EnumDef, structMap map[string]BookStruct) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/Book.toml. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import (\n\t\"time\"\n\n\t\"ts3client/protocol\"\n)\n\n")

	for _, st := range structs {
		if st.Doc != "" {
			fmt.Fprintf(&b, "// %s: %s\n", st.Name, cleanComment(st.Doc))
		}
		fmt.Fprintf(&b, "type %s struct {\n", st.Name)
		for _, p := range st.Properties {
			goType, err := bookPropGoType(p, enumMap, structMap)
			if err != nil {
				return nil, fmt.Errorf("%s.%s: %w", st.Name, p.Name, err)
			}
			jsonTag := lowerCamel(p.Name)
			if p.Opt || p.Mod != "" {
				jsonTag += ",omitempty"
			}
			if p.Doc != "" {
				fmt.Fprintf(&b, "\t%s %s `json:%q` // %s\n", p.Name, goType, jsonTag, cleanComment(p.Doc))
			} else {
				fmt.Fprintf(&b, "\t%s %s `json:%q`\n", p.Name, goType, jsonTag)
			}
		}
		if st.Name == "Client" {
			b.WriteString("\tClientRuntime\n")
		}
		b.WriteString("}\n\n")

		// Generate deep Clone() method.
		fmt.Fprintf(&b, "// Clone returns a deep copy of %s.\n", st.Name)
		fmt.Fprintf(&b, "func (s *%s) Clone() *%s {\n", st.Name, st.Name)
		b.WriteString("\tif s == nil {\n\t\treturn nil\n\t}\n")
		b.WriteString("\tcp := *s\n")
		for _, p := range st.Properties {
			_, isNestedStruct := structMap[p.Type]
			switch p.Mod {
			case "map":
				goType, _ := bookPropGoType(p, enumMap, structMap)
				fmt.Fprintf(&b, "\tif s.%s != nil {\n", p.Name)
				fmt.Fprintf(&b, "\t\tcp.%s = make(%s, len(s.%s))\n", p.Name, goType, p.Name)
				fmt.Fprintf(&b, "\t\tfor k, v := range s.%s {\n", p.Name)
				if isNestedStruct {
					fmt.Fprintf(&b, "\t\t\tcp.%s[k] = v.Clone()\n", p.Name)
				} else {
					fmt.Fprintf(&b, "\t\t\tvCopy := *v\n\t\t\tcp.%s[k] = &vCopy\n", p.Name)
				}
				b.WriteString("\t\t}\n\t}\n")
			case "set":
				fmt.Fprintf(&b, "\tcp.%s = s.%s.Clone()\n", p.Name, p.Name)
			case "array":
				base, _ := bookBaseGoType(p.Type, enumMap, structMap)
				if p.Opt {
					fmt.Fprintf(&b, "\tif s.%s != nil {\n", p.Name)
					fmt.Fprintf(&b, "\t\tsl := append([]%s(nil), (*s.%s)...)\n", base, p.Name)
					fmt.Fprintf(&b, "\t\tcp.%s = &sl\n\t}\n", p.Name)
				} else {
					fmt.Fprintf(&b, "\tif s.%s != nil {\n", p.Name)
					fmt.Fprintf(&b, "\t\tcp.%s = append([]%s(nil), s.%s...)\n\t}\n", p.Name, base, p.Name)
				}
			case "":
				if isNestedStruct {
					if p.Opt {
						fmt.Fprintf(&b, "\tcp.%s = s.%s.Clone()\n", p.Name, p.Name)
					} else {
						fmt.Fprintf(&b, "\tcp.%s = *s.%s.Clone()\n", p.Name, p.Name)
					}
				} else if p.Type == "EccKeyPubP256" {
					fmt.Fprintf(&b, "\tcp.%s = s.%s.Clone()\n", p.Name, p.Name)
				} else if p.Opt {
					fmt.Fprintf(&b, "\tif s.%s != nil {\n", p.Name)
					fmt.Fprintf(&b, "\t\tv := *s.%s\n\t\tcp.%s = &v\n\t}\n", p.Name, p.Name)
				}
			}
		}
		b.WriteString("\treturn &cp\n}\n\n")
	}

	b.WriteString("// NewConnection creates an empty Connection with initialized entity maps.\n")
	b.WriteString("func NewConnection() *Connection {\n")
	b.WriteString("\treturn &Connection{\n")
	b.WriteString("\t\tClients:       make(map[protocol.ClientId]*Client),\n")
	b.WriteString("\t\tChannels:      make(map[protocol.ChannelId]*Channel),\n")
	b.WriteString("\t\tServerGroups:  make(map[protocol.ServerGroupId]*ServerGroup),\n")
	b.WriteString("\t\tChannelGroups: make(map[protocol.ChannelGroupId]*ChannelGroup),\n")
	b.WriteString("\t}\n}\n")

	return b.Bytes(), nil
}

func genBookSync(pkg string, rules []M2BRule, msgMap map[string]MsgDef, structMap map[string]BookStruct, enumMap map[string]EnumDef) ([]byte, error) {
	// Group rules by source message name while preserving order within each message.
	grouped := make(map[string][]M2BRule)
	for _, r := range rules {
		grouped[r.From] = append(grouped[r.From], r)
	}
	msgNames := make([]string, 0, len(grouped))
	for name := range grouped {
		msgNames = append(msgNames, name)
	}
	sort.Strings(msgNames)

	var b bytes.Buffer
	b.WriteString("// Code generated by tsgen from tsdeclarations/MessagesToBook.toml. DO NOT EDIT.\n\n")
	fmt.Fprintf(&b, "package %s\n\n", pkg)
	b.WriteString("import \"ts3client/protocol\"\n\n")

	b.WriteString("// applyMessage applies a decoded S2C protocol message to Connection according to MessagesToBook.toml.\n")
	b.WriteString("func (c *Connection) applyMessage(msg protocol.S2CMessage) (ApplyResult, bool) {\n")
	b.WriteString("\tswitch m := msg.(type) {\n")
	for _, name := range msgNames {
		fmt.Fprintf(&b, "\tcase *protocol.%s:\n", name)
		fmt.Fprintf(&b, "\t\treturn c.apply%s(m), true\n", name)
	}
	b.WriteString("\tdefault:\n")
	b.WriteString("\t\treturn ApplyResult{}, false\n")
	b.WriteString("\t}\n}\n\n")

	for _, name := range msgNames {
		msgDef, ok := msgMap[name]
		if !ok {
			return nil, fmt.Errorf("MessagesToBook references unknown message %q", name)
		}
		msgAttrs := make(map[string]MsgAttr, len(msgDef.Attrs))
		for _, a := range msgDef.Attrs {
			msgAttrs[a.GoField] = a
		}

		fmt.Fprintf(&b, "func (c *Connection) apply%s(m *protocol.%s) ApplyResult {\n", name, name)
		b.WriteString("\tvar res ApplyResult\n")
		b.WriteString("\tres.Applied = true\n")

		for ri, r := range grouped[name] {
			dstStruct, ok := structMap[r.To]
			if !ok {
				return nil, fmt.Errorf("rule %s -> %s: unknown book struct %q", r.From, r.To, r.To)
			}
			if ri > 0 {
				b.WriteString("\n")
			}
			if err := writeM2BRule(&b, r, msgDef, msgAttrs, dstStruct, structMap, enumMap); err != nil {
				return nil, fmt.Errorf("rule %s -> %s (%s): %w", r.From, r.To, r.Operation, err)
			}
		}

		b.WriteString("\treturn res\n}\n\n")
	}

	return b.Bytes(), nil
}

func writeM2BRule(b *bytes.Buffer, r M2BRule, msgDef MsgDef, msgAttrs map[string]MsgAttr, dstStruct BookStruct, structMap map[string]BookStruct, enumMap map[string]EnumDef) error {
	dstProps := make(map[string]BookProp, len(dstStruct.Properties))
	for _, p := range dstStruct.Properties {
		dstProps[p.Name] = p
	}

	handled := make(map[string]bool)
	for _, idRef := range dstStruct.IDs {
		if idRef.Struct == dstStruct.Name {
			handled[idRef.Prop] = true
		}
	}
	for _, mp := range r.Properties {
		if mp.To != "" {
			handled[mp.To] = true
		}
		for _, tl := range mp.ToList {
			handled[tl] = true
		}
	}

	// Collect implicit assignments upfront so optional nested sub-structs can build presence guards.
	type fieldAssign struct {
		dstProp BookProp
		srcAttr MsgAttr
		op      string // "", "add", "remove"
	}
	var explicitAssigns []fieldAssign
	var implicitAssigns []fieldAssign

	for _, mp := range r.Properties {
		if mp.Function != "" {
			continue
		}
		srcAttr, ok := msgAttrs[mp.From]
		if !ok {
			return fmt.Errorf("unknown source attribute %q on %s", mp.From, msgDef.Name)
		}
		dstProp, ok := dstProps[mp.To]
		if !ok {
			return fmt.Errorf("unknown target property %q on %s", mp.To, dstStruct.Name)
		}
		explicitAssigns = append(explicitAssigns, fieldAssign{
			dstProp: dstProp,
			srcAttr: srcAttr,
			op:      mp.Operation,
		})
	}
	for _, dp := range dstStruct.Properties {
		if handled[dp.Name] {
			continue
		}
		if sa, ok := msgAttrs[dp.Name]; ok {
			implicitAssigns = append(implicitAssigns, fieldAssign{
				dstProp: dp,
				srcAttr: sa,
			})
		}
	}

	writeAssignments := func(indent string) error {
		// 1. Run custom functions first (e.g. ChannelOrderCmFun inspects old dst.Parent before Parent is overwritten).
		for _, mp := range r.Properties {
			if mp.Function == "" {
				continue
			}
			switch mp.Function {
			case "VoidFun":
				// Intentionally ignore source fields colliding with ToList.
			case "ReturnFalse":
				for _, f := range mp.ToList {
					fmt.Fprintf(b, "%sdst.%s = false\n", indent, f)
				}
			case "ReturnNone", "ReturnSomeNone":
				for _, f := range mp.ToList {
					fmt.Fprintf(b, "%sdst.%s = nil\n", indent, f)
				}
			default:
				fmt.Fprintf(b, "%sc.fn%s(dst, m)\n", indent, mp.Function)
			}
		}
		// 2. Explicit mappings.
		for _, fa := range explicitAssigns {
			if err := writeCopyProp(b, indent, fa.dstProp, fa.srcAttr, fa.op, enumMap, structMap); err != nil {
				return err
			}
		}
		// 3. Implicit same-name mappings.
		for _, fa := range implicitAssigns {
			if err := writeCopyProp(b, indent, fa.dstProp, fa.srcAttr, "", enumMap, structMap); err != nil {
				return err
			}
		}
		return nil
	}

	switch r.To {
	case "Server":
		switch r.Operation {
		case "add":
			b.WriteString("\t{\n")
			b.WriteString("\t\toldPubKey := c.Server.PublicKey\n")
			b.WriteString("\t\tdst := &Server{PublicKey: oldPubKey}\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			b.WriteString("\t\tc.Server = *dst\n")
			b.WriteString("\t}\n")
		case "update":
			b.WriteString("\t{\n")
			b.WriteString("\t\tdst := &c.Server\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on Server", r.Operation)
		}

	case "OptionalServerData":
		switch r.Operation {
		case "remove":
			b.WriteString("\tc.Server.OptionalData = nil\n")
		case "update":
			b.WriteString("\t{\n")
			b.WriteString("\t\tif c.Server.OptionalData == nil {\n\t\t\tc.Server.OptionalData = &OptionalServerData{}\n\t\t}\n")
			b.WriteString("\t\tdst := c.Server.OptionalData\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on OptionalServerData", r.Operation)
		}

	case "ConnectionServerData":
		switch r.Operation {
		case "update":
			b.WriteString("\t{\n")
			b.WriteString("\t\tif c.Server.ConnectionData == nil {\n\t\t\tc.Server.ConnectionData = &ConnectionServerData{}\n\t\t}\n")
			b.WriteString("\t\tdst := c.Server.ConnectionData\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on ConnectionServerData", r.Operation)
		}

	case "Channel":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for Channel, got %v", r.IDs)
		}
		idField := r.IDs[0]
		switch r.Operation {
		case "add":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
			b.WriteString("\t\tdst := &Channel{Id: id}\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			if r.From == "ChannelCreated" {
				// Preserve channel_unique_identifier when server provides it on notifychannelcreated.
				b.WriteString("\t\tif m.Guid != nil {\n\t\t\tv := *m.Guid\n\t\t\tdst.Guid = &v\n\t\t}\n")
			}
			b.WriteString("\t\tif c.Channels == nil {\n\t\t\tc.Channels = make(map[protocol.ChannelId]*Channel)\n\t\t}\n")
			b.WriteString("\t\tc.Channels[id] = dst\n")
			b.WriteString("\t}\n")
		case "update":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tif dst, ok := c.Channels[m.%s]; ok {\n", idField)
			if r.From == "ChannelMoved" {
				b.WriteString("\t\t\tres.OldChannelID = dst.Parent\n")
				b.WriteString("\t\t\tres.OldOrder = dst.Order\n")
			}
			if err := writeAssignments("\t\t\t"); err != nil {
				return err
			}
			b.WriteString("\t\t}\n")
			b.WriteString("\t}\n")
		case "remove":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
			b.WriteString("\t\tif old, ok := c.Channels[id]; ok {\n")
			b.WriteString("\t\t\tres.RemovedChannel = old.Clone()\n")
			b.WriteString("\t\t\tdelete(c.Channels, id)\n")
			b.WriteString("\t\t\tc.onChannelDeleted(old)\n")
			b.WriteString("\t\t}\n")
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on Channel", r.Operation)
		}

	case "OptionalChannelData":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for OptionalChannelData, got %v", r.IDs)
		}
		idField := r.IDs[0]
		switch r.Operation {
		case "remove":
			fmt.Fprintf(b, "\tif ch, ok := c.Channels[m.%s]; ok {\n\t\tch.OptionalData = nil\n\t}\n", idField)
		case "update":
			// Only allocate/update OptionalChannelData if at least one mapped optional field is present.
			var guards []string
			for _, fa := range append(append([]fieldAssign(nil), explicitAssigns...), implicitAssigns...) {
				if fa.srcAttr.Optional {
					guards = append(guards, fmt.Sprintf("m.%s != nil", fa.srcAttr.GoField))
				}
			}
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tif ch, ok := c.Channels[m.%s]; ok {\n", idField)
			if len(guards) > 0 {
				fmt.Fprintf(b, "\t\t\tif %s {\n", strings.Join(guards, " || "))
				b.WriteString("\t\t\t\tif ch.OptionalData == nil {\n\t\t\t\t\tch.OptionalData = &OptionalChannelData{}\n\t\t\t\t}\n")
				b.WriteString("\t\t\t\tdst := ch.OptionalData\n")
				if err := writeAssignments("\t\t\t\t"); err != nil {
					return err
				}
				b.WriteString("\t\t\t}\n")
			} else {
				b.WriteString("\t\t\tif ch.OptionalData == nil {\n\t\t\t\tch.OptionalData = &OptionalChannelData{}\n\t\t\t}\n")
				b.WriteString("\t\t\tdst := ch.OptionalData\n")
				if err := writeAssignments("\t\t\t"); err != nil {
					return err
				}
			}
			b.WriteString("\t\t}\n")
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on OptionalChannelData", r.Operation)
		}

	case "Client":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for Client, got %v", r.IDs)
		}
		idField := r.IDs[0]
		switch r.Operation {
		case "add":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
			b.WriteString("\t\tdst := &Client{Id: id}\n")
			if err := writeAssignments("\t\t"); err != nil {
				return err
			}
			b.WriteString("\t\tif c.Clients == nil {\n\t\t\tc.Clients = make(map[protocol.ClientId]*Client)\n\t\t}\n")
			b.WriteString("\t\tc.Clients[id] = dst\n")
			b.WriteString("\t\tc.onClientEntered(dst)\n")
			b.WriteString("\t}\n")
		case "update":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tif dst, ok := c.Clients[m.%s]; ok {\n", idField)
			if r.From == "ClientMoved" {
				b.WriteString("\t\t\tres.OldChannelID = dst.Channel\n")
			}
			if err := writeAssignments("\t\t\t"); err != nil {
				return err
			}
			if r.From == "ClientChannelGroupChanged" {
				b.WriteString("\t\t\tc.onClientChannelGroupChanged(dst, m)\n")
			}
			b.WriteString("\t\t}\n")
			b.WriteString("\t}\n")
		case "remove":
			b.WriteString("\t{\n")
			fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
			b.WriteString("\t\tif old, ok := c.Clients[id]; ok {\n")
			b.WriteString("\t\t\tres.RemovedClient = old.Clone()\n")
			b.WriteString("\t\t\tdelete(c.Clients, id)\n")
			b.WriteString("\t\t}\n")
			b.WriteString("\t}\n")
		default:
			return fmt.Errorf("unsupported operation %q on Client", r.Operation)
		}

	case "OptionalClientData":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for OptionalClientData, got %v", r.IDs)
		}
		idField := r.IDs[0]
		if r.Operation != "update" {
			return fmt.Errorf("unsupported operation %q on OptionalClientData", r.Operation)
		}
		var guards []string
		for _, fa := range append(append([]fieldAssign(nil), explicitAssigns...), implicitAssigns...) {
			if fa.srcAttr.Optional {
				guards = append(guards, fmt.Sprintf("m.%s != nil", fa.srcAttr.GoField))
			}
		}
		b.WriteString("\t{\n")
		fmt.Fprintf(b, "\t\tif cl, ok := c.Clients[m.%s]; ok {\n", idField)
		if len(guards) > 0 {
			fmt.Fprintf(b, "\t\t\tif %s {\n", strings.Join(guards, " || "))
			b.WriteString("\t\t\t\tif cl.OptionalData == nil {\n\t\t\t\t\tcl.OptionalData = &OptionalClientData{}\n\t\t\t\t}\n")
			b.WriteString("\t\t\t\tdst := cl.OptionalData\n")
			if err := writeAssignments("\t\t\t\t"); err != nil {
				return err
			}
			b.WriteString("\t\t\t}\n")
		} else {
			b.WriteString("\t\t\tif cl.OptionalData == nil {\n\t\t\t\tcl.OptionalData = &OptionalClientData{}\n\t\t\t}\n")
			b.WriteString("\t\t\tdst := cl.OptionalData\n")
			if err := writeAssignments("\t\t\t"); err != nil {
				return err
			}
		}
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")

	case "ConnectionClientData":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for ConnectionClientData, got %v", r.IDs)
		}
		idField := r.IDs[0]
		if r.Operation != "update" {
			return fmt.Errorf("unsupported operation %q on ConnectionClientData", r.Operation)
		}
		b.WriteString("\t{\n")
		fmt.Fprintf(b, "\t\tif cl, ok := c.Clients[m.%s]; ok {\n", idField)
		b.WriteString("\t\t\tif cl.ConnectionData == nil {\n\t\t\t\tcl.ConnectionData = &ConnectionClientData{}\n\t\t\t}\n")
		b.WriteString("\t\t\tdst := cl.ConnectionData\n")
		if err := writeAssignments("\t\t\t"); err != nil {
			return err
		}
		b.WriteString("\t\t}\n")
		b.WriteString("\t}\n")

	case "ServerGroup":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for ServerGroup, got %v", r.IDs)
		}
		idField := r.IDs[0]
		b.WriteString("\t{\n")
		fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
		b.WriteString("\t\tdst := &ServerGroup{Id: id}\n")
		if err := writeAssignments("\t\t"); err != nil {
			return err
		}
		b.WriteString("\t\tif c.ServerGroups == nil {\n\t\t\tc.ServerGroups = make(map[protocol.ServerGroupId]*ServerGroup)\n\t\t}\n")
		b.WriteString("\t\tc.ServerGroups[id] = dst\n")
		b.WriteString("\t}\n")

	case "ChannelGroup":
		if len(r.IDs) != 1 {
			return fmt.Errorf("expected 1 ID for ChannelGroup, got %v", r.IDs)
		}
		idField := r.IDs[0]
		b.WriteString("\t{\n")
		fmt.Fprintf(b, "\t\tid := m.%s\n", idField)
		b.WriteString("\t\tdst := &ChannelGroup{Id: id}\n")
		if err := writeAssignments("\t\t"); err != nil {
			return err
		}
		b.WriteString("\t\tif c.ChannelGroups == nil {\n\t\t\tc.ChannelGroups = make(map[protocol.ChannelGroupId]*ChannelGroup)\n\t\t}\n")
		b.WriteString("\t\tc.ChannelGroups[id] = dst\n")
		b.WriteString("\t}\n")

	default:
		return fmt.Errorf("unsupported book target struct %q", r.To)
	}

	return nil
}

func writeCopyProp(b *bytes.Buffer, indent string, dst BookProp, src MsgAttr, op string, enumMap map[string]EnumDef, structMap map[string]BookStruct) error {
	// Set element add/remove operations.
	if dst.Mod == "set" && (op == "add" || op == "remove") {
		valExpr := "m." + src.GoField
		if src.Optional {
			fmt.Fprintf(b, "%sif m.%s != nil {\n", indent, src.GoField)
			valExpr = "*m." + src.GoField
			indent += "\t"
		}
		if op == "add" {
			fmt.Fprintf(b, "%sdst.%s.Add(%s)\n", indent, dst.Name, valExpr)
		} else {
			fmt.Fprintf(b, "%sdst.%s.Remove(%s)\n", indent, dst.Name, valExpr)
		}
		if src.Optional {
			fmt.Fprintf(b, "%s}\n", indent[:len(indent)-1])
		}
		return nil
	}

	// Array -> Set replacement.
	if dst.Mod == "set" && src.Field.Mod == "array" {
		if src.Optional {
			fmt.Fprintf(b, "%sif m.%s != nil {\n", indent, src.GoField)
			fmt.Fprintf(b, "%s\tdst.%s = NewSet(*m.%s)\n", indent, dst.Name, src.GoField)
			fmt.Fprintf(b, "%s}\n", indent)
		} else {
			fmt.Fprintf(b, "%sdst.%s = NewSet(m.%s)\n", indent, dst.Name, src.GoField)
		}
		return nil
	}

	// Array -> Array copy.
	if dst.Mod == "array" && src.Field.Mod == "array" {
		base, err := bookBaseGoType(dst.Type, enumMap, structMap)
		if err != nil {
			return err
		}
		if src.Optional {
			fmt.Fprintf(b, "%sif m.%s != nil {\n", indent, src.GoField)
			fmt.Fprintf(b, "%s\tdst.%s = append([]%s(nil), (*m.%s)...)\n", indent, dst.Name, base, src.GoField)
			fmt.Fprintf(b, "%s}\n", indent)
		} else {
			fmt.Fprintf(b, "%sdst.%s = append([]%s(nil), m.%s...)\n", indent, dst.Name, base, src.GoField)
		}
		return nil
	}

	// Scalar / domain / enum / duration copy.
	convExpr := func(rawExpr string) (string, error) {
		if dst.Type == "Duration" {
			switch src.Field.Type {
			case "DurationSeconds", "DurationMilliseconds", "DurationMillisecondsFloat":
				return rawExpr + ".Duration()", nil
			default:
				return "", fmt.Errorf("cannot convert %s to Duration", src.Field.Type)
			}
		}
		dstGo, err := bookBaseGoType(dst.Type, enumMap, structMap)
		if err != nil {
			return "", err
		}
		srcGo := goBaseType(src.Field.Type)
		if _, ok := domainTypes[src.Field.Type]; ok {
			srcGo = "protocol." + src.Field.Type
		} else if _, ok := enumMap[src.Field.Type]; ok {
			srcGo = "protocol." + src.Field.Type
		}
		if dstGo == srcGo {
			return rawExpr, nil
		}
		// Allow safe explicit conversion between compatible numeric/string scalar types.
		return fmt.Sprintf("%s(%s)", dstGo, rawExpr), nil
	}

	if src.Optional {
		rawExpr := "*m." + src.GoField
		if dst.Type == "Duration" {
			rawExpr = "(*m." + src.GoField + ")"
		}
		expr, err := convExpr(rawExpr)
		if err != nil {
			return fmt.Errorf("%s -> %s: %w", src.GoField, dst.Name, err)
		}
		fmt.Fprintf(b, "%sif m.%s != nil {\n", indent, src.GoField)
		if dst.Opt {
			fmt.Fprintf(b, "%s\tv := %s\n%s\tdst.%s = &v\n", indent, expr, indent, dst.Name)
		} else {
			fmt.Fprintf(b, "%s\tdst.%s = %s\n", indent, dst.Name, expr)
		}
		fmt.Fprintf(b, "%s}\n", indent)
		return nil
	}

	expr, err := convExpr("m." + src.GoField)
	if err != nil {
		return fmt.Errorf("%s -> %s: %w", src.GoField, dst.Name, err)
	}
	if dst.Opt {
		fmt.Fprintf(b, "%s{\n%s\tv := %s\n%s\tdst.%s = &v\n%s}\n", indent, indent, expr, indent, dst.Name, indent)
	} else {
		fmt.Fprintf(b, "%sdst.%s = %s\n", indent, dst.Name, expr)
	}
	return nil
}
