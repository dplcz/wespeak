package ts3mock

import (
	"strings"

	"ts3client/internal/command"
	"ts3client/internal/packet"
	"ts3client/protocol"
)

// DisableDirectoryCommands simulates servers whose normal client protocol
// lacks some of the ServerQuery-only requests.
func (m *Server) DisableDirectoryCommands(names ...string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.directoryUnsupported = make(map[string]bool)
	for _, name := range names {
		m.directoryUnsupported[name] = true
	}
}

func (m *Server) directoryCommandLocked(cmd *command.Command, clid uint16, uid, nick string) protocol.ErrorCode {
	if m.directoryUnsupported[cmd.Name] {
		return protocol.ErrCommandNotFound
	}
	row := cmd.First()
	pattern := strings.ToLower(row.GetString("pattern"))
	found := false
	send := func(b *command.Builder) { m.sendS2CCommandLocked(packet.TypeCommand, b.Bytes()); found = true }
	type member struct {
		id, clid               int64
		uid, name, description string
	}
	members := []member{{100, int64(clid), uid, nick, ""}, {200, 20, "aliceUID123=", "Alice", ""}}
	if !m.directoryDeleted {
		members = append(members, member{300, 0, "offline+uid/=", "Offline 用户", m.directoryDescription})
	}
	if cmd.Name == "channelfind" {
		for i, name := range []string{"Lobby", "饥", "Locked", "Music"} {
			if strings.Contains(strings.ToLower(name), pattern) {
				send(command.NewBuilder("notifychannelfind").ParamInt("cid", int64(i+1)).Param("channel_name", name))
			}
		}
	}
	for i, r := range members {
		matchDB := row.GetInt("cldbid") == r.id
		matchUID := row.GetString("cluid") == r.uid
		matchName := strings.Contains(strings.ToLower(r.name), pattern)
		switch cmd.Name {
		case "clientdblist", "clientdbfind", "clientdbinfo":
			if cmd.Name == "clientdblist" {
				a := row.GetInt("start")
				if int64(i) < a || int64(i) >= a+row.GetInt("duration") {
					continue
				}
			} else if cmd.Name == "clientdbfind" && !matchName || cmd.Name == "clientdbinfo" && !matchDB {
				continue
			}
			idKey := "cldbid"
			if cmd.Name == "clientdbinfo" {
				idKey = "client_database_id"
			}
			send(command.NewBuilder("notify"+cmd.Name).ParamInt(idKey, r.id).Param("client_unique_identifier", r.uid).Param("client_nickname", r.name).
				Param("client_description", r.description).ParamInt("client_created", 1650000000).ParamInt("client_lastconnected", 1700000000).
				ParamInt("client_totalconnections", 5).Param("client_lastip", "192.0.2.22"))
		case "clientgetnamefromdbid", "clientgetnamefromuid", "clientgetdbidfromuid":
			if cmd.Name == "clientgetnamefromdbid" && !matchDB || cmd.Name != "clientgetnamefromdbid" && !matchUID {
				continue
			}
			name := strings.Replace(cmd.Name, "clientget", "notifyclient", 1)
			b := command.NewBuilder(name).ParamInt("cldbid", r.id).Param("cluid", r.uid)
			if cmd.Name != "clientgetdbidfromuid" {
				b.Param("name", r.name)
			}
			send(b)
		case "clientgetuidfromclid":
			if r.clid != 0 && row.GetInt("clid") == r.clid {
				send(command.NewBuilder("notifyclientuidfromclid").Param("cluid", r.uid).ParamInt("clid", r.clid).Param("nickname", r.name))
			}
		case "clientgetids":
			if r.clid != 0 && matchUID {
				send(command.NewBuilder("notifyclientids").Param("cluid", r.uid).ParamInt("clid", r.clid).Param("name", r.name))
			}
		case "clientfind":
			if r.clid != 0 && matchName {
				send(command.NewBuilder("notifyclientfind").ParamInt("clid", r.clid).Param("client_nickname", r.name))
			}
		case "clientdbedit", "clientdbdelete":
			if !matchDB || r.id != 300 {
				continue
			}
			if cmd.Name == "clientdbedit" {
				value, ok := row.Get("client_description")
				if !ok {
					return protocol.ErrParameterMissing
				}
				m.directoryDescription = value
			} else {
				m.directoryDeleted = true
			}
			return protocol.ErrOk
		}
	}
	if !found {
		return protocol.ErrDatabaseEmptyResult
	}
	return protocol.ErrOk
}
