package store

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

type iconEntry struct {
	bitmap   *ui.Bitmap
	lastUsed time.Time
	retryAt  time.Time
}

const (
	iconCacheLimit     = 128
	maxConcurrentIcons = 2
	// TS3 reserves IDs 1..1000 for built-in client icons; custom uploaded icons live above this range.
	builtinIconMaxID = 1000
)

// All cache mutations run on the UI thread. Loaded bitmaps survive disconnects until tab close.
type iconCache struct {
	ctx     context.Context
	cancel  context.CancelFunc
	gen     uint64
	entries map[uint32]iconEntry
	loading map[uint32]bool
}

func (sess *SessionState) iconCache() *iconCache {
	if sess.icons == nil {
		ctx, cancel := context.WithCancel(context.Background())
		sess.icons = &iconCache{
			ctx:     ctx,
			cancel:  cancel,
			entries: make(map[uint32]iconEntry),
			loading: make(map[uint32]bool),
		}
	}
	return sess.icons
}

func (sess *SessionState) cancelIconDownloads() {
	cache := sess.icons
	if cache == nil {
		return
	}
	cache.cancel()
	cache.ctx, cache.cancel = context.WithCancel(context.Background())
	cache.gen++
	clear(cache.loading)
	for id, v := range cache.entries {
		if v.bitmap == nil {
			delete(cache.entries, id)
		}
	}
}

func (sess *SessionState) clearIcons() {
	if sess.icons != nil {
		sess.icons.cancel()
		sess.icons = nil
	}
}

func (cache *iconCache) put(id uint32, bitmap *ui.Bitmap) {
	now := time.Now()
	entry := iconEntry{bitmap: bitmap, lastUsed: now}
	if bitmap == nil {
		entry.retryAt = now.Add(time.Minute)
	}
	cache.entries[id] = entry
	if len(cache.entries) > iconCacheLimit {
		oldest := id
		for k, v := range cache.entries {
			if v.lastUsed.Before(cache.entries[oldest].lastUsed) {
				oldest = k
			}
		}
		delete(cache.entries, oldest)
	}
}

// IconBitmap lazily downloads and caches custom TS3 icons (/icon_<id>).
// Built-in icon IDs (<= 1000), loading entries, and failures return nil so callers fall back cleanly.
// When disconnected, already-loaded bitmaps remain visible without starting new network transfers.
func (s *AppStore) IconBitmap(iconID uint32) *ui.Bitmap {
	if iconID == 0 || iconID <= builtinIconMaxID || s.App == nil {
		return nil
	}
	sess := s.Session()
	if cache := sess.icons; cache != nil {
		if v, found := cache.entries[iconID]; found && (v.bitmap != nil || (s.IsConnected() && time.Now().Before(v.retryAt))) {
			v.lastUsed = time.Now()
			cache.entries[iconID] = v
			return v.bitmap
		}
	}
	if !s.IsConnected() {
		return nil
	}
	cache := sess.iconCache()
	if cache.loading[iconID] || len(cache.loading) >= maxConcurrentIcons {
		return nil
	}
	cache.loading[iconID] = true
	reqCtx := cache.ctx
	gen := cache.gen
	configDir := s.cacheConfigDir()
	diskKey, hasDiskKey := iconDiskKey(sess.Server.UID, iconID)
	req := service.GetIconReq{SessionID: sess.SessionID, IconID: iconID}
	go func() {
		var bitmap *ui.Bitmap
		var dc *diskCache
		if hasDiskKey && configDir != "" {
			dc = newIconDiskCache(configDir)
			if cached, ok := dc.get(diskKey); ok {
				if bmp, valid := decodeCachedPNG(cached, iconCachedMaxDim); valid {
					bitmap = bmp
				} else {
					dc.remove(diskKey)
				}
			}
		}
		if bitmap == nil {
			if reqCtx.Err() != nil {
				s.DispatchUI(func() {
					if sess.icons == cache && cache.gen == gen {
						delete(cache.loading, iconID)
					}
				})
				return
			}
			ctx, cancel := context.WithTimeout(reqCtx, 12*time.Second)
			icon, err := s.App.Connection.GetIcon(ctx, req)
			cancel()
			if err == nil {
				bitmap, _ = ui.DecodeBitmap(icon.PNG)
				if bitmap != nil && dc != nil && reqCtx.Err() == nil {
					_ = dc.put(diskKey, icon.PNG)
				}
			}
		}
		s.DispatchUI(func() {
			if sess.icons != cache || cache.gen != gen {
				return
			}
			delete(cache.loading, iconID)
			cache.put(iconID, bitmap)
		})
	}()
	return nil
}
