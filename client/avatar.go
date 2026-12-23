package client

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"ts3client/protocol"
	"ts3client/transport"
)

// MaxAvatarBytes limits both directions, independent of server permissions.
const MaxAvatarBytes = 200 * 1024

// MaxIconBytes caps custom server/channel/group/client icon downloads.
const MaxIconBytes = 64 * 1024

// iconPath returns the TS3 file-transfer path for a custom icon ID.
func iconPath(iconID uint32) (string, error) {
	if iconID == 0 {
		return "", errors.New("client: invalid icon ID")
	}
	return fmt.Sprintf("/icon_%d", iconID), nil
}

// TS3 stores avatars in channel 0 under the owner's UID, with each nibble
// represented by one of the letters a..p instead of hexadecimal digits.
func avatarPath(uid string) (string, error) {
	if len(uid) != 28 {
		return "", errors.New("client: invalid avatar UID")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(uid)
	if err != nil || len(raw) != 20 {
		return "", errors.New("client: invalid avatar UID")
	}
	name := []byte("/avatar_")
	for _, b := range raw {
		name = append(name, 'a'+(b>>4), 'a'+(b&15))
	}
	return string(name), nil
}

// DownloadAvatar fetches a user's encoded avatar. The caller must validate the
// content against the advertised avatar hash and limit decoded image dimensions.
func (c *Client) DownloadAvatar(ctx context.Context, uid string) ([]byte, error) {
	name, err := avatarPath(uid)
	if err != nil {
		return nil, err
	}
	return c.transferAvatar(ctx, name, nil, MaxAvatarBytes)
}

// DownloadIcon fetches a custom server/channel/group/client icon from channel 0.
// Callers should skip built-in TS3 icon IDs (1..1000) and validate decoded dimensions.
func (c *Client) DownloadIcon(ctx context.Context, iconID uint32) ([]byte, error) {
	name, err := iconPath(iconID)
	if err != nil {
		return nil, err
	}
	return c.transferAvatar(ctx, name, nil, MaxIconBytes)
}

// UploadAvatar uploads an encoded image for our own identity and returns its
// TS3 client_flag_avatar value after the server accepts the profile update.
func (c *Client) UploadAvatar(ctx context.Context, data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxAvatarBytes {
		return "", protocol.ErrFileInvalidSize
	}
	// This is the TS3 image identifier, not an authentication mechanism.
	hash := fmt.Sprintf("%x", md5.Sum(data))
	if _, err := c.transferAvatar(ctx, "/avatar_"+hash, data, MaxAvatarBytes); err != nil {
		return "", err
	}
	return hash, nil
}

type avatarTransfer struct {
	id         uint16
	tr         *transport.Client
	cancel     context.CancelCauseFunc
	start      chan protocol.S2CMessage
	verifyName string // only set while waiting for notifyfileinfo, under c.mu
	storedSize chan uint64
}

func (c *Client) beginAvatar(upload bool, cancel context.CancelCauseFunc) (*avatarTransfer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, ErrClientClosed
	}
	if c.tr == nil {
		return nil, ErrNotConnected
	}
	if upload && c.avatarUpload != nil {
		return nil, protocol.ErrFileAlreadyInUse
	}
	if len(c.avatars) >= 65535 {
		return nil, protocol.ErrFileTransferLimitReached
	}
	if c.avatars == nil {
		c.avatars = make(map[uint16]*avatarTransfer)
	}
	for {
		c.avatarSeq++
		if c.avatarSeq != 0 && c.avatars[c.avatarSeq] == nil {
			break
		}
	}
	t := &avatarTransfer{
		id: c.avatarSeq, tr: c.tr, cancel: cancel,
		start: make(chan protocol.S2CMessage, 1),
	}
	c.avatars[t.id] = t
	if upload {
		t.storedSize = make(chan uint64, 1)
		c.avatarUpload = t
	}
	return t, nil
}

// The command acknowledgement and transfer notifications are independent.
// Never block the UDP reader on a slow, canceled, or duplicate TCP transfer.
func (c *Client) handleAvatar(gen uint64, msgs []protocol.S2CMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || gen != c.sessionGen {
		return
	}
	for _, msg := range msgs {
		var id uint16
		switch m := msg.(type) {
		case *protocol.FileDownload:
			id = m.ClientFiletransferId
		case *protocol.FileUpload:
			id = m.ClientFiletransferId
		case *protocol.FiletransferStatus:
			if t := c.avatars[m.ClientFiletransferId]; t != nil && t.tr == c.tr &&
				m.Status != protocol.ErrOk && m.Status != protocol.ErrFileTransferComplete {
				t.cancel(&protocol.TS3Error{Code: m.Status})
			}
			continue
		case *protocol.FileInfo:
			t := c.avatarUpload
			if t != nil && t.tr == c.tr && t.verifyName != "" && m.ChannelId == 0 &&
				strings.TrimPrefix(m.Name, "/") == t.verifyName {
				select {
				case t.storedSize <- m.Size:
				default:
				}
			}
			continue
		}
		if t := c.avatars[id]; t != nil && t.tr == c.tr {
			select {
			case t.start <- msg:
			default:
			}
		}
	}
}

func (c *Client) transferAvatar(ctx context.Context, name string, data []byte, maxBytes uint64) (out []byte, err error) {
	ctx, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t, err := c.beginAvatar(data != nil, cancel)
	if err != nil {
		return nil, err
	}
	defer func() {
		c.mu.Lock()
		delete(c.avatars, t.id)
		if c.avatarUpload == t {
			c.avatarUpload = nil
		}
		c.mu.Unlock()
		if cause := context.Cause(ctx); cause != nil {
			out, err = nil, cause
		}
	}()
	go func() {
		select {
		case <-t.tr.Done():
			cancel(transport.ErrConnectionClosed)
		case <-ctx.Done():
		}
	}()

	var init protocol.C2SMessage = &protocol.InitDownload{ClientFiletransferId: t.id, Name: name, Protocol: 1}
	if data != nil {
		init = &protocol.InitUpload{
			ClientFiletransferId: t.id, Name: name, Protocol: 1,
			Size: uint64(len(data)), Overwrite: true,
		}
	}
	if err := t.send(ctx, init); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case msg := <-t.start:
		switch m := msg.(type) {
		case *protocol.FileDownload:
			if data != nil || m.Protocol > 1 {
				return nil, errors.New("client: unexpected avatar download response")
			}
			if m.Size == 0 || m.Size > maxBytes {
				return nil, protocol.ErrFileInvalidSize
			}
			buf := make([]byte, m.Size)
			if err := avatarTCP(ctx, t.tr.RemoteIP(), m.Port, m.FiletransferKey, buf, false); err != nil {
				return nil, err
			}
			return buf, nil
		case *protocol.FileUpload:
			if data == nil || m.Protocol > 1 || m.SeekPosition != 0 {
				return nil, errors.New("client: unexpected avatar upload response")
			}
			if err := avatarTCP(ctx, t.tr.RemoteIP(), m.Port, m.FiletransferKey, data, true); err != nil {
				return nil, err
			}
			return nil, c.confirmAvatar(ctx, t, strings.TrimPrefix(name, "/avatar_"), len(data))
		default:
			return nil, errors.New("client: unexpected avatar response")
		}
	}
}

// A refusal can arrive during TCP I/O, before the next command is queued.
func (t *avatarTransfer) send(ctx context.Context, msg protocol.C2SMessage) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return t.tr.SendMessageAndWait(ctx, msg)
}

// TS3 reports failures asynchronously and does not send a success status
// on upload. Verify the stored file before announcing the new avatar.
func (c *Client) confirmAvatar(ctx context.Context, t *avatarTransfer, hash string, size int) error {
	uid, err := t.tr.Identity().UID()
	if err != nil {
		return err
	}
	path, err := avatarPath(uid)
	if err != nil {
		return err
	}
	c.mu.Lock()
	t.verifyName = strings.TrimPrefix(path, "/")
	c.mu.Unlock()
	if err := t.send(ctx, &protocol.FileInfoRequest{Name: path}); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case n := <-t.storedSize:
		if n != uint64(size) {
			return protocol.ErrFileInvalidSize
		}
	}
	return t.send(ctx, &protocol.ClientUpdate{AvatarHash: &hash})
}

// Never forward the transfer key or photo to an address from a notification.
// Dial only the established UDP peer at the negotiated file-transfer port.
func avatarTCP(ctx context.Context, ip netip.Addr, port uint16, key string, buf []byte, upload bool) error {
	if !ip.IsValid() || port == 0 || len(key) != 32 || strings.ContainsAny(key, "\r\n") {
		return errors.New("client: invalid avatar transfer parameters")
	}
	if _, err := base64.RawStdEncoding.DecodeString(key); err != nil {
		return errors.New("client: invalid avatar transfer key")
	}
	addr := netip.AddrPortFrom(ip, port).String()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if _, err := io.WriteString(conn, key); err != nil {
		return err
	}
	if !upload {
		_, err := io.ReadFull(conn, buf)
		return err
	}
	if _, err := conn.Write(buf); err != nil {
		return err
	}
	// A premature client FIN may abort a classic TS3 upload.
	var extra [1]byte
	if _, err := conn.Read(extra[:]); err != io.EOF {
		if err == nil {
			return errors.New("client: unexpected avatar upload data")
		}
		return err
	}
	return nil
}
