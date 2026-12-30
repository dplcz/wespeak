package store

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

type screenNV12Slot struct {
	ownerID  uint16
	streamID uint32
	width    int
	height   int
	yStride  int
	uvStride int
	y        []byte
	uv       []byte
}

func (sl *screenNV12Slot) copyFrom(f service.ScreenYUVFrame) bool {
	if f.Width <= 0 || f.Height <= 0 || f.Strides[0] <= 0 || f.Strides[1] <= 0 || f.Strides[1]%2 != 0 {
		return false
	}
	w := f.Width &^ 1
	h := f.Height &^ 1
	if w < 2 || h < 2 {
		return false
	}
	uvH := h / 2
	if len(f.Planes[0]) < f.Strides[0]*h || len(f.Planes[1]) < f.Strides[1]*uvH {
		return false
	}
	yLen := w * h
	uvLen := w * uvH
	if cap(sl.y) < yLen {
		sl.y = make([]byte, yLen)
	} else {
		sl.y = sl.y[:yLen]
	}
	if cap(sl.uv) < uvLen {
		sl.uv = make([]byte, uvLen)
	} else {
		sl.uv = sl.uv[:uvLen]
	}
	srcOff, dstOff := 0, 0
	for y := 0; y < h; y++ {
		copy(sl.y[dstOff:dstOff+w], f.Planes[0][srcOff:srcOff+w])
		srcOff += f.Strides[0]
		dstOff += w
	}
	srcOff, dstOff = 0, 0
	for y := 0; y < uvH; y++ {
		copy(sl.uv[dstOff:dstOff+w], f.Planes[1][srcOff:srcOff+w])
		srcOff += f.Strides[1]
		dstOff += w
	}
	sl.ownerID = f.OwnerClientID
	sl.streamID = f.StreamID
	sl.width = w
	sl.height = h
	sl.yStride = w
	sl.uvStride = w
	return true
}

// ScreenShareUIState holds desktop-only minimal UI state and a race-free triple buffer
// for NV12 screen frames handed to ui.Bitmap.UpdateYUV on the main UI thread.
type ScreenShareUIState struct {
	Status           service.ScreenStatusResp
	Sources          []service.ScreenCaptureSourceDTO
	LoadingSources   bool
	ModalOpen        bool
	SourceTab        string // "display" | "window"
	SelectedSourceID uint64
	SelectedIsWindow bool
	Preset           string // "low" | "medium" | "high"
	HideCursor       bool
	StageCollapsed   bool
	PopoutOpen       bool
	FitMode          string // "fit" | "original"
	Busy             bool
	LastError        string
	lastActiveBudget bool

	// Isolated signal bumped on the UI thread when a fresh NV12 frame arrives.
	FrameSeq *ui.Signal[uint64]

	frameMu        sync.Mutex
	slots          [3]screenNV12Slot
	displayed      int
	pending        int
	writing        int
	hasPending     bool
	unsubFrame     func()
	watchOpMu      sync.Mutex
	watchOpRunning bool
	watchOpQueue   []func()
	watchOpSeq     atomic.Uint64
}

func (s *AppStore) initScreenShareSync() {
	s.Screen.SourceTab = "display"
	s.Screen.Preset = "medium"
	s.Screen.FitMode = "fit"
	s.Screen.Status.DecodeMode = "auto"
	s.Screen.FrameSeq = ui.NewSignal[uint64](0)
	s.Screen.displayed = 0
	s.Screen.pending = 1
	s.Screen.writing = 2

	if s == nil || s.App == nil || s.App.ScreenShare == nil {
		return
	}
	if st, err := s.App.ScreenShare.GetStatus(context.Background(), service.ScreenGetStatusReq{}); err == nil {
		s.Screen.Status = st
		if st.SharePreset != "" {
			s.Screen.Preset = st.SharePreset
		}
	}
	s.Screen.unsubFrame = s.App.SubscribeScreenFrames(func(f service.ScreenYUVFrame) {
		if f.SessionID != "" && s.ActiveSessionID != "" && f.SessionID != s.ActiveSessionID {
			return
		}
		s.Screen.frameMu.Lock()
		ok := s.Screen.slots[s.Screen.writing].copyFrom(f)
		if ok {
			s.Screen.pending, s.Screen.writing = s.Screen.writing, s.Screen.pending
			s.Screen.hasPending = true
		}
		s.Screen.frameMu.Unlock()
		if ok {
			s.DispatchUI(func() {
				if s.Screen.FrameSeq != nil {
					s.Screen.FrameSeq.Set(s.Screen.FrameSeq.Peek() + 1)
				}
			})
		}
	})
}

// AcquireScreenDisplayFrame swaps the newest decoded NV12 frame into the UI-owned displayed slot.
// The returned slices remain valid exclusively on the UI thread until the next call.
func (s *AppStore) AcquireScreenDisplayFrame() (w, h, yStride, uvStride int, yPlane, uvPlane []byte, ok bool) {
	s.Screen.frameMu.Lock()
	if s.Screen.hasPending {
		s.Screen.displayed, s.Screen.pending = s.Screen.pending, s.Screen.displayed
		s.Screen.hasPending = false
	}
	sl := &s.Screen.slots[s.Screen.displayed]
	if sl.width <= 0 || sl.height <= 0 || len(sl.y) < sl.yStride*sl.height || len(sl.uv) < sl.uvStride*(sl.height/2) {
		s.Screen.frameMu.Unlock()
		return 0, 0, 0, 0, nil, nil, false
	}
	w, h = sl.width, sl.height
	yStride, uvStride = sl.yStride, sl.uvStride
	yPlane, uvPlane = sl.y, sl.uv
	s.Screen.frameMu.Unlock()
	return w, h, yStride, uvStride, yPlane, uvPlane, true
}

// ClearScreenFrameBuffer drops buffered NV12 frames when watching ends or resets.
func (s *AppStore) ClearScreenFrameBuffer() {
	s.Screen.frameMu.Lock()
	s.Screen.hasPending = false
	for i := range s.Screen.slots {
		s.Screen.slots[i].width = 0
		s.Screen.slots[i].height = 0
	}
	s.Screen.frameMu.Unlock()
}

// StopScreenFrameSub unregisters the frame subscription during shutdown.
func (s *AppStore) StopScreenFrameSub() {
	if s.Screen.unsubFrame != nil {
		s.Screen.unsubFrame()
		s.Screen.unsubFrame = nil
	}
}

func (s *AppStore) syncScreenMemoryBudget() {
	active := s.Screen.Status.Sharing || s.Screen.Status.Watching
	if active == s.Screen.lastActiveBudget {
		return
	}
	s.Screen.lastActiveBudget = active
	if s.OnScreenActiveChanged != nil {
		s.OnScreenActiveChanged(active)
	}
}

// ApplyScreenShareEvent handles EventScreenShareStateChanged on the UI thread.
func (s *AppStore) ApplyScreenShareEvent(ev service.ScreenShareStateChangedEvent) {
	if ev.Status.SessionID != "" && s.ActiveSessionID != "" && ev.Status.SessionID != s.ActiveSessionID {
		return
	}
	wasWatching := s.Screen.Status.Watching
	s.Screen.Status = ev.Status
	if ev.Status.SharePreset != "" && !s.Screen.ModalOpen {
		s.Screen.Preset = ev.Status.SharePreset
	}
	if wasWatching && !ev.Status.Watching {
		s.ClearScreenFrameBuffer()
		if s.Screen.PopoutOpen && s.CloseScreenPopout != nil {
			s.CloseScreenPopout()
		}
		s.Screen.PopoutOpen = false
	}
	s.syncScreenMemoryBudget()
	s.Bump()
}

// IsClientSharing reports whether clientID is currently announcing an active screen share.
func (s *AppStore) IsClientSharing(clientID uint16) bool {
	for _, r := range s.Screen.Status.RemoteShares {
		if r.ClientID == clientID {
			return true
		}
	}
	return false
}

// RemoteShareOwnerName resolves the display nickname for a sharing client.
func (s *AppStore) RemoteShareOwnerName(ownerID uint16) string {
	sess := s.Session()
	if sess != nil {
		if cl, ok := sess.ClientsByID[ownerID]; ok && strings.TrimSpace(cl.Name) != "" {
			return cl.Name
		}
	}
	return "频道成员"
}

// OpenScreenShareModal opens the share source picker and refreshes available screens/windows.
func (s *AppStore) OpenScreenShareModal() {
	s.Screen.ModalOpen = true
	s.Screen.LastError = ""
	if s.Screen.Preset == "" {
		s.Screen.Preset = "medium"
	}
	if s.Screen.SourceTab == "" {
		s.Screen.SourceTab = "display"
	}
	s.RefreshScreenSources()
	s.Bump()
}

// RefreshScreenSources enumerates monitors and windows asynchronously.
func (s *AppStore) RefreshScreenSources() {
	if s.App == nil || s.App.ScreenShare == nil {
		return
	}
	sessID := s.ActiveSessionID
	s.Screen.LoadingSources = true
	go func() {
		resp, err := s.App.ScreenShare.ListSources(context.Background(), service.ScreenListSourcesReq{SessionID: sessID})
		s.DispatchUI(func() {
			s.Screen.LoadingSources = false
			if err != nil {
				s.Screen.LastError = err.Error()
				s.Bump()
				return
			}
			s.Screen.Sources = resp.Sources
			found := false
			for _, src := range resp.Sources {
				if src.ID == s.Screen.SelectedSourceID && src.IsWindow == s.Screen.SelectedIsWindow {
					found = true
					break
				}
			}
			if !found {
				for _, src := range resp.Sources {
					if !src.IsWindow && src.Primary {
						s.Screen.SelectedSourceID = src.ID
						s.Screen.SelectedIsWindow = false
						found = true
						break
					}
				}
				if !found && len(resp.Sources) > 0 {
					s.Screen.SelectedSourceID = resp.Sources[0].ID
					s.Screen.SelectedIsWindow = resp.Sources[0].IsWindow
				}
			}
			s.Bump()
		})
	}()
}

// StartScreenShare submits the chosen source and preset to ScreenShareService.
func (s *AppStore) StartScreenShare() {
	if s.App == nil || s.App.ScreenShare == nil || s.Screen.Busy {
		return
	}
	sessID := s.ActiveSessionID
	srcID := s.Screen.SelectedSourceID
	isWin := s.Screen.SelectedIsWindow
	preset := s.Screen.Preset
	hideCur := s.Screen.HideCursor
	s.Screen.Busy = true
	s.Screen.LastError = ""
	go func() {
		resp, err := s.App.ScreenShare.StartShare(context.Background(), service.ScreenStartShareReq{
			SessionID:  sessID,
			SourceID:   srcID,
			IsWindow:   isWin,
			Preset:     preset,
			HideCursor: hideCur,
		})
		s.DispatchUI(func() {
			s.Screen.Busy = false
			if err != nil {
				s.Screen.LastError = "无法开始共享，请确认已在兼容频道中开启相关功能且系统版本受支持。"
				s.PushErrorToast(err)
				s.Bump()
				return
			}
			s.Screen.Status = resp
			s.Screen.ModalOpen = false
			s.syncScreenMemoryBudget()
			s.Bump()
		})
	}()
}

// StopScreenShare stops the local screen share.
func (s *AppStore) StopScreenShare() {
	if s.App == nil || s.App.ScreenShare == nil {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		resp, err := s.App.ScreenShare.StopShare(context.Background(), service.ScreenStopShareReq{SessionID: sessID})
		s.DispatchUI(func() {
			if err == nil {
				s.Screen.Status = resp
			}
			s.syncScreenMemoryBudget()
			s.Bump()
		})
	}()
}

// SetScreenPreset updates the quality preset ("low"/"medium"/"high").
func (s *AppStore) SetScreenPreset(preset string) {
	s.Screen.Preset = preset
	if s.App == nil || s.App.ScreenShare == nil {
		s.Bump()
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		resp, err := s.App.ScreenShare.SetPreset(context.Background(), service.ScreenSetPresetReq{
			SessionID: sessID,
			Preset:    preset,
		})
		s.DispatchUI(func() {
			if err == nil {
				s.Screen.Status = resp
			}
			s.Bump()
		})
	}()
}

func (s *AppStore) enqueueScreenWatchOp(fn func()) {
	s.Screen.watchOpMu.Lock()
	s.Screen.watchOpQueue = append(s.Screen.watchOpQueue, fn)
	if s.Screen.watchOpRunning {
		s.Screen.watchOpMu.Unlock()
		return
	}
	s.Screen.watchOpRunning = true
	s.Screen.watchOpMu.Unlock()

	go func() {
		for {
			s.Screen.watchOpMu.Lock()
			if len(s.Screen.watchOpQueue) == 0 {
				s.Screen.watchOpRunning = false
				s.Screen.watchOpMu.Unlock()
				return
			}
			op := s.Screen.watchOpQueue[0]
			s.Screen.watchOpQueue[0] = nil
			s.Screen.watchOpQueue = s.Screen.watchOpQueue[1:]
			s.Screen.watchOpMu.Unlock()
			op()
		}
	}()
}

// StartScreenWatch subscribes to ownerID's shared screen.
func (s *AppStore) StartScreenWatch(ownerID uint16) {
	if s.App == nil || s.App.ScreenShare == nil {
		return
	}
	sessID := s.ActiveSessionID
	s.Screen.StageCollapsed = false
	seq := s.Screen.watchOpSeq.Add(1)
	s.enqueueScreenWatchOp(func() {
		resp, err := s.App.ScreenShare.StartWatch(context.Background(), service.ScreenStartWatchReq{
			SessionID: sessID,
			ClientID:  ownerID,
		})
		s.DispatchUI(func() {
			if seq != s.Screen.watchOpSeq.Load() {
				return
			}
			if err != nil {
				s.PushErrorToast(err)
				s.Bump()
				return
			}
			s.Screen.Status = resp
			s.syncScreenMemoryBudget()
			s.Bump()
		})
	})
}

// StopScreenWatch stops watching the active shared screen.
func (s *AppStore) StopScreenWatch() {
	if s.App == nil || s.App.ScreenShare == nil {
		return
	}
	sessID := s.ActiveSessionID
	if s.Screen.PopoutOpen && s.CloseScreenPopout != nil {
		s.CloseScreenPopout()
	}
	s.Screen.PopoutOpen = false
	s.ClearScreenFrameBuffer()
	seq := s.Screen.watchOpSeq.Add(1)
	s.enqueueScreenWatchOp(func() {
		resp, err := s.App.ScreenShare.StopWatch(context.Background(), service.ScreenStopWatchReq{SessionID: sessID})
		s.DispatchUI(func() {
			if seq != s.Screen.watchOpSeq.Load() {
				return
			}
			if err == nil {
				s.Screen.Status = resp
			}
			s.syncScreenMemoryBudget()
			s.Bump()
		})
	})
}

// SetScreenDecodeMode hot-switches watching decode mode ("auto"/"hw"/"sw").
func (s *AppStore) SetScreenDecodeMode(mode string) {
	if s.App == nil || s.App.ScreenShare == nil {
		return
	}
	sessID := s.ActiveSessionID
	go func() {
		resp, err := s.App.ScreenShare.SetDecodeMode(context.Background(), service.ScreenSetDecodeModeReq{
			SessionID: sessID,
			Mode:      mode,
		})
		s.DispatchUI(func() {
			if err == nil {
				s.Screen.Status = resp
			}
			s.Bump()
		})
	}()
}
