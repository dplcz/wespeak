package store

import (
	"context"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

const (
	// MinHostBannerRefreshInterval clamps server-configured banner refresh rates
	// so malicious or misconfigured servers cannot spam HTTP requests or CPU.
	MinHostBannerRefreshInterval = 30 * time.Second

	maxHostBannerRenderedW = 1024
	maxHostBannerRenderedH = 384
	maxHostButtonRenderedW = 128
	maxHostButtonRenderedH = 128
	hostMediaRetryBackoff  = time.Minute
)

// HostMessageModalState holds the server welcome/disconnect modal dialog.
// It lives on AppStore rather than SessionState so modalquit messages remain
// visible after the backend tears down the rejected session.
type HostMessageModalState struct {
	Open                 bool
	SessionID            string
	ServerName           string
	Message              string
	IsQuit               bool
	DeferredPrivilegeKey bool
	images               *remoteImageCache
}

type hostMediaSlot struct {
	rawURL  string
	safeURL string
	gen     uint64
	bitmap  *ui.Bitmap
	status  RemoteImageStatus
	loading bool
	retryAt time.Time
	cancel  context.CancelFunc
}

func (sl *hostMediaSlot) reset(rawURL string) {
	sl.gen++
	if sl.cancel != nil {
		sl.cancel()
		sl.cancel = nil
	}
	sl.rawURL = rawURL
	sl.safeURL = ""
	sl.bitmap = nil
	sl.status = RemoteImageIdle
	sl.loading = false
	sl.retryAt = time.Time{}
}

type hostMediaState struct {
	banner         hostMediaSlot
	button         hostMediaSlot
	bannerInterval time.Duration
	refreshCancel  context.CancelFunc
	bannerRefresh  func() // optional hook for tests
}

func (m *hostMediaState) stopRefresh() {
	if m.refreshCancel != nil {
		m.refreshCancel()
		m.refreshCancel = nil
	}
}

func (sess *SessionState) clearHostMedia() {
	if sess == nil || sess.hostMedia == nil {
		return
	}
	m := sess.hostMedia
	m.stopRefresh()
	m.banner.reset("")
	m.button.reset("")
	sess.hostMedia = nil
}

// OpenHostMessageModal displays the server welcome/disconnect dialog, resetting any
// previously cached modal-scoped remote images.
func (s *AppStore) OpenHostMessageModal(sessionID, serverName, message string, isQuit, deferPrivilegeKey bool) {
	if s == nil {
		return
	}
	s.clearHostMessageModalImages()
	s.HostMessageModal = HostMessageModalState{
		Open:                 true,
		SessionID:            strings.TrimSpace(sessionID),
		ServerName:           strings.TrimSpace(serverName),
		Message:              message,
		IsQuit:               isQuit,
		DeferredPrivilegeKey: !isQuit && deferPrivilegeKey,
	}
}

// CloseHostMessageModal dismisses the dialog, cancels/releases modal-scoped remote images,
// and opens a deferred privilege key prompt if the session is still connected.
func (s *AppStore) CloseHostMessageModal() {
	if s == nil {
		return
	}
	prev := s.HostMessageModal
	s.clearHostMessageModalImages()
	s.HostMessageModal = HostMessageModalState{}
	if !prev.IsQuit && prev.DeferredPrivilegeKey && prev.SessionID != "" &&
		prev.SessionID == s.ActiveSessionID && s.IsConnected() {
		s.OpenPrivilegeKeyModal(prev.SessionID, true)
	}
}

func (s *AppStore) clearHostMessageModalImages() {
	if s == nil || s.HostMessageModal.images == nil {
		return
	}
	s.HostMessageModal.images.cancel()
	s.HostMessageModal.images = nil
}

// ToggleBannerCollapsed flips the collapsed state for the active session's host banner.
func (s *AppStore) ToggleBannerCollapsed() {
	if s == nil {
		return
	}
	sess := s.Session()
	if sess == nil {
		return
	}
	sess.BannerCollapsed = !sess.BannerCollapsed
}

// HostBannerMedia returns the current decoded banner state without triggering network I/O.
func (s *AppStore) HostBannerMedia(sess *SessionState) RemoteImageResult {
	if s == nil || sess == nil || sess.State != service.ConnectionStateConnected || sess.hostMedia == nil {
		return RemoteImageResult{Status: RemoteImageIdle}
	}
	sl := &sess.hostMedia.banner
	return RemoteImageResult{Bitmap: sl.bitmap, Status: sl.status}
}

// HostButtonMedia returns the current decoded host button icon state without triggering network I/O.
func (s *AppStore) HostButtonMedia(sess *SessionState) RemoteImageResult {
	if s == nil || sess == nil || sess.State != service.ConnectionStateConnected || sess.hostMedia == nil {
		return RemoteImageResult{Status: RemoteImageIdle}
	}
	sl := &sess.hostMedia.button
	return RemoteImageResult{Bitmap: sl.bitmap, Status: sl.status}
}

// SyncHostMedia reconciles sess's HostBanner and HostButton loaders and periodic refresh
// timer with sess.Server. Safe to call repeatedly on Ready and ServerUpdated events.
func (s *AppStore) SyncHostMedia(sess *SessionState) {
	if s == nil || sess == nil {
		return
	}
	if sess.State != service.ConnectionStateConnected || s.IsSessionClosed(sess.SessionID) {
		sess.clearHostMedia()
		return
	}
	if sess.hostMedia == nil {
		sess.hostMedia = &hostMediaState{}
	}
	m := sess.hostMedia

	bannerURL := strings.TrimSpace(sess.Server.HostBannerGfxURL)
	buttonURL := strings.TrimSpace(sess.Server.HostButtonGfxURL)
	interval := clampBannerRefreshInterval(sess.Server.HostBannerGfxIntervalSec)

	bannerChanged := m.banner.rawURL != bannerURL
	if bannerChanged {
		m.stopRefresh()
		m.banner.reset(bannerURL)
		if bannerURL != "" {
			if safeURL, ok := ValidateBBCodeImageURL(bannerURL); !ok {
				m.banner.status = RemoteImageBlocked
			} else {
				m.banner.safeURL = safeURL
				m.banner.status = RemoteImageLoading
				s.fetchHostMediaSlot(sess, m, &m.banner, maxHostBannerRenderedW, maxHostBannerRenderedH, false)
			}
		}
	}

	if bannerChanged || m.bannerInterval != interval {
		m.stopRefresh()
		m.bannerInterval = interval
		if interval > 0 && m.banner.safeURL != "" && m.banner.status != RemoteImageBlocked {
			s.startHostBannerRefresh(sess, m, interval)
		}
	}

	if m.button.rawURL != buttonURL {
		m.button.reset(buttonURL)
		if buttonURL != "" {
			if safeURL, ok := ValidateBBCodeImageURL(buttonURL); !ok {
				m.button.status = RemoteImageBlocked
			} else {
				m.button.safeURL = safeURL
				m.button.status = RemoteImageLoading
				s.fetchHostMediaSlot(sess, m, &m.button, maxHostButtonRenderedW, maxHostButtonRenderedH, false)
			}
		}
	}
}

func clampBannerRefreshInterval(sec uint32) time.Duration {
	if sec == 0 {
		return 0
	}
	d := time.Duration(sec) * time.Second
	if d < MinHostBannerRefreshInterval {
		return MinHostBannerRefreshInterval
	}
	return d
}

func (s *AppStore) startHostBannerRefresh(sess *SessionState, m *hostMediaState, interval time.Duration) {
	ctx, cancel := context.WithCancel(context.Background())
	m.refreshCancel = cancel
	sessID := sess.SessionID
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.IsWindowVisible() {
					continue
				}
				s.DispatchUI(func() {
					if sess.hostMedia != m || s.IsSessionClosed(sessID) ||
						s.ActiveSessionID != sessID || sess.State != service.ConnectionStateConnected {
						return
					}
					if m.banner.safeURL == "" || m.banner.status == RemoteImageBlocked || m.banner.loading {
						return
					}
					if m.banner.status != RemoteImageReady && time.Now().Before(m.banner.retryAt) {
						return
					}
					if m.bannerRefresh != nil {
						m.bannerRefresh()
					}
					s.fetchHostMediaSlot(sess, m, &m.banner, maxHostBannerRenderedW, maxHostBannerRenderedH, m.banner.bitmap != nil)
				})
			}
		}
	}()
}

func (s *AppStore) fetchHostMediaSlot(sess *SessionState, m *hostMediaState, sl *hostMediaSlot, maxW, maxH int, keepOldBitmap bool) {
	safeURL := sl.safeURL
	if safeURL == "" || sl.loading {
		return
	}
	gen := sl.gen
	ctx, cancel := context.WithTimeout(context.Background(), BBCodeImageTimeout)
	sl.cancel = cancel
	sl.loading = true

	client := defaultBBCodeImageClient
	allowLoopback := false
	if s.bbcodeImageClient != nil {
		client = s.bbcodeImageClient
		allowLoopback = true
	}

	go func() {
		defer cancel()
		img, status := fetchAndSanitizeImage(ctx, client, safeURL, allowLoopback, maxW, maxH)
		s.DispatchUI(func() {
			if sess.hostMedia != m || sl.gen != gen {
				return
			}
			sl.loading = false
			sl.cancel = nil
			if status == RemoteImageReady && img != nil {
				sl.bitmap = ui.NewBitmap(img)
				sl.status = RemoteImageReady
				sl.retryAt = time.Time{}
				return
			}
			if status == RemoteImageReady {
				status = RemoteImageFailed
			}
			if keepOldBitmap && sl.bitmap != nil {
				// Keep the last decoded banner visible during failed background refreshes to avoid flicker.
				sl.retryAt = time.Now().Add(hostMediaRetryBackoff)
				return
			}
			sl.status = status
			sl.retryAt = time.Now().Add(hostMediaRetryBackoff)
		})
	}()
}

func summarizeHostMessage(raw string) string {
	return strings.Join(strings.Fields(strings.TrimSpace(raw)), " ")
}
