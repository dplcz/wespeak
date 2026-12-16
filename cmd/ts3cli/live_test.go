//go:build live

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/service"
)

func loadLiveTestEnv(t *testing.T) map[string]string {
	t.Helper()
	vals := map[string]string{}
	envPath := filepath.Join("..", "..", ".env.local")
	if loaded, err := loadEnvFile(envPath); err == nil {
		vals = loaded
	}
	for _, k := range []string{
		"TS3_TEST_ADDR",
		"TS3_TEST_PASSWORD",
		"TS3_TEST_CHANNEL",
		"TS3_TEST_CHANNEL_PASSWORD",
		"TS3_TEST_NICK",
	} {
		if v := os.Getenv(k); v != "" {
			vals[k] = v
		}
	}
	return vals
}

// TestLiveM3PersistentIdentityAndBookmark verifies end-to-end bookmark/identity persistence
// and CLI pure-service flow against the real TS3 server configured in gitignored .env.local.
// Real server addresses, passwords, and private keys are NEVER logged.
func TestLiveM3PersistentIdentityAndBookmark(t *testing.T) {
	env := loadLiveTestEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM5CLIBot"
	}

	dir1 := t.TempDir()
	ctx := context.Background()

	app1, err := service.NewApp(service.AppOptions{ConfigDir: dir1})
	if err != nil {
		t.Fatalf("NewApp dir1: %v", err)
	}
	id1, err := app1.Identity.Create(ctx, service.CreateIdentityReq{
		Name:             "LiveCLIProfile",
		DefaultNickname:  nick,
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil {
		_ = app1.Close()
		t.Fatalf("Identity.Create: %v", err)
	}
	autoSub := true
	if _, err := app1.Bookmark.Create(ctx, service.CreateBookmarkReq{
		Name:             "LiveVerify",
		Host:             addr,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		IdentityIDOrName: id1.ID,
		Nickname:         nick,
		AutoSubscribeAll: &autoSub,
	}); err != nil {
		_ = app1.Close()
		t.Fatalf("Bookmark.Create: %v", err)
	}
	_ = app1.Close()

	connectAndInspect := func(label string, cfgDir string, args ...string) (uid string, dbid uint64, conns uint32) {
		t.Helper()
		var stderr bytes.Buffer
		parsed, err := parseConnectArgs(cfgDir, args, &stderr)
		if err != nil {
			t.Fatalf("[%s] parseConnectArgs failed: %v", label, err)
		}
		autoRec := false
		parsed.Req.AutoReconnect = &autoRec
		parsed.Req.NoAudio = true

		app, err := service.NewApp(service.AppOptions{ConfigDir: parsed.ConfigDir})
		if err != nil {
			t.Fatalf("[%s] NewApp failed: %v", label, err)
		}
		defer app.Close()

		connCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		resp, err := app.Connection.Connect(connCtx, parsed.Req)
		if err != nil {
			t.Fatalf("[%s] Connect failed: %v", label, err)
		}

		// Exercise /stats and /info client purely through CLI -> service.
		_, statsOut, err := executeLine(connCtx, app, "/stats")
		if err != nil || !strings.Contains(statsOut, "Ping (Local)") {
			t.Fatalf("[%s] /stats failed: out=%q err=%v", label, statsOut, err)
		}

		detail, err := app.Channel.GetClient(connCtx, service.GetClientReq{RefreshVariables: true})
		if err != nil {
			t.Fatalf("[%s] GetClient(self) failed: %v", label, err)
		}
		uid = detail.Client.UID
		if uid == "" {
			uid = resp.Identity.UID
		}
		dbid = detail.Client.DatabaseID
		conns = detail.Client.ConnectionsTotal

		t.Logf("[%s] connected OK: clid=%d dbid=%d conns=%d hasServerName=%v",
			label, resp.OwnClientID, dbid, conns, resp.Server.Name != "")
		_, _ = app.Connection.Disconnect(context.Background(), service.DisconnectReq{Reason: "CLI live verify complete"})
		return uid, dbid, conns
	}

	// Session #1: connect via saved bookmark in dir1.
	uid1, dbid1, conns1 := connectAndInspect("session1-bookmark", dir1, "-bookmark", "LiveVerify")
	if uid1 != id1.UID || dbid1 == 0 {
		t.Fatalf("session1 identity mismatch: got uid=%q dbid=%d want uid=%q", uid1, dbid1, id1.UID)
	}

	// Export .ini from dir1 and import into isolated dir2 using CLI subcommands.
	iniPath := filepath.Join(t.TempDir(), "exported.ini")
	if _, _, err := runCLITest(t, "-config-dir", dir1, "identity", "export", "LiveCLIProfile", iniPath); err != nil {
		t.Fatalf("CLI identity export failed: %v", err)
	}
	dir2 := t.TempDir()
	if _, _, err := runCLITest(t, "-config-dir", dir2, "identity", "import", iniPath, "-default"); err != nil {
		t.Fatalf("CLI identity import failed: %v", err)
	}

	// Session #2: connect from dir2 using the imported .ini identity.
	connectArgs := []string{"-addr", addr, "-nick", nick}
	if pw := env["TS3_TEST_PASSWORD"]; pw != "" {
		connectArgs = append(connectArgs, "-password", pw)
	}
	if ch := env["TS3_TEST_CHANNEL"]; ch != "" {
		connectArgs = append(connectArgs, "-channel", ch)
	}
	if cpw := env["TS3_TEST_CHANNEL_PASSWORD"]; cpw != "" {
		connectArgs = append(connectArgs, "-channel-password", cpw)
	}
	uid2, dbid2, conns2 := connectAndInspect("session2-imported-ini", dir2, connectArgs...)
	if uid2 != uid1 || dbid2 != dbid1 {
		t.Fatalf("persistent identity mismatch across sessions: s1=(uid=%s dbid=%d) s2=(uid=%s dbid=%d)",
			uid1, dbid1, uid2, dbid2)
	}
	if conns1 > 0 && conns2 <= conns1 {
		t.Fatalf("expected total connection count to increment: s1=%d s2=%d", conns1, conns2)
	}
}
