package client

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/protocol"
	"ts3client/transport"
)

func TestAvatarRoundTrip(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	c, err := Dial(ctx, Config{Address: srv.Addr(), Nickname: "AvatarTest", AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	me, ok := c.Book().OwnClient()
	if !ok || me.Uid == nil {
		t.Fatal("no own UID")
	}
	uid := string(*me.Uid)
	if _, err := c.DownloadAvatar(ctx, uid); !errors.Is(err, protocol.ErrFileNotFound) {
		t.Fatalf("missing avatar should report asynchronous refusal: %v", err)
	}
	data := bytes.Repeat([]byte("avatar"), 1024)
	hash, err := c.UploadAvatar(ctx, data)
	if err != nil || hash != fmt.Sprintf("%x", md5.Sum(data)) {
		t.Fatalf("upload: %q, %v", hash, err)
	}
	if me, _ := c.Book().OwnClient(); me.AvatarHash != hash {
		t.Fatalf("clientupdate not reflected in Book: %q", me.AvatarHash)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			got, err := c.DownloadAvatar(ctx, uid)
			if err != nil || !bytes.Equal(got, data) {
				t.Errorf("download: %d bytes, %v", len(got), err)
			}
		})
	}
	wg.Wait()

	// A closed TCP socket does not prove the server stored the file.
	srv.InjectPermissionDenied("ftgetfileinfo")
	if h, err := c.UploadAvatar(ctx, []byte("changed")); h != "" || !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("failed file verification: %q, %v", h, err)
	}
	if me, _ := c.Book().OwnClient(); me.AvatarHash != hash {
		t.Fatal("published a new avatar before confirmation")
	}
	srv.InjectPermissionDenied("ftinitupload")
	if _, err := c.UploadAvatar(ctx, data); !errors.Is(err, protocol.ErrPermissionsClientInsufficient) {
		t.Fatalf("upload refusal: %v", err)
	}
	if len(c.avatars) != 0 || c.avatarUpload != nil {
		t.Fatal("left pending transfer after completion")
	}
}

func TestAvatarInputLimits(t *testing.T) {
	uid := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x01, 0xef}, 10))
	if path, err := avatarPath(uid); err != nil || path != "/avatar_"+strings.Repeat("abop", 10) {
		t.Fatalf("invalid UID mapping: %q, %v", path, err)
	}
	for _, s := range []string{"../file", strings.Repeat("a", 28), uid + "\n"} {
		if _, err := avatarPath(s); err == nil {
			t.Errorf("accepted invalid UID %q", s)
		}
	}
	c := new(Client)
	for _, data := range [][]byte{nil, make([]byte, MaxAvatarBytes+1)} {
		if _, err := c.UploadAvatar(t.Context(), data); !errors.Is(err, protocol.ErrFileInvalidSize) {
			t.Errorf("upload size %d: %v", len(data), err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.DownloadAvatar(ctx, uid); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled download: %v", err)
	}
}

func TestAvatarNotificationsAreScoped(t *testing.T) {
	c := &Client{tr: &transport.Client{}, sessionGen: 5, avatarSeq: 65535}
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	a, err := c.beginAvatar(true, cancel)
	if err != nil || a.id != 1 {
		t.Fatalf("transfer id wrap: %v, %v", a, err)
	}
	if _, err := c.beginAvatar(true, cancel); !errors.Is(err, protocol.ErrFileAlreadyInUse) {
		t.Fatalf("concurrent profile upload: %v", err)
	}
	refusal := &protocol.FiletransferStatus{ClientFiletransferId: a.id, Status: protocol.ErrFileInvalidSize, Message: "never log me"}
	c.handleAvatar(4, []protocol.S2CMessage{refusal})
	c.handleAvatar(5, []protocol.S2CMessage{&protocol.FileUpload{ClientFiletransferId: a.id + 1}})
	if ctx.Err() != nil || len(a.start) != 0 {
		t.Fatal("accepted another transfer's response")
	}
	c.handleAvatar(5, []protocol.S2CMessage{refusal})
	if cause := context.Cause(ctx); !errors.Is(cause, refusal.Status) || strings.Contains(cause.Error(), refusal.Message) {
		t.Fatalf("file transfer status: %v", cause)
	}
}

func TestAvatarRejectsOversizedTransferAndStopsOnClose(t *testing.T) {
	// This fixture acknowledges ftinitdownload without starting TCP, so we can
	// deliver malformed server metadata or close the session mid-negotiation.
	srv := startMockTS3Server(t)
	defer srv.close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, err := Dial(ctx, Config{Address: srv.addr(), Nickname: "AvatarTest", AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	uid, err := c.Identity().UID()
	if err != nil {
		t.Fatal(err)
	}
	start := func() (uint16, <-chan error) {
		done := make(chan error, 1)
		go func() {
			_, err := c.DownloadAvatar(ctx, uid)
			done <- err
		}()
		var id uint16
		waitCondition(t, time.Second, func() bool {
			c.mu.Lock()
			defer c.mu.Unlock()
			id = c.avatarSeq
			return c.avatars[id] != nil
		}, "avatar negotiation did not start")
		return id, done
	}
	id, done := start()
	srv.pushCmd(fmt.Sprintf("notifystartdownload clientftfid=%d size=%d", id, MaxAvatarBytes+1), false)
	if err := <-done; !errors.Is(err, protocol.ErrFileInvalidSize) {
		t.Fatalf("oversized transfer: %v", err)
	}
	_, done = start()
	c.Close()
	if err := <-done; !errors.Is(err, transport.ErrConnectionClosed) {
		t.Fatalf("pending download on close: %v", err)
	}
}

func TestAvatarTCPCancellation(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	_ = ln.SetDeadline(time.Now().Add(3 * time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	addr := ln.Addr().(*net.TCPAddr).AddrPort()
	go func() {
		done <- avatarTCP(ctx, addr.Addr(), addr.Port(), strings.Repeat("a", 32), make([]byte, 10), false)
	}()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadFull(conn, make([]byte, 32)); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("stalled transfer returned success")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("TCP read remained blocked after cancellation")
	}
}
