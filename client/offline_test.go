package client

import (
	"context"
	"testing"

	"ts3client/protocol"
)

func TestOfflineCollectorScopesResponses(t *testing.T) {
	c := &Client{sessionGen: 3}
	response := func(id uint32) []protocol.S2CMessage {
		return []protocol.S2CMessage{
			&protocol.OfflineMessage{MessageId: id, Message: "body"},
			&protocol.OfflineMessageList{MessageId: id, Subject: "header"},
		}
	}
	c.collectOffline(3, response(1))
	if c.pendingOffline != nil {
		t.Fatal("retained unsolicited message")
	}
	r := &offlineRead{gen: 3, id: 5}
	c.pendingOffline = r
	c.collectOffline(2, response(5))
	c.collectOffline(3, response(9))
	if r.body != nil || r.headers != nil {
		t.Fatal("accepted stale generation or wrong message id")
	}
	c.collectOffline(3, response(5))
	if r.body == nil || r.body.MessageId != 5 || r.headers != nil {
		t.Fatal("missing requested body")
	}
	r = &offlineRead{gen: 3}
	c.pendingOffline = r
	c.collectOffline(3, response(1))
	c.collectOffline(3, response(2))
	if r.body != nil || len(r.headers) != 2 || r.headers[1].MessageId != 2 {
		t.Fatal("header list mixed in a body or lost a batch")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.ListOfflineMessages(ctx); err != context.Canceled || c.pendingOffline != r {
		t.Fatalf("canceled reader interfered with pending response: %v", err)
	}
}
