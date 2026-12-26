package store

import (
	"context"
	"errors"
	"io"
	"os"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

type avatarKey struct{ uid, hash string }

type avatarEntry struct {
	bitmap   *ui.Bitmap
	lastUsed time.Time
	retryAt  time.Time
}

const avatarCacheLimit = 64

// All cache mutations run on the UI thread. Loaded bitmaps survive disconnects until tab close.
type avatarCache struct {
	ctx       context.Context
	cancel    context.CancelFunc
	gen       uint64
	entries   map[avatarKey]avatarEntry
	loading   map[avatarKey]bool
	uploading bool
}

func (sess *SessionState) avatarCache() *avatarCache {
	if sess.avatars == nil {
		ctx, cancel := context.WithCancel(context.Background())
		sess.avatars = &avatarCache{ctx: ctx, cancel: cancel, entries: make(map[avatarKey]avatarEntry), loading: make(map[avatarKey]bool)}
	}
	return sess.avatars
}

func (sess *SessionState) cancelAvatarDownloads() {
	cache := sess.avatars
	if cache == nil {
		return
	}
	cache.cancel()
	cache.ctx, cache.cancel = context.WithCancel(context.Background())
	cache.gen++
	clear(cache.loading)
	cache.uploading = false
	for k, v := range cache.entries {
		if v.bitmap == nil {
			delete(cache.entries, k)
		}
	}
}

func (sess *SessionState) clearAvatars() {
	if sess.avatars != nil {
		sess.avatars.cancel()
		sess.avatars = nil
	}
}

func (cache *avatarCache) put(key avatarKey, bitmap *ui.Bitmap) {
	now := time.Now()
	entry := avatarEntry{bitmap: bitmap, lastUsed: now}
	if bitmap == nil {
		entry.retryAt = now.Add(time.Minute)
	}
	cache.entries[key] = entry
	if len(cache.entries) > avatarCacheLimit {
		oldest := key
		for k, v := range cache.entries {
			if v.lastUsed.Before(cache.entries[oldest].lastUsed) {
				oldest = k
			}
		}
		delete(cache.entries, oldest)
	}
}

// ClientAvatar loads only visible badges. Never substitute a new occupant of a reused client ID.
// When disconnected, already-loaded bitmaps remain visible without starting new network transfers.
func (s *AppStore) ClientAvatar(id uint16, uid string) *ui.Bitmap {
	sess := s.Session()
	cl, ok := sess.ClientsByID[id]
	if !ok || uid == "" || uid != cl.UID || len(cl.AvatarHash) != 32 || s.App == nil {
		return nil
	}
	key := avatarKey{uid, cl.AvatarHash}
	if cache := sess.avatars; cache != nil {
		if v, found := cache.entries[key]; found && (v.bitmap != nil || (s.IsConnected() && time.Now().Before(v.retryAt))) {
			v.lastUsed = time.Now()
			cache.entries[key] = v
			return v.bitmap
		}
	}
	if !s.IsConnected() {
		return nil
	}
	cache := sess.avatarCache()
	if cache.loading[key] || len(cache.loading) >= 2 || (cache.uploading && id == sess.OwnClientID) {
		return nil
	}
	cache.loading[key] = true
	reqCtx := cache.ctx
	gen := cache.gen
	configDir := s.cacheConfigDir()
	diskKey, hasDiskKey := avatarDiskKey(cl.AvatarHash)
	req := service.GetAvatarReq{SessionID: sess.SessionID, ClientID: id, UID: uid, Hash: cl.AvatarHash}
	go func() {
		var bitmap *ui.Bitmap
		var dc *diskCache
		if hasDiskKey && configDir != "" {
			dc = newAvatarDiskCache(configDir)
			if cached, ok := dc.get(diskKey); ok {
				if bmp, valid := decodeCachedPNG(cached, avatarCachedMaxDim); valid {
					bitmap = bmp
				} else {
					dc.remove(diskKey)
				}
			}
		}
		if bitmap == nil {
			if reqCtx.Err() != nil {
				s.DispatchUI(func() {
					if sess.avatars == cache && cache.gen == gen {
						delete(cache.loading, key)
					}
				})
				return
			}
			ctx, cancel := context.WithTimeout(reqCtx, 12*time.Second)
			avatar, err := s.App.Connection.GetAvatar(ctx, req)
			cancel()
			if err == nil {
				bitmap, _ = ui.DecodeBitmap(avatar.PNG)
				if bitmap != nil && dc != nil && reqCtx.Err() == nil {
					_ = dc.put(diskKey, avatar.PNG)
				}
			}
		}
		s.DispatchUI(func() {
			if sess.avatars != cache || cache.gen != gen {
				return
			}
			delete(cache.loading, key)
			cur := sess.ClientsByID[id]
			if cur.UID == key.uid && cur.AvatarHash == key.hash {
				cache.put(key, bitmap)
			}
		})
	}()
	return nil
}

// AvatarDraft exists only for one opening of the profile dialog.
type AvatarDraft struct {
	sessionID, uid string
	data           []byte
	Preview        *ui.Bitmap
	Choosing       bool
	Error          string
}

func (d *AvatarDraft) Pending() bool {
	return d != nil && (d.Choosing || d.Preview != nil)
}

func (d *AvatarDraft) Discard() {
	d.data, d.Preview, d.Error = nil, nil, ""
}

func (s *AppStore) currentDraft(d *AvatarDraft) bool {
	me, ok := s.OwnClient()
	return d != nil && s.ProfileModal.Open && s.ProfileModal.Avatar == d && s.IsConnected() &&
		s.ActiveSessionID == d.sessionID && ok && me.UID == d.uid
}

func (s *AppStore) AvatarUploading() bool {
	cache := s.Session().avatars
	return cache != nil && cache.uploading
}

func readAvatarFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, errors.New("invalid image file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() {
		return nil, errors.New("invalid image file")
	}
	data, err := io.ReadAll(io.LimitReader(f, service.MaxAvatarSourceBytes+1))
	if err != nil {
		return nil, err
	}
	return service.PrepareAvatar(data)
}

// ChooseAvatar reads and previews a local file. Only a second, explicit action sends it.
func (s *AppStore) ChooseAvatar() {
	d, open := s.ProfileModal.Avatar, s.OpenFileDialog
	if open == nil || !s.currentDraft(d) || d.Pending() || s.AvatarUploading() {
		return
	}
	d.Choosing, d.Error = true, ""
	go func() {
		path, err := open("选择头像图片", []string{"png", "jpg", "jpeg", "gif"})
		var data []byte
		var preview *ui.Bitmap
		if err == nil && path != "" {
			data, err = readAvatarFile(path)
			if err == nil {
				preview, err = ui.DecodeBitmap(data)
			}
		}
		s.DispatchUI(func() {
			if !s.currentDraft(d) {
				return
			}
			d.Choosing = false
			if err != nil {
				d.Error = "无法读取图片，请重新选择"
				var se *service.Error
				if errors.As(err, &se) && se.Code == service.ErrCodeInvalidArgument {
					d.Error = se.Message
				}
				return
			}
			d.data, d.Preview = data, preview
		})
	}()
}

func (s *AppStore) UploadAvatar() {
	d := s.ProfileModal.Avatar
	if !s.currentDraft(d) || d.Preview == nil || s.AvatarUploading() {
		return
	}
	sess := s.Session()
	cache := sess.avatarCache()
	cache.uploading, d.Error = true, ""
	reqCtx := cache.ctx
	gen := cache.gen
	configDir := s.cacheConfigDir()
	req := service.UploadAvatarReq{SessionID: d.sessionID, UID: d.uid, PNG: d.data}
	preview := d.Preview
	me, _ := s.OwnClient()
	go func() {
		ctx, cancel := context.WithTimeout(reqCtx, 15*time.Second)
		defer cancel()
		avatar, err := s.App.Connection.UploadAvatar(ctx, req)
		if err == nil && configDir != "" && reqCtx.Err() == nil {
			if diskKey, ok := avatarDiskKey(avatar.Hash); ok {
				_ = newAvatarDiskCache(configDir).put(diskKey, req.PNG)
			}
		}
		s.DispatchUI(func() {
			if sess.avatars != cache || cache.gen != gen {
				return
			}
			cache.uploading = false
			if sess.State != service.ConnectionStateConnected {
				return
			}
			if err != nil {
				if s.currentDraft(d) {
					d.Error = "头像上传失败，" + theme.FriendlyError(err)
				} else if s.ActiveSessionID == req.SessionID {
					s.PushErrorToast(err)
				}
				return
			}
			d.Discard()
			cur := sess.ClientsByID[me.ID]
			if cur.UID != req.UID || (cur.AvatarHash != me.AvatarHash && cur.AvatarHash != avatar.Hash) {
				return
			}
			cur.AvatarHash = avatar.Hash
			sess.ClientsByID[me.ID] = cur
			cache.put(avatarKey{req.UID, avatar.Hash}, preview)
			if s.ActiveSessionID == req.SessionID {
				s.PushToast(ToastNotice{Title: "头像已更新", Type: "success"})
			}
		})
	}()
}
