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

type callSyncCmd struct {
	active bool
	state  androidvoice.CallServiceState
}

type androidCallController struct {
	st     *store.AppStore
	svcApp *service.App

	mu          sync.Mutex
	hasDesired  bool
	desired     callSyncCmd
	lastActive  bool
	lastState   androidvoice.CallServiceState
	taskClosing bool
	stopped     bool

	wakeCh chan struct{}
	doneCh chan struct{}

	notifAsked atomic.Bool
	unsub      func()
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

	ctrl.unsub = androidvoice.OnCallAction(ctrl.handleAction)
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
	}
	androidvoice.Uninstall()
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

func (c *androidCallController) handleTaskRemoved() {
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
	if c.unsub != nil {
		c.unsub()
		c.unsub = nil
	}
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
