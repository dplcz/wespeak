package store

import (
	"context"
	"errors"
	"strings"
	"time"
)

const (
	audioRouteListTimeout = 5 * time.Second
	// Switching to Bluetooth on Android 12+ may trigger a runtime permission dialog.
	audioRouteSetTimeout = time.Minute
)

// AudioRouteKind identifies the coarse output route category for mobile call UI.
type AudioRouteKind string

const (
	AudioRouteSpeaker   AudioRouteKind = "speaker"
	AudioRouteEarpiece  AudioRouteKind = "earpiece"
	AudioRouteBluetooth AudioRouteKind = "bluetooth"
	AudioRouteWired     AudioRouteKind = "wired"
	AudioRouteOther     AudioRouteKind = "other"
)

// AudioRouteItem is a UI-facing communication audio output route DTO with no
// dependency on voice/audio.
type AudioRouteItem struct {
	ID     string
	Name   string
	Kind   AudioRouteKind
	Active bool
}

// ShortLabel returns the concise plain-language Chinese label for compact call controls.
func (r AudioRouteItem) ShortLabel() string {
	switch r.Kind {
	case AudioRouteSpeaker:
		return "扬声器"
	case AudioRouteEarpiece:
		return "听筒"
	case AudioRouteBluetooth:
		return "蓝牙"
	case AudioRouteWired:
		return "耳机"
	default:
		if name := strings.TrimSpace(r.Name); name != "" {
			return name
		}
		return "音频输出"
	}
}

// DisplayLabel returns the full plain-language route name for route picker sheets.
func (r AudioRouteItem) DisplayLabel() string {
	if name := strings.TrimSpace(r.Name); name != "" {
		return name
	}
	return r.ShortLabel()
}

// AudioRouteUIState tracks available call audio output routes and picker sheet state.
type AudioRouteUIState struct {
	Loaded     bool
	Loading    bool
	Switching  bool
	PendingID  string
	PickerOpen bool
	Error      string
	Routes     []AudioRouteItem
}

// ClassifyAudioRouteKind maps a platform route ID and display label to a coarse AudioRouteKind.
func ClassifyAudioRouteKind(id, name string) AudioRouteKind {
	lowerID := strings.ToLower(strings.TrimSpace(id))
	category := lowerID
	if idx := strings.IndexByte(category, ':'); idx >= 0 {
		category = category[:idx]
	}
	switch {
	case category == "speaker":
		return AudioRouteSpeaker
	case category == "earpiece":
		return AudioRouteEarpiece
	case category == "bluetooth" || strings.HasPrefix(category, "bluetooth") || category == "bt" || category == "sco" || category == "ble":
		return AudioRouteBluetooth
	case category == "wired" || category == "usb" || category == "headset" || category == "headphone":
		return AudioRouteWired
	}

	lowerName := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lowerName, "扬声器") || strings.Contains(lowerName, "speaker"):
		return AudioRouteSpeaker
	case strings.Contains(lowerName, "听筒") || strings.Contains(lowerName, "earpiece"):
		return AudioRouteEarpiece
	case strings.Contains(lowerName, "蓝牙") || strings.Contains(lowerName, "bluetooth"):
		return AudioRouteBluetooth
	case strings.Contains(lowerName, "耳机") || strings.Contains(lowerName, "headset") ||
		strings.Contains(lowerName, "headphone") || strings.Contains(lowerName, "usb") ||
		strings.Contains(lowerName, "wired"):
		return AudioRouteWired
	default:
		return AudioRouteOther
	}
}

// HasAudioRoutes reports whether platform route providers are installed and at least
// one output route is currently available.
func (s *AppStore) HasAudioRoutes() bool {
	return s != nil && s.ListAudioRoutes != nil && s.SetAudioRoute != nil && len(s.AudioRoutes.Routes) > 0
}

// ActiveAudioRoute returns the currently active output route (or a sensible default
// fallback when no route is explicitly marked active).
func (s *AppStore) ActiveAudioRoute() (AudioRouteItem, bool) {
	if s == nil || len(s.AudioRoutes.Routes) == 0 {
		return AudioRouteItem{}, false
	}
	idx := activeAudioRouteIndex(s.AudioRoutes.Routes)
	return s.AudioRoutes.Routes[idx], true
}

// AlternateAudioRoute returns the other route when exactly two routes are available.
func (s *AppStore) AlternateAudioRoute() (AudioRouteItem, bool) {
	if s == nil || len(s.AudioRoutes.Routes) != 2 {
		return AudioRouteItem{}, false
	}
	idx := activeAudioRouteIndex(s.AudioRoutes.Routes)
	return s.AudioRoutes.Routes[1-idx], true
}

// OpenAudioRoutePicker opens the mobile audio output route picker sheet.
func (s *AppStore) OpenAudioRoutePicker() {
	if s == nil || s.ListAudioRoutes == nil || s.SetAudioRoute == nil {
		return
	}
	s.AudioRoutes.PickerOpen = true
}

// ClearAudioRouteProviders detaches platform route hooks and resets cached state.
func (s *AppStore) ClearAudioRouteProviders() {
	if s == nil {
		return
	}
	s.audioRouteRefreshSeq.Add(1)
	s.audioRouteSwitchSeq.Add(1)
	s.ListAudioRoutes = nil
	s.SetAudioRoute = nil
	s.AudioRoutes = AudioRouteUIState{}
}

// RefreshAudioRoutes queries available communication output routes asynchronously.
func (s *AppStore) RefreshAudioRoutes() {
	if s == nil || s.ListAudioRoutes == nil {
		return
	}
	listFn := s.ListAudioRoutes
	seq := s.audioRouteRefreshSeq.Add(1)
	s.AudioRoutes.Loading = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), audioRouteListTimeout)
		routes, err := listFn(ctx)
		cancel()

		s.DispatchUI(func() {
			if s.ListAudioRoutes == nil || seq != s.audioRouteRefreshSeq.Load() {
				return
			}
			s.AudioRoutes.Loading = false
			if err != nil {
				return
			}
			s.AudioRoutes.Loaded = true
			s.AudioRoutes.Routes = normalizeAudioRoutes(routes)
			if len(s.AudioRoutes.Routes) == 0 {
				s.AudioRoutes.PickerOpen = false
			}
		})
	}()
}

// ToggleSpeakerRoute toggles directly when two routes are available, or opens the
// route picker sheet when three or more routes (e.g. Bluetooth / wired) exist.
func (s *AppStore) ToggleSpeakerRoute() {
	if !s.HasAudioRoutes() || s.AudioRoutes.Switching {
		return
	}
	routes := s.AudioRoutes.Routes
	if len(routes) >= 3 {
		s.AudioRoutes.PickerOpen = true
		return
	}
	if len(routes) == 2 {
		idx := activeAudioRouteIndex(routes)
		s.SelectAudioRoute(routes[1-idx].ID)
	}
}

// SelectAudioRoute switches the active communication output route asynchronously.
func (s *AppStore) SelectAudioRoute(id string) {
	if s == nil || s.SetAudioRoute == nil || s.AudioRoutes.Switching {
		return
	}
	targetID := strings.TrimSpace(id)
	if targetID == "" {
		return
	}
	if active, ok := s.ActiveAudioRoute(); ok && active.Active && active.ID == targetID {
		s.AudioRoutes.PickerOpen = false
		s.AudioRoutes.Error = ""
		return
	}

	setFn := s.SetAudioRoute
	listFn := s.ListAudioRoutes
	switchSeq := s.audioRouteSwitchSeq.Add(1)
	s.AudioRoutes.Switching = true
	s.AudioRoutes.PendingID = targetID
	s.AudioRoutes.Error = ""
	s.AudioRoutes.PickerOpen = false

	go func() {
		setCtx, setCancel := context.WithTimeout(context.Background(), audioRouteSetTimeout)
		err := setFn(setCtx, targetID)
		setCancel()

		if err != nil {
			s.DispatchUI(func() {
				if s.SetAudioRoute == nil || switchSeq != s.audioRouteSwitchSeq.Load() {
					return
				}
				s.AudioRoutes.Switching = false
				s.AudioRoutes.PendingID = ""
				msg := audioRouteErrorText(err)
				if msg != "" {
					s.AudioRoutes.Error = msg
					s.PushToast(ToastNotice{Title: msg, Type: "error"})
				}
			})
			return
		}

		var (
			updated []AudioRouteItem
			listErr error
			refSeq  uint64
		)
		if listFn != nil {
			refSeq = s.audioRouteRefreshSeq.Add(1)
			listCtx, listCancel := context.WithTimeout(context.Background(), audioRouteListTimeout)
			updated, listErr = listFn(listCtx)
			listCancel()
		}

		s.DispatchUI(func() {
			if s.SetAudioRoute == nil || switchSeq != s.audioRouteSwitchSeq.Load() {
				return
			}
			s.AudioRoutes.Switching = false
			s.AudioRoutes.PendingID = ""
			s.AudioRoutes.Error = ""
			if listFn != nil && listErr == nil && refSeq == s.audioRouteRefreshSeq.Load() {
				norm := normalizeAudioRoutes(updated)
				if len(norm) > 0 && !hasExplicitActiveRoute(norm) {
					markActiveRoute(norm, targetID)
				}
				s.AudioRoutes.Routes = norm
				s.AudioRoutes.Loaded = true
				return
			}
			markActiveRoute(s.AudioRoutes.Routes, targetID)
		})
	}()
}

func activeAudioRouteIndex(routes []AudioRouteItem) int {
	for i, r := range routes {
		if r.Active {
			return i
		}
	}
	for i, r := range routes {
		if r.Kind == AudioRouteEarpiece {
			return i
		}
	}
	return 0
}

func hasExplicitActiveRoute(routes []AudioRouteItem) bool {
	for _, r := range routes {
		if r.Active {
			return true
		}
	}
	return false
}

func markActiveRoute(routes []AudioRouteItem, targetID string) {
	found := false
	for i := range routes {
		if routes[i].ID == targetID {
			found = true
			break
		}
	}
	if !found {
		return
	}
	for i := range routes {
		routes[i].Active = routes[i].ID == targetID
	}
}

func normalizeAudioRoutes(in []AudioRouteItem) []AudioRouteItem {
	if len(in) == 0 {
		return nil
	}
	out := make([]AudioRouteItem, 0, len(in))
	indexByID := make(map[string]int, len(in))
	for _, r := range in {
		id := strings.TrimSpace(r.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(r.Name)
		kind := r.Kind
		if kind == "" {
			kind = ClassifyAudioRouteKind(id, name)
		}
		if prevIdx, exists := indexByID[id]; exists {
			if r.Active {
				out[prevIdx].Active = true
			}
			if out[prevIdx].Name == "" && name != "" {
				out[prevIdx].Name = name
			}
			continue
		}
		indexByID[id] = len(out)
		out = append(out, AudioRouteItem{
			ID:     id,
			Name:   name,
			Kind:   kind,
			Active: r.Active,
		})
	}
	return out
}

func audioRouteErrorText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.Canceled) {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "切换音频输出超时，请重试"
	}
	lower := strings.ToLower(err.Error())
	switch {
	case strings.Contains(lower, "bluetooth_connect") || strings.Contains(lower, "missingpermission"):
		return "请在系统设置中允许 WeSpeak 使用蓝牙设备权限后重试"
	case strings.Contains(lower, "rejected"):
		return "当前无法切换到所选音频输出，请重试"
	default:
		return "切换音频输出失败，请检查设备连接后重试"
	}
}
