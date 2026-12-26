//go:build android && cgo

package main

import (
	"context"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"ts3client/internal/androidvoice"
	"ts3client/internal/gui/store"
	"ts3client/service"
)

const networkReconnectDebounce = 400 * time.Millisecond

type callSyncCmd struct {
	active bool
	state  androidvoice.CallServiceState
}

type androidCallController struct {
	st     *store.AppStore
	svcApp *service.App

	mu           sync.Mutex
	hasDesired   bool
	desired      callSyncCmd
	lastActive   bool
	lastState    androidvoice.CallServiceState
	routesSynced bool
	taskClosing  bool
	stopped      bool

	wakeCh chan struct{}
	doneCh chan struct{}

	notifAsked atomic.Bool
	unsubs     []func()

	focusMu          sync.Mutex
	focusPaused      bool
	focusSessID      string
	savedInputMuted  bool
	savedOutputMuted bool

	netMu    sync.Mutex
	netTimer *time.Timer
}

var activeCallCtrl *androidCallController

func installAndroidBridge(st *store.AppStore, svcApp *service.App) {
	androidvoice.Install()
	if st == nil || svcApp == nil {
		return
	}
	ctrl := &androidCallController{
		st:     st,
		svcApp: svcApp,
		wakeCh: make(chan struct{}, 1),
		doneCh: make(chan struct{}),
	}
	activeCallCtrl = ctrl
	st.ScanIdentityQR = androidvoice.ScanIdentity
	st.ListAudioRoutes = listAndroidAudioRoutes
	st.SetAudioRoute = androidvoice.SetRoute

	ctrl.unsubs = append(ctrl.unsubs,
		androidvoice.OnCallAction(ctrl.handleAction),
		androidvoice.OnAudioFocus(ctrl.handleAudioFocus),
		androidvoice.OnRoutesChanged(ctrl.handleRoutesChanged),
		androidvoice.OnNetworkChanged(ctrl.handleNetworkChanged),
	)
	st.OnTrayDirty = func() {
		ctrl.syncFromStore()
	}
	go ctrl.run()
	ctrl.syncFromStore()
}

func clearAndroidBridge() {
	if ctrl := activeCallCtrl; ctrl != nil {
		activeCallCtrl = nil
		ctrl.stop()
		if ctrl.st != nil {
			ctrl.st.ClearAudioRouteProviders()
		}
	}
	androidvoice.Uninstall()
}

func listAndroidAudioRoutes(ctx context.Context) ([]store.AudioRouteItem, error) {
	devs, err := androidvoice.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]store.AudioRouteItem, 0, len(devs))
	for _, d := range devs {
		if d.ID == "" {
			continue
		}
		out = append(out, store.AudioRouteItem{
			ID:     d.ID,
			Name:   d.Name,
			Kind:   store.ClassifyAudioRouteKind(d.ID, d.Name),
			Active: d.IsDefault,
		})
	}
	return out, nil
}

func fetchNativeDiagnostics() (deviceInfo string, extra []diagSection, hasCrash bool) {
	rep, err := androidvoice.GetDiagnostics(nil)
	if err != nil {
		log.Printf("ts3android: failed to read native diagnostics: %v", err)
		return "", nil, false
	}
	hasCrash = rep.KotlinCrash != ""
	extra = []diagSection{
		{Title: "Android Exit Reasons (API 30+)", Body: rep.ExitReasons},
		{Title: "Kotlin/JVM Crash Log", Body: rep.KotlinCrash},
		{Title: "Android Native Service Log", Body: rep.AndroidLog},
	}
	return rep.Device, extra, hasCrash
}

func clearNativeDiagnostics() {
	if err := androidvoice.ClearDiagnostics(nil); err != nil {
		log.Printf("ts3android: failed to clear native diagnostics: %v", err)
	}
}

func (c *androidCallController) syncFromStore() {
	active, state := computeCallServiceState(c.st)
	if active && c.notifAsked.CompareAndSwap(false, true) {
		go func() {
			_, _, err := androidvoice.EnsureNotificationPermission(nil)
			if err != nil {
				log.Printf("ts3android: notification permission check failed: %v", err)
			}
		}()
	}

	c.mu.Lock()
	if c.stopped || c.taskClosing {
		c.mu.Unlock()
		return
	}
	c.desired = callSyncCmd{active: active, state: state}
	c.hasDesired = true
	c.wakeLocked()
	c.mu.Unlock()
}

func (c *androidCallController) wakeLocked() {
	select {
	case c.wakeCh <- struct{}{}:
	default:
	}
}

func (c *androidCallController) run() {
	defer close(c.doneCh)
	for range c.wakeCh {
		for {
			c.mu.Lock()
			if c.stopped {
				c.mu.Unlock()
				return
			}
			if !c.hasDesired {
				c.mu.Unlock()
				break
			}
			cmd := c.desired
			c.hasDesired = false
			prevActive := c.lastActive
			prevState := c.lastState
			c.mu.Unlock()

			if !cmd.active {
				c.mu.Lock()
				c.routesSynced = false
				c.mu.Unlock()
				c.resetFocusState()
				if prevActive {
					if err := androidvoice.StopCallService(nil); err != nil {
						log.Printf("ts3android: stop call service failed: %v", err)
					}
					c.mu.Lock()
					c.lastActive = false
					c.lastState = androidvoice.CallServiceState{}
					c.mu.Unlock()
				}
				continue
			}

			c.mu.Lock()
			needRoutes := !c.routesSynced
			if needRoutes {
				c.routesSynced = true
			}
			c.mu.Unlock()
			if needRoutes {
				c.st.DispatchUI(func() {
					c.st.RefreshAudioRoutes()
				})
			}

			if prevActive && cmd.state == prevState {
				continue
			}

			var err error
			if !prevActive {
				err = androidvoice.StartCallService(nil, cmd.state)
			} else {
				err = androidvoice.UpdateCallService(nil, cmd.state)
			}
			if err != nil {
				log.Printf("ts3android: call service sync failed: %v", err)
				continue
			}
			c.mu.Lock()
			c.lastActive = true
			c.lastState = cmd.state
			c.mu.Unlock()
		}
	}
}

func (c *androidCallController) handleAction(action string) {
	switch action {
	case "toggleMute":
		c.st.DispatchUI(func() {
			c.st.ToggleInputMute()
		})
	case "disconnect":
		c.st.DispatchUI(func() {
			if sess := c.st.LiveSession(); sess != nil {
				c.st.DisconnectSessionTab(sess.SessionID)
			}
		})
	case "taskRemoved":
		go c.handleTaskRemoved()
	}
}

func (c *androidCallController) handleAudioFocus(state string) {
	go func() {
		c.focusMu.Lock()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()

		vs, err := c.svcApp.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil || vs.SessionID == "" {
			c.focusPaused = false
			c.focusSessID = ""
			c.focusMu.Unlock()
			return
		}

		changed := false
		switch state {
		case "paused":
			if !c.focusPaused {
				c.focusPaused = true
				c.focusSessID = vs.SessionID
				c.savedInputMuted = vs.InputMuted
				c.savedOutputMuted = vs.OutputMuted
			}
			t := true
			if !vs.OutputMuted {
				_, _ = c.svcApp.Voice.SetOutputMuted(ctx, service.SetMuteReq{SessionID: vs.SessionID, Muted: &t})
				changed = true
			}
			if !vs.InputMuted {
				_, _ = c.svcApp.Voice.SetInputMuted(ctx, service.SetMuteReq{SessionID: vs.SessionID, Muted: &t})
				changed = true
			}
		case "gained":
			if !c.focusPaused {
				c.focusMu.Unlock()
				return
			}
			sameSess := vs.SessionID == c.focusSessID
			savedIn := c.savedInputMuted
			savedOut := c.savedOutputMuted
			c.focusPaused = false
			c.focusSessID = ""
			if sameSess {
				if vs.OutputMuted != savedOut {
					_, _ = c.svcApp.Voice.SetOutputMuted(ctx, service.SetMuteReq{SessionID: vs.SessionID, Muted: &savedOut})
					changed = true
				}
				if vs.InputMuted != savedIn {
					_, _ = c.svcApp.Voice.SetInputMuted(ctx, service.SetMuteReq{SessionID: vs.SessionID, Muted: &savedIn})
					changed = true
				}
			}
		}
		c.focusMu.Unlock()

		if changed {
			c.st.DispatchUI(func() {
				c.st.RefreshVoiceStatus()
			})
		}
	}()
}

func (c *androidCallController) resetFocusState() {
	c.focusMu.Lock()
	c.focusPaused = false
	c.focusSessID = ""
	c.focusMu.Unlock()
}

func (c *androidCallController) handleRoutesChanged() {
	c.st.DispatchUI(func() {
		c.st.RefreshDevices()
		c.st.RefreshAudioRoutes()
	})
}

func (c *androidCallController) handleNetworkChanged(transport string, available bool) {
	if !available {
		return
	}
	c.mu.Lock()
	stopped := c.stopped || c.taskClosing
	c.mu.Unlock()
	if stopped {
		return
	}
	c.netMu.Lock()
	if c.netTimer != nil {
		c.netTimer.Stop()
	}
	c.netTimer = time.AfterFunc(networkReconnectDebounce, func() {
		c.mu.Lock()
		stopped := c.stopped || c.taskClosing
		c.mu.Unlock()
		if stopped {
			return
		}
		log.Printf("ts3android: network switched (%s), triggering fast reconnect", transport)
		c.svcApp.NotifyNetworkChanged()
	})
	c.netMu.Unlock()
}

func (c *androidCallController) handleTaskRemoved() {
	c.resetFocusState()
	c.mu.Lock()
	if c.taskClosing {
		c.mu.Unlock()
		return
	}
	c.taskClosing = true
	c.hasDesired = false
	c.mu.Unlock()

	if err := c.svcApp.QuickDisconnect("app closed"); err != nil {
		log.Printf("ts3android: quick disconnect on task removal failed: %v", err)
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := androidvoice.StopCallService(stopCtx); err != nil {
		log.Printf("ts3android: stop call service after task removal failed: %v", err)
	}

	c.mu.Lock()
	c.lastActive = false
	c.lastState = androidvoice.CallServiceState{}
	c.taskClosing = false
	c.mu.Unlock()
}

func (c *androidCallController) stop() {
	for _, unsub := range c.unsubs {
		if unsub != nil {
			unsub()
		}
	}
	c.unsubs = nil
	c.mu.Lock()
	if c.stopped {
		c.mu.Unlock()
		return
	}
	c.stopped = true
	wasActive := c.lastActive
	c.lastActive = false
	c.hasDesired = false
	c.mu.Unlock()

	c.netMu.Lock()
	if c.netTimer != nil {
		c.netTimer.Stop()
		c.netTimer = nil
	}
	c.netMu.Unlock()
	c.resetFocusState()

	close(c.wakeCh)
	<-c.doneCh
	if wasActive {
		stopCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = androidvoice.StopCallService(stopCtx)
	}
}

func computeCallServiceState(st *store.AppStore) (bool, androidvoice.CallServiceState) {
	if st == nil {
		return false, androidvoice.CallServiceState{}
	}
	sess := st.LiveSession()
	if sess == nil {
		return false, androidvoice.CallServiceState{}
	}
	srvName := sess.Server.Name
	if srvName == "" {
		srvName = sess.Address
	}
	if srvName == "" {
		srvName = "WeSpeak"
	}

	connected := sess.State == service.ConnectionStateConnected
	me, _ := sess.ClientsByID[sess.OwnClientID]
	muted := st.Voice.InputMuted || me.InputMuted
	deafened := st.Voice.OutputMuted || me.OutputMuted
	micActive := connected && st.Voice.InputHardware

	var title, text string
	if sess.State == service.ConnectionStateReconnecting {
		title = srvName + " · 正在重连…"
		text = "正在恢复语音连接"
	} else {
		title = srvName
		if ch, ok := sess.ChannelsByID[sess.OwnChannelID]; ok && ch.Name != "" {
			text = ch.Name
		} else {
			text = "语音通话中"
		}
		switch {
		case deafened:
			text += "（已全静音）"
		case muted:
			text += "（已闭麦）"
		case !st.Voice.InputHardware:
			text += "（仅收听）"
		}
	}

	return true, androidvoice.CallServiceState{
		Title:     title,
		Text:      text,
		Muted:     muted,
		MicActive: micActive,
	}
}
