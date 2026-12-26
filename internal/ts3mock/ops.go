package ts3mock

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/packet"
	"ts3client/protocol"
)

type mockComplain struct {
	tcldbid uint64
	tname   string
	fcldbid uint64
	fname   string
	message string
	ts      int64
}

type mockTempPassword struct {
	nickname string
	uid      string
	desc     string
	pw       string
	start    int64
	end      int64
	tcid     uint64
	tcpw     string
}

type mockOpsErr struct {
	code  protocol.ErrorCode
	msg   string
	extra string
}

type mockOpsState struct {
	lastChatClosedID  uint16
	lastChatClosedUID string
	complains         []mockComplain
	tempPasswords     []mockTempPassword
	logs              []string
	instanceLogs      []string
	lastLogQuery      string
	errByCmd          map[string]mockOpsErr
}

// LastChatClosed returns the most recent clientchatclosed target observed by the mock server.
func (m *Server) LastChatClosed() (uint16, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ops.lastChatClosedID, m.ops.lastChatClosedUID
}

// SeedServerLogs configures log lines returned by logview for virtual server or instance logs.
func (m *Server) SeedServerLogs(instance bool, lines ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := append([]string(nil), lines...)
	if instance {
		m.ops.instanceLogs = cp
	} else {
		m.ops.logs = cp
	}
}

// LastLogQuery returns the last raw logview query flags seen by the mock server.
func (m *Server) LastLogQuery() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.ops.lastLogQuery
}

// InjectOpsError configures a custom error response (including msg/extra_msg) for an ops command.
func (m *Server) InjectOpsError(cmdName string, code protocol.ErrorCode, msg, extra string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ops.errByCmd == nil {
		m.ops.errByCmd = make(map[string]mockOpsErr)
	}
	m.ops.errByCmd[cmdName] = mockOpsErr{code: code, msg: msg, extra: extra}
}

// ClearOpsErrors removes all custom ops error injections.
func (m *Server) ClearOpsErrors() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ops.errByCmd = nil
}

func (m *Server) mockNameForDBID(dbid uint64) string {
	switch dbid {
	case 100:
		return "Self"
	case 200:
		return "Alice"
	case 300:
		return "Offline"
	default:
		return fmt.Sprintf("user-%d", dbid)
	}
}

func (m *Server) handleOpsLocked(cmd *command.Command, curUID, curNick string) (protocol.ErrorCode, string, string) {
	if injected, ok := m.ops.errByCmd[cmd.Name]; ok {
		return injected.code, injected.msg, injected.extra
	}
	row := cmd.First()
	switch cmd.Name {
	case "clientchatclosed":
		m.ops.lastChatClosedID = uint16(row.GetInt("clid"))
		m.ops.lastChatClosedUID = row.GetString("cluid")
		return protocol.ErrOk, "ok", ""

	case "complainlist":
		target := uint64(row.GetInt("tcldbid"))
		var rows []string
		for _, c := range m.ops.complains {
			if target != 0 && c.tcldbid != target {
				continue
			}
			part := command.NewBuilder("").
				ParamUint("tcldbid", c.tcldbid).
				Param("tname", c.tname).
				ParamUint("fcldbid", c.fcldbid).
				Param("fname", c.fname).
				Param("message", c.message).
				ParamInt("timestamp", c.ts)
			rows = append(rows, strings.TrimSpace(part.String()))
		}
		if len(rows) == 0 {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		m.sendS2CCommandLocked(packet.TypeCommand, []byte("notifycomplainlist "+strings.Join(rows, "|")))
		return protocol.ErrOk, "ok", ""

	case "complainadd":
		target := uint64(row.GetInt("tcldbid"))
		msg := row.GetString("message")
		if target == 0 || msg == "" {
			return protocol.ErrParameterMissing, protocol.ErrParameterMissing.Description(), ""
		}
		m.ops.complains = append(m.ops.complains, mockComplain{
			tcldbid: target,
			tname:   m.mockNameForDBID(target),
			fcldbid: 100,
			fname:   curNick,
			message: msg,
			ts:      time.Now().Unix(),
		})
		return protocol.ErrOk, "ok", ""

	case "complaindel":
		target := uint64(row.GetInt("tcldbid"))
		from := uint64(row.GetInt("fcldbid"))
		idx := slices.IndexFunc(m.ops.complains, func(c mockComplain) bool {
			return c.tcldbid == target && c.fcldbid == from
		})
		if idx < 0 {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		m.ops.complains = slices.Delete(m.ops.complains, idx, idx+1)
		return protocol.ErrOk, "ok", ""

	case "complaindelall":
		target := uint64(row.GetInt("tcldbid"))
		m.ops.complains = slices.DeleteFunc(m.ops.complains, func(c mockComplain) bool {
			return c.tcldbid == target
		})
		return protocol.ErrOk, "ok", ""

	case "servertemppasswordlist":
		if len(m.ops.tempPasswords) == 0 {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		var rows []string
		for _, tp := range m.ops.tempPasswords {
			part := command.NewBuilder("").
				Param("nickname", tp.nickname).
				Param("uid", tp.uid).
				Param("desc", tp.desc).
				Param("pw_clear", tp.pw).
				ParamInt("start", tp.start).
				ParamInt("end", tp.end).
				ParamUint("tcid", tp.tcid).
				Param("tcpw", tp.tcpw)
			rows = append(rows, strings.TrimSpace(part.String()))
		}
		m.sendS2CCommandLocked(packet.TypeCommand, []byte("notifyservertemppasswordlist "+strings.Join(rows, "|")))
		return protocol.ErrOk, "ok", ""

	case "servertemppasswordadd":
		pw := row.GetString("pw")
		dur := row.GetInt("duration")
		if pw == "" || dur <= 0 {
			return protocol.ErrParameterInvalid, protocol.ErrParameterInvalid.Description(), ""
		}
		if slices.ContainsFunc(m.ops.tempPasswords, func(tp mockTempPassword) bool { return tp.pw == pw }) {
			return protocol.ErrDatabaseDuplicateEntry, protocol.ErrDatabaseDuplicateEntry.Description(), ""
		}
		now := time.Now().Unix()
		m.ops.tempPasswords = append(m.ops.tempPasswords, mockTempPassword{
			nickname: curNick,
			uid:      curUID,
			desc:     row.GetString("desc"),
			pw:       pw,
			start:    now,
			end:      now + dur,
			tcid:     uint64(row.GetInt("tcid")),
			tcpw:     row.GetString("tcpw"),
		})
		return protocol.ErrOk, "ok", ""

	case "servertemppassworddel":
		pw := row.GetString("pw")
		idx := slices.IndexFunc(m.ops.tempPasswords, func(tp mockTempPassword) bool { return tp.pw == pw })
		if idx < 0 {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		m.ops.tempPasswords = slices.Delete(m.ops.tempPasswords, idx, idx+1)
		return protocol.ErrOk, "ok", ""

	case "logview":
		lines := int(row.GetInt("lines"))
		if lines <= 0 {
			lines = 100
		}
		reverse := row.GetInt("reverse") != 0
		instance := row.GetInt("instance") != 0
		beginPos, hasBegin := row.Get("begin_pos")
		offset := uint64(0)
		if hasBegin {
			offset = uint64(row.GetInt("begin_pos"))
		}
		m.ops.lastLogQuery = fmt.Sprintf("lines=%d reverse=%t instance=%t begin=%s", lines, reverse, instance, beginPos)
		src := m.ops.logs
		if instance {
			src = m.ops.instanceLogs
		}
		if len(src) == 0 || int(offset) >= len(src) {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		// Copy slice so reverse never mutates stored order.
		var selected []string
		if reverse {
			end := len(src) - int(offset)
			start := max(0, end-lines)
			for i := end - 1; i >= start; i-- {
				selected = append(selected, src[i])
			}
		} else {
			start := int(offset)
			end := min(len(src), start+lines)
			selected = append(selected, src[start:end]...)
		}
		if len(selected) == 0 {
			return protocol.ErrDatabaseEmptyResult, protocol.ErrDatabaseEmptyResult.Description(), ""
		}
		fileSize := uint64(len(src))
		lastPos := offset + uint64(len(selected))
		var rows []string
		for i, line := range selected {
			b := command.NewBuilder("")
			// Put last_pos and file_size only on row 0 to verify row-0 inheritance in ParseServerLog.
			if i == 0 {
				b.ParamUint("last_pos", lastPos).ParamUint("file_size", fileSize)
			}
			b.Param("l", line)
			rows = append(rows, strings.TrimSpace(b.String()))
		}
		m.sendS2CCommandLocked(packet.TypeCommand, []byte("notifyserverlog "+strings.Join(rows, "|")))
		return protocol.ErrOk, "ok", ""

	case "bandelall":
		m.bans = nil
		return protocol.ErrOk, "ok", ""
	}
	return protocol.ErrCommandNotFound, protocol.ErrCommandNotFound.Description(), ""
}
