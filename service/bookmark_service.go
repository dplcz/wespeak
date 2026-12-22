package service

import (
	"context"
	"fmt"
	"strings"

	"ts3client/storage"
)

// BookmarkService manages saved TS3 server bookmarks with secret masking in all read responses.
type BookmarkService struct {
	app *App
}

// List returns all saved server bookmarks (passwords and tokens are masked as booleans).
func (s *BookmarkService) List(_ context.Context, _ ListBookmarksReq) (ListBookmarksResp, error) {
	items, err := s.app.store.Bookmarks.List()
	if err != nil {
		return ListBookmarksResp{}, mapError(err)
	}
	out := make([]BookmarkDTO, len(items))
	for i, b := range items {
		out[i] = toBookmarkDTO(b)
	}
	return ListBookmarksResp{
		ConfigDir: s.app.store.Dir(),
		Bookmarks: out,
	}, nil
}

// Get finds a bookmark by exact ID or case-insensitive name.
func (s *BookmarkService) Get(_ context.Context, req GetBookmarkReq) (BookmarkDTO, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return BookmarkDTO{}, invalidArg("idOrName is required")
	}
	b, err := s.app.store.Bookmarks.Find(req.IDOrName)
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}
	return toBookmarkDTO(b), nil
}

// Create validates and persists a new server bookmark.
func (s *BookmarkService) Create(_ context.Context, req CreateBookmarkReq) (BookmarkDTO, error) {
	boundID := ""
	if idRef := strings.TrimSpace(req.IdentityIDOrName); idRef != "" {
		prof, err := s.app.store.Identities.Find(idRef)
		if err != nil {
			return BookmarkDTO{}, mapError(err)
		}
		boundID = prof.ID
	}
	autoSub := true
	if req.AutoSubscribeAll != nil {
		autoSub = *req.AutoSubscribeAll
	}
	created, err := s.app.store.Bookmarks.Create(storage.Bookmark{
		Name:             req.Name,
		Host:             req.Host,
		Port:             req.Port,
		ServerPassword:   req.ServerPassword,
		DefaultChannel:   req.DefaultChannel,
		ChannelPassword:  req.ChannelPassword,
		IdentityID:       boundID,
		Nickname:         req.Nickname,
		DefaultToken:     req.DefaultToken,
		AutoSubscribeAll: autoSub,
		Notes:            req.Notes,
	})
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}
	return toBookmarkDTO(created), nil
}

// Update modifies fields on an existing bookmark. Nil pointer fields are preserved unchanged.
func (s *BookmarkService) Update(_ context.Context, req UpdateBookmarkReq) (BookmarkDTO, error) {
	if strings.TrimSpace(req.IDOrName) == "" {
		return BookmarkDTO{}, invalidArg("idOrName is required")
	}
	cur, err := s.app.store.Bookmarks.Find(req.IDOrName)
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}

	if req.Name != nil {
		cur.Name = *req.Name
	}
	if req.Host != nil {
		cur.Host = *req.Host
	}
	if req.Port != nil {
		if *req.Port == 0 {
			return BookmarkDTO{}, invalidArg("port must be in 1..65535")
		}
		cur.Port = *req.Port
	}
	if req.ServerPassword != nil {
		cur.ServerPassword = *req.ServerPassword
	}
	if req.DefaultChannel != nil {
		cur.DefaultChannel = *req.DefaultChannel
	}
	if req.ChannelPassword != nil {
		cur.ChannelPassword = *req.ChannelPassword
	}
	if req.IdentityIDOrName != nil {
		ref := strings.TrimSpace(*req.IdentityIDOrName)
		if ref == "" {
			cur.IdentityID = ""
		} else {
			prof, err := s.app.store.Identities.Find(ref)
			if err != nil {
				return BookmarkDTO{}, mapError(err)
			}
			cur.IdentityID = prof.ID
		}
	}
	if req.Nickname != nil {
		cur.Nickname = *req.Nickname
	}
	if req.DefaultToken != nil {
		cur.DefaultToken = *req.DefaultToken
	}
	if req.AutoSubscribeAll != nil {
		cur.AutoSubscribeAll = *req.AutoSubscribeAll
	}
	if req.Notes != nil {
		cur.Notes = *req.Notes
	}

	updated, err := s.app.store.Bookmarks.Update(cur)
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}
	return toBookmarkDTO(updated), nil
}

// Delete removes a bookmark by ID or name.
func (s *BookmarkService) Delete(_ context.Context, req DeleteBookmarkReq) (AckResp, error) {
	id := strings.TrimSpace(req.IDOrName)
	if id == "" {
		return AckResp{}, invalidArg("idOrName is required")
	}
	if !req.ExactID {
		b, err := s.app.store.Bookmarks.Find(id)
		if err != nil {
			return AckResp{}, mapError(err)
		}
		id = b.ID
	}
	if err := s.app.store.Bookmarks.Delete(id); err != nil {
		return AckResp{}, mapError(err)
	}
	return AckResp{OK: true}, nil
}

// SaveCurrentSession persists the active connection's server, channel, identity, and credentials as a bookmark.
func (s *BookmarkService) SaveCurrentSession(_ context.Context, req SaveCurrentSessionBookmarkReq) (BookmarkDTO, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return BookmarkDTO{}, invalidArg("bookmark name is required")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return BookmarkDTO{}, err
	}

	host, port, err := storage.ParseHostPort(sess.meta.Address, storage.DefaultPort)
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}

	curNick := sess.meta.Nickname
	curChan := sess.meta.DefaultChannel
	b := sess.cli.Book()
	if me, ok := b.OwnClient(); ok {
		if me.Name != "" {
			curNick = me.Name
		}
		if ch, ok := b.Channel(me.Channel); ok && ch.Id != 0 {
			curChan = fmt.Sprintf("/%d", ch.Id)
		}
	}

	identID := ""
	if sess.meta.Identity.Profile != nil {
		identID = sess.meta.Identity.Profile.ID
	}

	saved, err := s.app.store.Bookmarks.Create(storage.Bookmark{
		Name:             name,
		Host:             host,
		Port:             port,
		ServerUID:        string(b.Server().Uid()),
		ServerPassword:   sess.meta.ServerPassword,
		DefaultChannel:   curChan,
		ChannelPassword:  sess.meta.ChannelPassword,
		IdentityID:       identID,
		Nickname:         curNick,
		DefaultToken:     sess.meta.DefaultToken,
		AutoSubscribeAll: sess.meta.AutoSubscribeAll,
		Notes:            req.Notes,
	})
	if err != nil {
		return BookmarkDTO{}, mapError(err)
	}
	return toBookmarkDTO(saved), nil
}
