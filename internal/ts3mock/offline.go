package ts3mock

import (
	"slices"
	"strings"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/packet"
	"ts3client/protocol"
)

type mockMessage struct {
	id                      uint32
	from, to, subject, body string
	read                    bool
	sent                    int64
}

type mockMailbox struct {
	next uint32
	rows []mockMessage
}

// handleMailLocked only delivers within this local mock server.
func (m *Server) handleMailLocked(cmd *command.Command, uid string, clid uint16) protocol.ErrorCode {
	box := &m.mail
	row := cmd.First()
	switch cmd.Name {
	case "messageadd":
		box.next++
		box.rows = append(box.rows, mockMessage{
			id: box.next, from: uid, to: row.GetString("cluid"), subject: row.GetString("subject"),
			body: row.GetString("message"), sent: time.Now().Unix(),
		})
	case "messagelist":
		var rows []string
		for _, msg := range box.rows {
			if msg.to != uid {
				continue
			}
			part := command.NewBuilder("").ParamUint("msgid", uint64(msg.id)).
				Param("cluid", msg.from).Param("subject", msg.subject).
				ParamInt("timestamp", msg.sent).ParamBool("flag_read", msg.read)
			rows = append(rows, strings.TrimSpace(part.String()))
		}
		if len(rows) == 0 {
			return protocol.ErrDatabaseEmptyResult
		}
		m.sendS2CCommandLocked(packet.TypeCommand, []byte("notifymessagelist "+strings.Join(rows, "|")))
		return protocol.ErrOk
	default:
		id := uint32(row.GetInt("msgid"))
		i := slices.IndexFunc(box.rows, func(msg mockMessage) bool { return msg.id == id && msg.to == uid })
		if i < 0 {
			return protocol.ErrMessageInvalidId
		}
		msg := &box.rows[i]
		switch cmd.Name {
		case "messageget":
			body := command.NewBuilder("notifymessage").ParamUint("msgid", uint64(msg.id)).
				Param("cluid", msg.from).Param("subject", msg.subject).
				ParamInt("timestamp", msg.sent).Param("message", msg.body)
			m.sendS2CCommandLocked(packet.TypeCommand, body.Bytes())
			return protocol.ErrOk
		case "messagedel":
			box.rows = slices.Delete(box.rows, i, i+1)
		case "messageupdateflag":
			msg.read = row.GetInt("flag") != 0
		}
	}
	unread := 0
	for _, msg := range box.rows {
		if msg.to == uid && !msg.read {
			unread++
		}
	}
	notification := command.NewBuilder("notifyclientupdated").ParamUint("clid", uint64(clid)).ParamInt("client_unread_messages", int64(unread))
	m.sendS2CCommandLocked(packet.TypeCommand, notification.Bytes())
	return protocol.ErrOk
}
