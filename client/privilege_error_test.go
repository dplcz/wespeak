package client

import (
	"errors"
	"strings"
	"testing"
	"time"

	"ts3client/protocol"
)

func TestPrivilegeKeyErrorKeepsRetryWithoutEchoingKey(t *testing.T) {
	err := privilegeKeyError(&protocol.TS3Error{
		Code:         protocol.ErrClientIsFlooding,
		Message:      "failure for SECRET",
		ExtraMessage: "retry in 1.5 seconds (token=SECRET)",
	})
	var tsErr *protocol.TS3Error
	if !errors.Is(err, protocol.ErrClientIsFlooding) || !errors.As(err, &tsErr) {
		t.Fatal("lost server error type or code")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Fatal("error exposes the submitted key")
	}
	if retry, ok := tsErr.FloodRetryAfter(); !ok || retry != 1500*time.Millisecond {
		t.Fatal("lost the server's retry hint")
	}
}
