package ts3mock

import (
	"crypto/md5"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"ts3client/internal/command"
	"ts3client/internal/packet"
	"ts3client/protocol"
)

func mockAvatarPath(uid string) string {
	raw, _ := base64.StdEncoding.DecodeString(uid)
	return "/avatar_" + strings.Map(func(r rune) rune {
		return 'a' + rune(strings.IndexRune("0123456789abcdef", r))
	}, fmt.Sprintf("%x", raw))
}

func isMockIconPath(name string) bool {
	if !strings.HasPrefix(name, "/icon_") {
		return false
	}
	digits := strings.TrimPrefix(name, "/icon_")
	if digits == "" {
		return false
	}
	for i := 0; i < len(digits); i++ {
		if digits[i] < '0' || digits[i] > '9' {
			return false
		}
	}
	return true
}

// Each negotiated transfer uses a one-shot listener with a bounded lifetime.
// Avatars are stored by UID while uploads are named after the content hash; icons are download-only.
func (m *Server) startAvatarLocked(cmd *command.Command, uid string) {
	row := cmd.First()
	id := row.GetString("clientftfid")
	fail := func(code protocol.ErrorCode) {
		msg := command.NewBuilder("notifystatusfiletransfer").Param("clientftfid", id).
			ParamInt("status", int64(code)).Param("msg", code.Description())
		m.sendS2CCommandLocked(packet.TypeCommand, msg.Bytes())
	}
	name := row.GetString("name")
	isAvatar := strings.HasPrefix(name, "/avatar_")
	isIcon := isMockIconPath(name)
	if row.GetString("cid") != "0" || row.GetInt("proto") != 1 || (!isAvatar && !isIcon) {
		fail(protocol.ErrFileInvalidPath)
		return
	}
	upload := cmd.Name == "ftinitupload"
	if upload && !isAvatar {
		fail(protocol.ErrFileInvalidPath)
		return
	}
	var data []byte
	if isIcon {
		data = m.icons[name]
	} else {
		data = m.avatars[name]
	}
	start := "notifystartdownload"
	if upload {
		size := row.GetInt("size")
		if size <= 0 || size > 200*1024 || row.GetString("overwrite") != "1" || row.GetInt("resume") != 0 {
			fail(protocol.ErrFileInvalidSize)
			return
		}
		data = make([]byte, size)
		start = "notifystartupload"
	} else if len(data) == 0 {
		fail(protocol.ErrFileNotFound)
		return
	}
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		fail(protocol.ErrFileCouldNotOpenConnection)
		return
	}
	key := fmt.Sprintf("%032s", id)
	resp := command.NewBuilder(start).Param("clientftfid", id).Param("serverftfid", id).
		Param("ftkey", key).ParamInt("port", int64(ln.Addr().(*net.TCPAddr).Port)).
		Param("ip", "127.0.0.2").ParamInt("proto", 1).ParamInt("seekpos", 0).ParamInt("size", int64(len(data)))
	m.sendS2CCommandLocked(packet.TypeCommand, resp.Bytes())
	go func() {
		defer ln.Close()
		deadline := time.Now().Add(5 * time.Second)
		_ = ln.SetDeadline(deadline)
		conn, err := ln.AcceptTCP()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(deadline)
		got := make([]byte, len(key))
		if _, err := io.ReadFull(conn, got); err != nil || string(got) != key {
			return
		}
		if !upload {
			_, _ = conn.Write(data)
			return
		}
		if _, err := io.ReadFull(conn, data); err != nil || name != fmt.Sprintf("/avatar_%x", md5.Sum(data)) {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.avatars == nil {
			m.avatars = make(map[string][]byte)
		}
		m.avatars[mockAvatarPath(uid)] = data
	}()
}
