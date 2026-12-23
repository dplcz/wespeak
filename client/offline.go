package client

import (
	"context"
	"errors"
	"time"

	"ts3client/protocol"
)

// The server sends unnumbered notifymessage* responses before the numbered
// command acknowledgement. Keep only one read in flight on each connection.
type offlineRead struct {
	gen     uint64
	id      uint32 // zero requests headers
	done    chan struct{}
	headers []protocol.OfflineMessageList
	body    *protocol.OfflineMessage
}

func (c *Client) collectOffline(gen uint64, msgs []protocol.S2CMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.pendingOffline
	if r == nil || r.gen != gen || c.sessionGen != gen {
		return
	}
	for _, msg := range msgs {
		switch m := msg.(type) {
		case *protocol.OfflineMessageList:
			if r.id == 0 && m.MessageId != 0 {
				r.headers = append(r.headers, *m)
			}
		case *protocol.OfflineMessage:
			if r.id != 0 && m.MessageId == r.id {
				r.body = m
			}
		}
	}
}

func (c *Client) readOffline(ctx context.Context, id uint32, msg protocol.C2SMessage) (*offlineRead, error) {
	c.mu.Lock()
	gen := c.sessionGen
	for c.pendingOffline != nil && c.pendingOffline.gen == gen {
		done := c.pendingOffline.done
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-done:
		}
		c.mu.Lock()
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return nil, err
	}
	tr := c.tr
	if tr == nil || c.closed || gen != c.sessionGen {
		c.mu.Unlock()
		return nil, ErrNotConnected
	}
	r := &offlineRead{gen: gen, id: id, done: make(chan struct{})}
	c.pendingOffline = r
	c.mu.Unlock()
	// Reading is side-effect free. If the caller closes the dialog, drain
	// the unnumbered response before allowing another read on this session.
	var err error
	go func() {
		readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err = tr.SendMessageAndWait(readCtx, msg)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.pendingOffline == r {
			c.pendingOffline = nil
		}
		if c.closed || gen != c.sessionGen || c.tr != tr {
			err = ErrNotConnected
		}
		close(r.done)
	}()
	select {
	case <-r.done:
		return r, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ListOfflineMessages fetches the inbox without opening any message.
func (c *Client) ListOfflineMessages(ctx context.Context) ([]protocol.OfflineMessageList, error) {
	r, err := c.readOffline(ctx, 0, &protocol.OfflineMessageListRequest{})
	if isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return r.headers, nil
}

// GetOfflineMessage fetches exactly one body without implicitly changing its read flag.
func (c *Client) GetOfflineMessage(ctx context.Context, id uint32) (protocol.OfflineMessage, error) {
	if id == 0 {
		return protocol.OfflineMessage{}, errors.New("client: missing offline message id")
	}
	r, err := c.readOffline(ctx, id, &protocol.OfflineMessageGet{MessageId: id})
	if err != nil {
		return protocol.OfflineMessage{}, err
	}
	if r.body == nil {
		return protocol.OfflineMessage{}, errors.New("client: missing matching offline message")
	}
	return *r.body, nil
}

// SendOfflineMessage addresses a persistent identity, not a transient client ID.
func (c *Client) SendOfflineMessage(ctx context.Context, uid, subject, body string) error {
	return c.SendMessageAndWait(ctx, &protocol.OfflineMessageAdd{ClientUid: protocol.Uid(uid), Subject: subject, Message: body})
}

func (c *Client) SetOfflineMessageRead(ctx context.Context, id uint32, read bool) error {
	return c.SendMessageAndWait(ctx, &protocol.OfflineMessageUpdateFlag{MessageId: id, IsRead: read})
}

func (c *Client) DeleteOfflineMessage(ctx context.Context, id uint32) error {
	return c.SendMessageAndWait(ctx, &protocol.OfflineMessageDel{MessageId: id})
}
