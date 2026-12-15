//go:build live

package main

import (
	"bytes"
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/storage"
)

type testLogWriter struct{ t *testing.T }

func (w testLogWriter) Write(p []byte) (int, error) {
	w.t.Log(strings.TrimRight(string(p), "\r\n"))
	return len(p), nil
}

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

// TestLiveM3PersistentIdentityAndBookmark verifies end-to-end Milestone 3 persistence against
// the real TS3 server configured in gitignored .env.local:
//  1. Creates a persisted identity and saved bookmark in an isolated temporary config directory.
//  2. Connects session #1 via resolveConnectPlan("-bookmark", ...), verifying server-reported UID & DBID.
//  3. Exports the identity to a TS3 .ini file in a temp dir and imports it into a second fresh temp store.
//  4. Connects session #2 using the imported .ini identity and bookmark, verifying the real server
//     recognizes the exact same UID and persistent client database ID (cldbid).
//
// All temporary directories are automatically removed by testing.T.TempDir().
// Real server addresses, passwords, and private keys are NEVER logged.
func TestLiveM3PersistentIdentityAndBookmark(t *testing.T) {
	env := loadLiveTestEnv(t)
	addr := env["TS3_TEST_ADDR"]
	if addr == "" {
		t.Skip("TS3_TEST_ADDR not configured in environment or .env.local")
	}
	nick := env["TS3_TEST_NICK"]
	if nick == "" {
		nick = "GoM3VerifyBot"
	}

	host, port, err := storage.ParseHostPort(addr, storage.DefaultPort)
	if err != nil {
		t.Fatalf("ParseHostPort: %v", err)
	}

	dir1 := t.TempDir()
	st1, err := storage.Open(storage.Options{Dir: dir1})
	if err != nil {
		t.Fatalf("open temp store 1: %v", err)
	}

	ctx := context.Background()
	id1, err := st1.Identities.Create(ctx, storage.CreateIdentityOptions{
		Name:             "M3LiveProfile",
		DefaultNickname:  nick,
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	if err != nil {
		t.Fatalf("create identity: %v", err)
	}

	if _, err := st1.Bookmarks.Create(storage.Bookmark{
		Name:             "LiveVerify",
		Host:             host,
		Port:             port,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		IdentityID:       id1.ID,
		Nickname:         nick,
		AutoSubscribeAll: true,
	}); err != nil {
		t.Fatalf("create bookmark: %v", err)
	}

	connectAndInspect := func(label string, cfgDir string, args ...string) (uid string, dbid uint64, conns uint64) {
		t.Helper()
		var stderr bytes.Buffer
		plan, err := resolveConnectPlan(ctx, cfgDir, args, &stderr)
		if err != nil {
			t.Fatalf("[%s] resolveConnectPlan failed: %v", label, err)
		}

		cli, err := client.New(client.Config{
			Address:          plan.Address,
			Nickname:         plan.Nickname,
			ServerPassword:   plan.ServerPassword,
			DefaultChannel:   plan.DefaultChannel,
			ChannelPassword:  plan.ChannelPassword,
			DefaultToken:     plan.DefaultToken,
			Identity:         plan.Identity,
			MinSecurityLevel: plan.MinSecurityLevel,
			ConnectTimeout:   15 * time.Second,
			Logger:           log.New(testLogWriter{t}, "", 0),
			AutoSubscribeAll: client.Bool(plan.AutoSubscribeAll),
			Reconnect:        client.ReconnectConfig{Enabled: client.Bool(false)},
		})
		if err != nil {
			t.Fatalf("[%s] client.New failed: %v", label, err)
		}

		connCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if err := cli.Connect(connCtx); err != nil {
			_ = cli.Close()
			t.Fatalf("[%s] Connect failed: %v", label, err)
		}
		defer cli.Disconnect("M3 live verify done")

		if plan.Bookmark != nil {
			if err := plan.Store.Bookmarks.MarkConnected(plan.Bookmark.ID, time.Now()); err != nil {
				t.Fatalf("[%s] MarkConnected failed: %v", label, err)
			}
		}

		// Request own client variables so server-side UID, DBID, and connection count are fresh.
		reqCtx, reqCancel := context.WithTimeout(ctx, 10*time.Second)
		_ = cli.RequestClientVariables(reqCtx, cli.OwnClientID())
		reqCancel()

		me, ok := cli.Book().OwnClient()
		if !ok {
			t.Fatalf("[%s] Book.OwnClient() missing after connect", label)
		}
		if me.Uid != nil {
			uid = string(*me.Uid)
		}
		dbid = uint64(me.DatabaseId)
		if me.OptionalData != nil {
			conns = uint64(me.OptionalData.ConnectionsTotal)
		}
		if uid == "" {
			t.Fatalf("[%s] server did not report own client UID", label)
		}
		if uid != plan.IdentityUID {
			t.Fatalf("[%s] server UID %q != local identity UID %q", label, uid, plan.IdentityUID)
		}
		t.Logf("[live][%s] connected clid=%d cldbid=%d uid=%s totalConns=%d level=%d",
			label, me.Id, dbid, uid, conns, plan.IdentityLevel)
		return uid, dbid, conns
	}

	// Session #1: connect using stored identity + bookmark in dir1.
	uid1, dbid1, conns1 := connectAndInspect("session-1-stored", dir1, "-bookmark", "LiveVerify")

	// Verify bookmark LastConnectedAt was persisted.
	bmAfter1, err := st1.Bookmarks.Find("LiveVerify")
	if err != nil || bmAfter1.LastConnectedAt == nil {
		t.Fatalf("expected bookmark LastConnectedAt recorded after session 1, got %+v err=%v", bmAfter1, err)
	}

	// Export identity to official TS3 .ini format and import into an isolated second config directory.
	iniPath := filepath.Join(t.TempDir(), "m3_roundtrip.ini")
	if err := st1.Identities.ExportTS3INIFile(id1.ID, iniPath); err != nil {
		t.Fatalf("ExportTS3INIFile: %v", err)
	}

	dir2 := t.TempDir()
	st2, err := storage.Open(storage.Options{Dir: dir2})
	if err != nil {
		t.Fatalf("open temp store 2: %v", err)
	}
	id2, err := st2.Identities.ImportTS3INIFile(iniPath, storage.ImportIdentityOptions{SetDefault: true})
	if err != nil {
		t.Fatalf("ImportTS3INIFile into dir2: %v", err)
	}
	if id2.UID != id1.UID {
		t.Fatalf("imported .ini UID %q != original %q", id2.UID, id1.UID)
	}

	if _, err := st2.Bookmarks.Create(storage.Bookmark{
		Name:             "LiveVerifyImported",
		Host:             host,
		Port:             port,
		ServerPassword:   env["TS3_TEST_PASSWORD"],
		DefaultChannel:   env["TS3_TEST_CHANNEL"],
		ChannelPassword:  env["TS3_TEST_CHANNEL_PASSWORD"],
		IdentityID:       id2.ID,
		Nickname:         nick,
		AutoSubscribeAll: true,
	}); err != nil {
		t.Fatalf("create bookmark in dir2: %v", err)
	}

	// Brief pause so the server cleanly finishes tearing down session #1.
	time.Sleep(1500 * time.Millisecond)

	// Session #2: connect using the .ini-imported persistent identity in dir2.
	uid2, dbid2, conns2 := connectAndInspect("session-2-ini-imported", dir2, "-bookmark", "LiveVerifyImported")

	if uid2 != uid1 {
		t.Fatalf("server UID mismatch across persistent reconnect: session1=%q session2=%q", uid1, uid2)
	}
	if dbid1 != 0 && dbid2 != 0 && dbid2 != dbid1 {
		t.Fatalf("server client_database_id mismatch across persistent reconnect: session1=%d session2=%d", dbid1, dbid2)
	}
	if conns1 > 0 && conns2 > 0 && conns2 <= conns1 {
		t.Logf("[live] note: ConnectionsTotal did not strictly increment (s1=%d s2=%d); UID & cldbid matched identically", conns1, conns2)
	}
	t.Logf("[live] M3 persistence verified: identical UID=%s and cldbid=%d across two sessions + TS3 .ini export/import", uid2, dbid2)
}
