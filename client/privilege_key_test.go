package client_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"ts3client/client"
	"ts3client/internal/crypto"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func TestUsePrivilegeKeyAndFallback(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	srv.SetAskForPrivilegeKey(true, "ADMIN-KEY-99")

	id, err := crypto.GenerateIdentity(0)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(client.Config{
		Address:                srv.Addr(),
		Identity:               id,
		Nickname:               "TokenTester",
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Connect(ctx); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if !c.Server().AskForPrivilegekey {
		t.Fatal("expected initserver AskForPrivilegekey=true")
	}

	// Empty key fails fast locally.
	if err := c.UsePrivilegeKey(ctx, "   "); err == nil {
		t.Fatal("expected error for empty privilege key")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if err := c.UsePrivilegeKey(canceled, "ADMIN-KEY-99"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before sending key, got %v", err)
	}
	if cmd, _ := srv.LastTokenUsed(); cmd != "" {
		t.Fatal("sent an empty or canceled key")
	}

	// Invalid key propagates ErrPrivilegeKeyInvalid.
	if err := c.UsePrivilegeKey(ctx, "BAD-KEY"); !errors.Is(err, protocol.ErrPrivilegeKeyInvalid) {
		t.Fatalf("expected ErrPrivilegeKeyInvalid, got %v", err)
	}
	if !c.Server().AskForPrivilegekey {
		t.Fatal("rejected key cleared the server hint")
	}

	// Valid key uses tokenuse by default.
	if err := c.UsePrivilegeKey(ctx, "  ADMIN-KEY-99  "); err != nil {
		t.Fatalf("UsePrivilegeKey(valid): %v", err)
	}
	if cmd, tok := srv.LastTokenUsed(); cmd != "tokenuse" || tok != "ADMIN-KEY-99" {
		t.Fatalf("expected tokenuse ADMIN-KEY-99, got cmd=%q tok=%q", cmd, tok)
	}
	if c.Server().AskForPrivilegekey {
		t.Fatal("subsequent server snapshots would restore the redeemed privilege key hint")
	}

	// When server rejects tokenuse with ErrCommandNotFound, falls back to privilegekeyuse.
	srv.SetRejectTokenUseCmd(true)
	if err := c.UsePrivilegeKey(ctx, "ADMIN-KEY-99"); err != nil {
		t.Fatalf("UsePrivilegeKey(fallback): %v", err)
	}
	if cmd, tok := srv.LastTokenUsed(); cmd != "privilegekeyuse" || tok != "ADMIN-KEY-99" {
		t.Fatalf("expected privilegekeyuse ADMIN-KEY-99, got cmd=%q tok=%q", cmd, tok)
	}
}
