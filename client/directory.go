package client

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"ts3client/internal/command"
	"ts3client/protocol"
	"ts3client/transport"
)

// Directory responses are not tagged with return_code. Keep at most one read
// in flight per connection until its ordered acknowledgement, even if the
// caller has already canceled (e.g. closed the search dialog).
type directoryCollector struct {
	pending *directoryRead
}

type directoryRead struct {
	gen  uint64
	name string
	rows []command.Row
	done chan struct{}
	err  error
}

var (
	ErrDirectoryRecord   = errors.New("client: invalid or mismatched directory record")
	ErrDirectoryNotFound = errors.New("client: member was not found")
	ErrDirectoryOnline   = errors.New("client: cannot delete an online member")
	ErrDirectoryLimit    = errors.New("client: too many matches, narrow the search")
)

const directoryLimit = 500

func (c *Client) collectDirectory(gen uint64, cmd *command.Command) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.directory.pending
	if r == nil || gen != c.sessionGen || gen != r.gen || len(cmd.Rows) == 0 {
		return false
	}
	if cmd.Name != r.name {
		// Some query-style responses have no command name. Accept only rows
		// matching the active query, never unrelated server notifications.
		if cmd.Name != "" {
			return false
		}
		row := cmd.Rows[0]
		switch r.name {
		case "notifyclientdbinfo":
			if row.GetString("client_unique_identifier") == "" || (row.GetString("client_database_id") == "" && row.GetString("cldbid") == "") {
				return false
			}
		case "notifyclientfind":
			if row.GetString("clid") == "" || row.GetString("client_nickname") == "" {
				return false
			}
		case "notifychannelfind":
			if row.GetString("cid") == "" || row.GetString("channel_name") == "" {
				return false
			}
		default:
			return false
		}
	}
	if len(r.rows)+len(cmd.Rows) > directoryLimit {
		r.err = ErrDirectoryLimit
	} else if r.err == nil {
		r.rows = append(r.rows, cmd.Rows...)
	}
	return true
}

// A directory pins every step of a multi-command lookup or mutation to the
// same transport. A reconnect must not retarget an operation in progress.
type directory struct {
	c   *Client
	gen uint64
	tr  *transport.Client
}

func (c *Client) openDirectory() (directory, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return directory{}, ErrClientClosed
	}
	if c.tr == nil {
		return directory{}, ErrNotConnected
	}
	return directory{c, c.sessionGen, c.tr}, nil
}

func (d directory) read(ctx context.Context, msg protocol.C2SMessage, name string) ([]command.Row, error) {
	c := d.c
	r := &directoryRead{gen: d.gen, name: name, done: make(chan struct{})}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.closed || d.gen != c.sessionGen || d.tr != c.tr {
			c.mu.Unlock()
			return nil, ErrNotConnected
		}
		prev := c.directory.pending
		if prev == nil || prev.gen != d.gen {
			c.directory.pending = r
			c.mu.Unlock()
			break
		}
		c.mu.Unlock()
		select {
		case <-prev.done:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	go func() {
		readCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := d.tr.SendMessageAndWait(readCtx, msg)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.directory.pending == r {
			c.directory.pending = nil
		}
		switch {
		case c.closed || d.gen != c.sessionGen || d.tr != c.tr:
			r.err = ErrNotConnected
		case isTS3ErrorCode(err, protocol.ErrDatabaseEmptyResult):
			r.rows = nil
		case err != nil:
			r.err = err
		}
		close(r.done)
	}()
	select {
	case <-r.done:
		return r.rows, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// DirectoryMember deliberately excludes IP addresses and private connection
// information. ClientID is transient, DatabaseID is scoped to this server.
type DirectoryMember struct {
	DatabaseID             uint64
	ClientID               uint16
	UID, Name, Description string
	Created, LastConnected int64
	Connections            uint32
	HasDescription         bool
}

func parseDirectoryMember(row command.Row) (DirectoryMember, error) {
	info, err := protocol.ParseClientDbInfoRow(row, nil)
	if err != nil {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	_, hasDescription := row.Get("client_description")
	m := DirectoryMember{DatabaseID: uint64(info.DatabaseId), ClientID: uint16(info.ClientId), UID: string(info.Uid), Name: info.Name, Description: info.Description, Created: int64(info.Created), LastConnected: int64(info.LastConnected), Connections: info.ConnectionsTotal, HasDescription: hasDescription}
	if raw, ok := row.Get("cldbid"); ok {
		id, err := strconv.ParseUint(raw, 10, 64)
		if err != nil || id == 0 || (m.DatabaseID != 0 && m.DatabaseID != id) {
			return DirectoryMember{}, ErrDirectoryRecord
		}
		m.DatabaseID = id
	}
	if uid := row.GetString("cluid"); uid != "" {
		if m.UID != "" && m.UID != uid {
			return DirectoryMember{}, ErrDirectoryRecord
		}
		m.UID = uid
	}
	if m.Name == "" {
		m.Name = row.GetString("name")
	}
	if m.Name == "" {
		m.Name = row.GetString("nickname")
	}
	if m.DatabaseID == 0 && m.ClientID == 0 {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	return m, nil
}

func directoryUnsupported(err error) bool {
	return isTS3ErrorCode(err, protocol.ErrCommandNotFound) || isTS3ErrorCode(err, protocol.ErrNotImplemented)
}

// ListClientDB searches the persistent database by nickname (or lists a
// page), exact UID, online nickname, or online UID. Only clientdblist
// supports server-side pagination. The bool identifies visible-only results.
func (c *Client) ListClientDB(ctx context.Context, mode, pattern string, offset, limit uint32) ([]DirectoryMember, bool, error) {
	d, err := c.openDirectory()
	if err != nil {
		return nil, false, err
	}
	var rows []command.Row
	switch mode {
	case "", "nickname":
		if pattern == "" {
			rows, err = d.read(ctx, &protocol.ClientDbListRequest{Offset: &offset, Limit: &limit}, "notifyclientdblist")
		} else {
			rows, err = d.read(ctx, &protocol.ClientDbFindRequest{Pattern: pattern}, "notifyclientdbfind")
		}
	case "uid":
		row, err := d.byUID(ctx, pattern)
		if errors.Is(err, ErrDirectoryNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		return []DirectoryMember{row}, false, nil
	case "online_uid":
		rows, err = d.read(ctx, &protocol.ClientIdsRequest{ClientUid: protocol.Uid(pattern)}, "notifyclientids")
	case "online":
		rows, err = d.read(ctx, &protocol.ClientFindRequest{Pattern: pattern}, "notifyclientfind")
		if directoryUnsupported(err) {
			var out []DirectoryMember
			for _, cl := range c.Book().Clients() {
				if strings.Contains(strings.ToLower(cl.Name), strings.ToLower(pattern)) {
					m := DirectoryMember{ClientID: uint16(cl.Id), DatabaseID: uint64(cl.DatabaseId), Name: cl.Name}
					if cl.Uid != nil {
						m.UID = string(*cl.Uid)
					}
					out = append(out, m)
					if len(out) > directoryLimit {
						return nil, true, ErrDirectoryLimit
					}
				}
			}
			return out, true, nil
		}
	default:
		return nil, false, ErrDirectoryRecord
	}
	if err != nil {
		return nil, false, err
	}
	out := make([]DirectoryMember, 0, len(rows))
	for _, row := range rows {
		m, err := parseDirectoryMember(row)
		if err != nil {
			return nil, false, err
		}
		if mode == "online_uid" && m.UID == "" && len(out) > 0 {
			m.UID = out[0].UID
		}
		if mode == "online_uid" && m.UID != pattern || (mode == "online" || mode == "online_uid") && m.ClientID == 0 || (mode == "" || mode == "nickname") && m.DatabaseID == 0 {
			return nil, false, ErrDirectoryRecord
		}
		out = append(out, m)
	}
	return out, false, nil
}

func (d directory) one(ctx context.Context, msg protocol.C2SMessage, name string) (DirectoryMember, error) {
	rows, err := d.read(ctx, msg, name)
	if err != nil {
		return DirectoryMember{}, err
	}
	if len(rows) == 0 {
		return DirectoryMember{}, ErrDirectoryNotFound
	}
	if len(rows) != 1 {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	return parseDirectoryMember(rows[0])
}

func (d directory) byUID(ctx context.Context, uid string) (DirectoryMember, error) {
	m, err := d.one(ctx, &protocol.ClientNameFromUidRequest{ClientUid: protocol.Uid(uid)}, "notifyclientnamefromuid")
	if directoryUnsupported(err) {
		m, err = d.one(ctx, &protocol.ClientDbIdFromUidRequest{ClientUid: protocol.Uid(uid)}, "notifyclientdbidfromuid")
	}
	if err == nil && (m.UID != uid || m.DatabaseID == 0) {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	return m, err
}

func (d directory) byDBID(ctx context.Context, id uint64) (DirectoryMember, error) {
	m, err := d.one(ctx, &protocol.ClientDbInfoRequest{ClientDbId: protocol.ClientDbId(id)}, "notifyclientdbinfo")
	if directoryUnsupported(err) {
		m, err = d.one(ctx, &protocol.ClientNameFromDbIdRequest{ClientDbId: protocol.ClientDbId(id)}, "notifyclientnamefromdbid")
	}
	if err == nil && (m.DatabaseID != id || m.UID == "") {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	return m, err
}

// LookupClient resolves transient IDs before requesting the persistent record.
// If more than one identifier is supplied all must refer to the same member.
func (c *Client) LookupClient(ctx context.Context, id uint64, uid string, clid uint16) (DirectoryMember, error) {
	d, err := c.openDirectory()
	if err != nil {
		return DirectoryMember{}, err
	}
	if clid != 0 {
		m, err := d.one(ctx, &protocol.ClientUidFromClidRequest{ClientId: protocol.ClientId(clid)}, "notifyclientuidfromclid")
		if err != nil {
			return DirectoryMember{}, err
		}
		if m.ClientID != clid || m.UID == "" || uid != "" && uid != m.UID {
			return DirectoryMember{}, ErrDirectoryRecord
		}
		uid = m.UID
	}
	if id == 0 {
		if uid == "" {
			return DirectoryMember{}, ErrDirectoryRecord
		}
		m, err := d.byUID(ctx, uid)
		if err != nil {
			return DirectoryMember{}, err
		}
		id = m.DatabaseID
	}
	m, err := d.byDBID(ctx, id)
	if err != nil {
		return DirectoryMember{}, err
	}
	if uid != "" && uid != m.UID {
		return DirectoryMember{}, ErrDirectoryRecord
	}
	if clid != 0 {
		m.ClientID = clid
	}
	return m, nil
}

func (c *Client) FindChannels(ctx context.Context, pattern string) ([]protocol.ChannelFind, bool, error) {
	d, err := c.openDirectory()
	if err != nil {
		return nil, false, err
	}
	rows, err := d.read(ctx, &protocol.ChannelFindRequest{Pattern: pattern}, "notifychannelfind")
	var channels []protocol.ChannelFind
	if directoryUnsupported(err) {
		for _, ch := range c.Book().Channels() {
			if strings.Contains(strings.ToLower(ch.Name), strings.ToLower(pattern)) {
				channels = append(channels, protocol.ChannelFind{ChannelId: ch.Id, Name: ch.Name})
				if len(channels) > directoryLimit {
					return nil, true, ErrDirectoryLimit
				}
			}
		}
		return channels, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, row := range rows {
		ch, err := protocol.ParseChannelFindRow(row, nil)
		if err != nil || ch.ChannelId == 0 || ch.Name == "" {
			return nil, false, ErrDirectoryRecord
		}
		channels = append(channels, ch)
	}
	return channels, false, nil
}

// Verify the selected identity on the transport that will execute the write.
func (c *Client) verifiedDirectory(ctx context.Context, id uint64, uid string) (directory, error) {
	if id == 0 || uid == "" {
		return directory{}, ErrDirectoryRecord
	}
	d, err := c.openDirectory()
	if err != nil {
		return directory{}, err
	}
	m, err := d.byDBID(ctx, id)
	if err != nil {
		return directory{}, err
	}
	if m.UID != uid {
		return directory{}, ErrDirectoryRecord
	}
	return d, ctx.Err()
}

// EditClientDB writes only the description. Empty text clears it.
func (c *Client) EditClientDB(ctx context.Context, id uint64, uid, description string) error {
	d, err := c.verifiedDirectory(ctx, id, uid)
	if err != nil {
		return err
	}
	cmd := (&protocol.ClientDbEdit{ClientDbId: protocol.ClientDbId(id)}).Encode()
	cmd.Rows[0] = append(cmd.Rows[0], command.Field{Key: "client_description", Value: description, HasValue: description != ""})
	return d.tr.SendCommandAndWait(ctx, cmd.String())
}

// DeleteClientDB rejects stale identities and online members.
func (c *Client) DeleteClientDB(ctx context.Context, id uint64, uid string) error {
	d, err := c.verifiedDirectory(ctx, id, uid)
	if err != nil {
		return err
	}
	for _, cl := range c.Book().Clients() {
		if uint64(cl.DatabaseId) == id || (cl.Uid != nil && string(*cl.Uid) == uid) {
			return ErrDirectoryOnline
		}
	}
	return d.tr.SendMessageAndWait(ctx, &protocol.ClientDbDelete{ClientDbId: protocol.ClientDbId(id)})
}
