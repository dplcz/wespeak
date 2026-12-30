package store

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"time"

	"ts3client/internal/gui/sounds"
	"ts3client/service"
)

const (
	// eventBatchInterval coalesces bursty channel/client delta events into 60fps UI updates.
	eventBatchInterval = 16 * time.Millisecond
	// meterVisibleFloorDB matches VoiceDock and MicMeter's -72 dBFS minimum rendered bar floor.
	meterVisibleFloorDB = -72.0
	// workspaceMeterMinInterval caps the slim 4px VoiceDock bar to 10Hz to reduce speaking-time GC churn.
	workspaceMeterMinInterval = 100 * time.Millisecond
)

// EventBridge subscribes to service.App events on one background goroutine,
// isolates 20Hz EventAudioLevel to the lock-free atomic slot, batches world-state deltas,
// and dispatches UI updates safely via AppStore.DispatchUI.
type EventBridge struct {
	store *AppStore

	mu      sync.Mutex
	unsub   func()
	stopCh  chan struct{}
	doneCh  chan struct{}
	started bool
}

// NewEventBridge constructs an idle EventBridge bound to store.
func NewEventBridge(st *AppStore) *EventBridge {
	return &EventBridge{store: st}
}

// Start begins consuming service.App events. Safe to call once.
func (b *EventBridge) Start() {
	b.mu.Lock()
	if b.started {
		b.mu.Unlock()
		return
	}
	b.started = true
	b.stopCh = make(chan struct{})
	b.doneCh = make(chan struct{})
	evCh, unsub := b.store.App.Subscribe(256)
	b.unsub = unsub
	b.mu.Unlock()

	go b.loop(evCh, b.stopCh, b.doneCh)
}

// Stop unsubscribes from service.App and waits for the bridge goroutine to exit cleanly.
func (b *EventBridge) Stop() {
	b.mu.Lock()
	if !b.started {
		b.mu.Unlock()
		return
	}
	b.started = false
	unsub := b.unsub
	stopCh := b.stopCh
	doneCh := b.doneCh
	b.mu.Unlock()

	close(stopCh)
	if unsub != nil {
		unsub()
	}
	<-doneCh
}

func (b *EventBridge) shouldRepaintAudioLevel(
	cur service.AudioLevelDTO,
	hasPrev bool,
	prev service.AudioLevelDTO,
	now time.Time,
	lastRepaintAt time.Time,
) bool {
	if !b.store.IsWindowVisible() {
		return false
	}
	page := b.store.ActivePage
	onAudioPage := page == PageAudio
	onWorkspace := page == PageWorkspace && b.store.IsSessionActive()
	if !onAudioPage && !onWorkspace {
		return false
	}
	// When muted/deafened and not running offline mic test, the meter renders static idle state.
	if !b.store.MicTest.Running && (b.store.Voice.InputMuted || b.store.Voice.OutputMuted) {
		return false
	}
	if !hasPrev {
		return true
	}
	// Always reflect speaking/whispering transitions immediately so indicators stay crisp.
	if cur.Active != prev.Active || cur.Whispering != prev.Whispering {
		return true
	}
	if onAudioPage {
		if (cur.SpeechProb >= 0.55) != (prev.SpeechProb >= 0.55) {
			return true
		}
		thrMoved := math.Abs(cur.DynamicThresholdDB-prev.DynamicThresholdDB) >= 0.8
		nfMoved := math.Abs(cur.NoiseFloorDB-prev.NoiseFloorDB) >= 0.8
		if cur.RMSDB <= meterVisibleFloorDB && prev.RMSDB <= meterVisibleFloorDB &&
			cur.PeakDB <= meterVisibleFloorDB && prev.PeakDB <= meterVisibleFloorDB &&
			!thrMoved && !nfMoved {
			return false
		}
		return math.Abs(cur.RMSDB-prev.RMSDB) >= 0.6 ||
			math.Abs(cur.PeakDB-prev.PeakDB) >= 0.8 ||
			thrMoved || nfMoved
	}
	// Workspace VoiceDock renders only a slim 4px RMS bar (floor at -72 dBFS):
	// cap to 10Hz and ignore small (<1.8 dB) level jitter to curb full-tree repaint allocations.
	if !lastRepaintAt.IsZero() && now.Sub(lastRepaintAt) < workspaceMeterMinInterval {
		return false
	}
	if cur.RMSDB <= meterVisibleFloorDB && prev.RMSDB <= meterVisibleFloorDB && !cur.Active {
		return false
	}
	return math.Abs(cur.RMSDB-prev.RMSDB) >= 1.8
}

func (b *EventBridge) loop(evCh <-chan service.Event, stopCh <-chan struct{}, doneCh chan struct{}) {
	defer close(doneCh)

	var (
		batch               []service.Event
		timer               *time.Timer
		timerC              <-chan time.Time
		needTree            bool
		treeSessID          string
		hasLastRepaintLevel bool
		lastRepaintLevel    service.AudioLevelDTO
		lastRepaintAt       time.Time
	)

	flush := func() {
		if len(batch) == 0 && !needTree {
			return
		}
		events := batch
		batch = nil
		refreshTree := needTree
		sessID := treeSessID
		needTree = false
		treeSessID = ""

		var snap *service.ChannelTreeSnapshotDTO
		if refreshTree {
			if got, err := b.store.App.Channel.GetTree(context.Background(), service.GetChannelTreeReq{SessionID: sessID}); err == nil {
				snap = &got
			}
		}

		b.store.DispatchUI(func() {
			for _, ev := range events {
				b.store.ApplyEvent(ev)
			}
			if snap != nil && !b.store.IsSessionClosed(snap.SessionID) {
				sess := b.store.SessionByID(snap.SessionID)
				b.store.applySessionSnapshot(sess, *snap)
			}
		})
	}

	scheduleFlush := func() {
		if timer == nil {
			timer = time.NewTimer(eventBatchInterval)
			timerC = timer.C
		}
	}

	for {
		select {
		case <-stopCh:
			if timer != nil {
				timer.Stop()
			}
			return

		case <-timerC:
			timer = nil
			timerC = nil
			flush()

		case ev, ok := <-evCh:
			if !ok {
				if timer != nil {
					timer.Stop()
				}
				flush()
				return
			}

			// Fast-path isolation for 20Hz EventAudioLevel:
			// always update the lock-free atomic slot, but only request a full UI repaint when
			// the window is visible on a meter-bearing page and rendered pixels actually change.
			if ev.Name == service.EventAudioLevel {
				if payload, ok := ev.Payload.(service.AudioLevelEvent); ok {
					b.store.SetAudioLevel(payload.Level)
					now := ev.At
					if now.IsZero() {
						now = time.Now()
					}
					if b.shouldRepaintAudioLevel(payload.Level, hasLastRepaintLevel, lastRepaintLevel, now, lastRepaintAt) {
						hasLastRepaintLevel = true
						lastRepaintLevel = payload.Level
						lastRepaintAt = now
						b.store.DispatchAudioLevel()
					}
				}
				continue
			}

			// Mark delta events that structurally affect the channel/client tree for a single coalesced snapshot sync.
			switch ev.Name {
			case service.EventChannelAdded,
				service.EventChannelUpdated,
				service.EventChannelMoved,
				service.EventChannelRemoved,
				service.EventChannelSubscriptionChanged,
				service.EventClientEntered,
				service.EventClientLeft,
				service.EventClientMoved,
				service.EventClientUpdated:
				needTree = true
				treeSessID = ev.SessionID
			}

			batch = append(batch, ev)
			// Immediate flush on high-priority interactive events.
			switch ev.Name {
			case service.EventReady,
				service.EventDisconnected,
				service.EventConnectionStateChanged,
				service.EventChannelTreeSnapshot,
				service.EventTextMessage,
				service.EventPoke,
				service.EventClientTalkingChanged,
				service.EventUpdateProgress,
				service.EventBluetoothAudioStateChanged,
				service.EventVLANStateChanged,
				service.EventScreenShareStateChanged:
				if timer != nil {
					timer.Stop()
					timer = nil
					timerC = nil
				}
				flush()
			default:
				scheduleFlush()
			}
		}
	}
}

// ApplyEvent mutates AppStore state for one service.Event. Must run on the UI thread.
func (s *AppStore) ApplyEvent(ev service.Event) {
	// Ignore late session events for tabs that have already been closed or replaced so they
	// never get resurrected as empty "连接中…" disconnected ghost tabs.
	if ev.SessionID != "" && s.IsSessionClosed(ev.SessionID) {
		if ev.Name == service.EventDisconnected {
			if p, ok := ev.Payload.(service.DisconnectedEvent); ok && p.Voluntary {
				s.PlayCue(sounds.CueDisconnected)
			}
			s.stopStatsPolling()
			s.notifyTrayDirty()
		}
		return
	}

	switch ev.Name {
	case service.EventConnectionStateChanged:
		p, ok := ev.Payload.(service.ConnectionStateChangedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		// Avoid creating a ghost disconnected tab if a new connection fails before becoming ready.
		sess, exists := s.Sessions[p.SessionID]
		if !exists {
			if p.NewState != service.ConnectionStateConnected && p.NewState != service.ConnectionStateReconnecting {
				return
			}
			sess = s.SessionByID(p.SessionID)
		}
		if p.SessionID != "" && p.NewState != service.ConnectionStateDisconnected {
			s.ActiveSessionID = p.SessionID
		}
		sess.State = p.NewState
		sess.Connecting = p.NewState == service.ConnectionStateConnecting
		if p.NewState != service.ConnectionStateConnected {
			s.resetSessionOperations(p.SessionID, true)
		}
		if p.NewState == service.ConnectionStateConnected {
			sess.StatusBanner = ""
			sess.ReconnectAttempt = 0
			s.startStatsPolling(p.SessionID)
		} else if p.NewState == service.ConnectionStateDisconnected {
			sess.StatusBanner = ""
			s.stopStatsPolling()
		}
		s.notifyTrayDirty()

	case service.EventReady:
		p, ok := ev.Payload.(service.ReadyEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		s.ActiveSessionID = p.SessionID
		sess.State = service.ConnectionStateConnected
		sess.Connecting = false
		if p.Address != "" {
			sess.Address = p.Address
		}
		// An automatic reconnect carries the original metadata even if the
		// user has since saved or deleted a bookmark in this session.
		if !p.Reconnected {
			sess.BookmarkID = p.BookmarkID
			sess.BookmarkName = p.BookmarkName
		}
		sess.OwnClientID = p.OwnClientID
		sess.Server = p.Server
		sess.StatusBanner = ""
		sess.ReconnectAttempt = 0
		sess.ReadyAt = time.Now()
		if p.Reconnected {
			s.resetSessionOperations(p.SessionID, true)
			sess.LatestStats = nil
			sess.BytesSentTotal = 0
			sess.BytesRecvTotal = 0
			sess.PingHistory = nil
		}
		s.PlayCue(sounds.CueConnected)
		if p.Reconnected {
			s.AppendActivity(sess, "server", "已重新连接到 "+p.Server.Name)
			s.PushToast(ToastNotice{Title: "已重新连接到服务器", Type: "success"})
		} else {
			s.AppendActivity(sess, "server", "已连接到 "+p.Server.Name)
		}
		hostMode := strings.ToLower(strings.TrimSpace(p.Server.HostMessageMode))
		hostMsg := strings.TrimSpace(p.Server.HostMessage)
		sameHostMsg := p.Reconnected && sess.LastHostMessageMode == hostMode && sess.LastHostMessage == hostMsg
		sess.LastHostMessageMode = hostMode
		sess.LastHostMessage = hostMsg
		modalOpened := false
		switch hostMode {
		case "log":
			if hostMsg != "" && !sameHostMsg {
				s.AppendActivity(sess, "server", "服务器公告："+summarizeHostMessage(hostMsg))
			}
		case "modal":
			if hostMsg != "" && !sameHostMsg {
				deferPrivKey := p.Server.AskForPrivilegekey && !sess.PrivilegeKeyPrompted
				if deferPrivKey {
					sess.PrivilegeKeyPrompted = true
				}
				s.OpenHostMessageModal(p.SessionID, p.Server.Name, p.Server.HostMessage, false, deferPrivKey)
				modalOpened = true
			}
		}
		if !modalOpened && p.Server.AskForPrivilegekey && !sess.PrivilegeKeyPrompted {
			sess.PrivilegeKeyPrompted = true
			s.OpenPrivilegeKeyModal(p.SessionID, true)
		}
		s.SyncHostMedia(sess)
		s.RefreshVoiceStatus()
		s.RefreshDevices()
		s.startStatsPolling(p.SessionID)
		s.notifyTrayDirty()

	case service.EventReconnecting:
		p, ok := ev.Payload.(service.ReconnectingEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		s.resetSessionOperations(p.SessionID, true)
		sess.State = service.ConnectionStateReconnecting
		sess.ReconnectAttempt = p.Attempt
		sess.ReconnectDelayMs = p.DelayMs
		sec := max(1, int((p.DelayMs+500)/1000))
		sess.StatusBanner = fmt.Sprintf("连接已断开，正在第 %d 次尝试重连（%d 秒后）…", p.Attempt, sec)
		s.AppendActivity(sess, "warn", sess.StatusBanner)
		s.notifyTrayDirty()

	case service.EventDisconnected:
		p, ok := ev.Payload.(service.DisconnectedEvent)
		if !ok {
			return
		}
		if s.IsSessionClosed(p.SessionID) {
			if p.Voluntary {
				s.PlayCue(sounds.CueDisconnected)
			}
			s.stopStatsPolling()
			s.notifyTrayDirty()
			return
		}
		sess, exists := s.Sessions[p.SessionID]
		if !exists {
			if !p.WillReconnect {
				if p.Voluntary {
					s.PlayCue(sounds.CueDisconnected)
				}
				s.stopStatsPolling()
				s.notifyTrayDirty()
				return
			}
			sess = s.SessionByID(p.SessionID)
		}
		if p.WillReconnect {
			s.resetSessionOperations(p.SessionID, true)
			sess.State = service.ConnectionStateReconnecting
			sess.StatusBanner = "连接意外中断，正在准备自动重连…"
			s.AppendActivity(sess, "warn", "连接中断，正在自动重连")
			s.PlayCue(sounds.CueConnectionLost)
		} else {
			keepActive := s.retainActiveOnDisconnectID == p.SessionID
			if keepActive {
				s.retainActiveOnDisconnectID = ""
			}
			s.markSessionDisconnected(p.SessionID)
			s.stopStatsPolling()
			if s.ActiveSessionID == p.SessionID && !keepActive {
				s.ActiveSessionID = ""
			}
			if p.HostMessageQuit {
				s.PlayCue(sounds.CueDisconnected)
				s.OpenHostMessageModal(p.SessionID, p.ServerName, p.ReasonMessage, true, false)
			} else if p.Voluntary {
				s.PlayCue(sounds.CueDisconnected)
			} else {
				if p.Reason == "KickServer" || p.Reason == "KickServerBan" {
					s.PlayCue(sounds.CueSelfKickedServer)
				} else {
					s.PlayCue(sounds.CueConnectionLost)
				}
				reason := p.ReasonMessage
				if reason == "" {
					reason = "与服务器的连接已断开"
				}
				s.PushToast(ToastNotice{Title: "已断开连接", Description: reason, Type: "warning"})
			}
		}
		s.notifyTrayDirty()

	case service.EventChannelTreeSnapshot:
		p, ok := ev.Payload.(service.ChannelTreeSnapshotEvent)
		if !ok || s.IsSessionClosed(p.Snapshot.SessionID) {
			return
		}
		sess := s.SessionByID(p.Snapshot.SessionID)
		if p.Snapshot.SessionID != "" {
			s.ActiveSessionID = p.Snapshot.SessionID
		}
		s.applySessionSnapshot(sess, p.Snapshot)

	case service.EventServerUpdated:
		p, ok := ev.Payload.(service.ServerUpdatedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.Server = p.Server
		sess.Revision = max(sess.Revision, p.Revision)
		if p.Edited {
			s.AppendActivity(sess, "server", "服务器信息已更新")
		}
		s.SyncHostMedia(sess)
		s.notifyTrayDirty()

	case service.EventServerGroupsUpdated:
		p, ok := ev.Payload.(service.ServerGroupsUpdatedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.ServerGroups = make(map[uint64]service.ServerGroupDTO, len(p.Groups))
		for _, g := range p.Groups {
			sess.ServerGroups[g.ID] = g
		}

	case service.EventChannelGroupsUpdated:
		p, ok := ev.Payload.(service.ChannelGroupsUpdatedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.ChannelGroups = make(map[uint64]service.ChannelGroupDTO, len(p.Groups))
		for _, g := range p.Groups {
			sess.ChannelGroups[g.ID] = g
		}

	case service.EventChannelAdded:
		p, ok := ev.Payload.(service.ChannelAddedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.ChannelsByID[p.Channel.ID] = p.Channel
		sess.ensureOutlineSets()
		sess.TreeOutline.Add(fmt.Sprintf("ch:%d", p.Channel.ID))
		if !p.FromInitialList {
			s.AppendActivity(sess, "channel", fmt.Sprintf("新建频道「%s」", p.Channel.Name))
		}

	case service.EventChannelUpdated:
		p, ok := ev.Payload.(service.ChannelUpdatedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.ChannelsByID[p.Channel.ID] = p.Channel

	case service.EventChannelMoved:
		p, ok := ev.Payload.(service.ChannelMovedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.ChannelsByID[p.Channel.ID] = p.Channel
		s.AppendActivity(sess, "channel", fmt.Sprintf("频道「%s」位置已调整", p.Channel.Name))

	case service.EventChannelRemoved:
		p, ok := ev.Payload.(service.ChannelRemovedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		name := fmt.Sprintf("#%d", p.ChannelID)
		if p.Channel != nil && p.Channel.Name != "" {
			name = p.Channel.Name
		}
		delete(sess.ChannelsByID, p.ChannelID)
		s.AppendActivity(sess, "channel", fmt.Sprintf("频道「%s」已被移除", name))

	case service.EventClientEntered:
		p, ok := ev.Payload.(service.ClientEnteredEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.Revision = max(sess.Revision, ev.Revision)
		sess.updateClient(p.Client)
		if p.Client.ID != sess.OwnClientID {
			if p.Reason != "Subscription" && !sess.ReadyAt.IsZero() && time.Since(sess.ReadyAt) > 1500*time.Millisecond && p.Client.ChannelID == sess.OwnChannelID {
				s.PlayCue(sounds.CueUserConnectedCurrentChannel)
			}
			chName := p.ChannelName
			if chName == "" {
				if ch, exists := sess.ChannelsByID[p.Client.ChannelID]; exists {
					chName = ch.Name
				}
			}
			if chName != "" {
				s.AppendActivity(sess, "join", fmt.Sprintf("%s 进入了「%s」", p.Client.Name, chName))
			} else {
				s.AppendActivity(sess, "join", fmt.Sprintf("%s 加入了服务器", p.Client.Name))
			}
		}

	case service.EventClientLeft:
		p, ok := ev.Payload.(service.ClientLeftEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		prev, hadPrev := sess.ClientsByID[p.ClientID]
		name := fmt.Sprintf("成员 %d", p.ClientID)
		if p.Client != nil && p.Client.Name != "" {
			name = p.Client.Name
		} else if hadPrev && prev.Name != "" {
			name = prev.Name
		}
		wasInMyChannel := (hadPrev && prev.ChannelID == sess.OwnChannelID) || (p.Client != nil && p.Client.ChannelID == sess.OwnChannelID)
		sess.Revision = max(sess.Revision, ev.Revision)
		delete(sess.ClientsByID, p.ClientID)
		delete(sess.Talkers, p.ClientID)
		delete(sess.Composing, p.ClientID)
		if sess.MobileMoveClientID == p.ClientID {
			sess.ClearClientDrag()
		}
		if p.ClientID != sess.OwnClientID && p.Reason != "Subscription" && wasInMyChannel && sess.OwnChannelID != 0 {
			if p.Reason == "LostConnection" {
				s.PlayCue(sounds.CueUserLostCurrentChannel)
			} else {
				s.PlayCue(sounds.CueUserDisconnectedCurrentChannel)
			}
		}
		if p.ReasonMessage != "" {
			s.AppendActivity(sess, "leave", fmt.Sprintf("%s 离开了（%s）", name, p.ReasonMessage))
		} else {
			s.AppendActivity(sess, "leave", fmt.Sprintf("%s 离开了服务器", name))
		}

	case service.EventClientMoved:
		p, ok := ev.Payload.(service.ClientMovedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.Revision = max(sess.Revision, ev.Revision)
		sess.updateClient(p.Client)
		if p.Client.ID == sess.OwnClientID {
			if p.FromChannelID != p.ToChannelID {
				switch p.Reason {
				case "KickChannel":
					s.PlayCue(sounds.CueSelfKickedChannel)
				case "Moved":
					s.PlayCue(sounds.CueSelfMoved)
				default:
					s.PlayCue(sounds.CueSelfSwitchedChannel)
				}
			}
			sess.OwnChannelID = p.ToChannelID
			s.RefreshVoiceStatus()
		} else if p.Reason != "Subscription" && p.FromChannelID != p.ToChannelID {
			if p.ToChannelID == sess.OwnChannelID {
				if p.Reason == "Moved" {
					s.PlayCue(sounds.CueUserMovedToChannel)
				} else {
					s.PlayCue(sounds.CueUserJoinedChannel)
				}
			} else if p.FromChannelID == sess.OwnChannelID {
				if p.Reason == "Moved" {
					s.PlayCue(sounds.CueUserMovedFromChannel)
				} else {
					s.PlayCue(sounds.CueUserLeftChannel)
				}
			}
		}
		toName := p.ToChannelName
		if toName == "" {
			if ch, exists := sess.ChannelsByID[p.ToChannelID]; exists {
				toName = ch.Name
			}
		}
		if toName != "" {
			s.AppendActivity(sess, "move", fmt.Sprintf("%s 切换到了「%s」", p.Client.Name, toName))
		}

	case service.EventClientUpdated:
		p, ok := ev.Payload.(service.ClientUpdatedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		prev, hadPrev := sess.ClientsByID[p.Client.ID]
		sess.Revision = max(sess.Revision, ev.Revision)
		sess.updateClient(p.Client)
		if hadPrev && prev.Name != "" && p.Client.Name != "" && prev.Name != p.Client.Name {
			s.AppendActivity(sess, "move", fmt.Sprintf("%s 改名为 %s", prev.Name, p.Client.Name))
		}
		if p.Client.ID == sess.OwnClientID {
			if hadPrev {
				if !prev.TalkPowerGranted && p.Client.TalkPowerGranted {
					s.PlayCue(sounds.CueTalkPowerGranted)
				} else if prev.TalkPowerGranted && !p.Client.TalkPowerGranted {
					s.PlayCue(sounds.CueTalkPowerRevoked)
				}
			}
			ownCh, hasOwnCh := s.OwnChannel()
			keepLocalMute := s.VLAN.Status.Enabled || s.VLAN.Status.InputMuteLocalOnly ||
				(hasOwnCh && s.VLAN.Config.AcceptedRisk && s.VLAN.Config.AutoEnableOnVLANChannel &&
					strings.HasSuffix(strings.ToLower(strings.TrimSpace(ownCh.Name)), "_vlan"))
			if !keepLocalMute || p.Client.InputMuted {
				s.Voice.InputMuted = p.Client.InputMuted
			}
			if !keepLocalMute || p.Client.OutputMuted {
				s.Voice.OutputMuted = p.Client.OutputMuted
			}
			s.notifyTrayDirty()
		}

	case service.EventTextMessage:
		p, ok := ev.Payload.(service.TextMessageEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		isSelf := p.InvokerID == sess.OwnClientID
		var tab *ChatTab
		switch p.TargetMode {
		case service.ChatTargetServer:
			tab = findTabByID(sess, "server")
		case service.ChatTargetClient:
			peerID := p.InvokerID
			peerUID := p.InvokerUID
			peerName := p.InvokerName
			if isSelf && p.TargetClientID != nil {
				peerID = *p.TargetClientID
				if peer, exists := sess.ClientsByID[peerID]; exists {
					peerUID = peer.UID
					peerName = peer.Name
				}
			}
			tab = sess.EnsurePMTab(peerID, peerUID, peerName)
		default:
			tab = findTabByID(sess, "channel")
		}
		s.AppendMessage(sess, tab, ChatMessage{
			At:         ev.At.Local(),
			SenderID:   p.InvokerID,
			SenderName: p.InvokerName,
			SenderUID:  p.InvokerUID,
			Text:       p.Message,
			IsSelf:     isSelf,
			TargetMode: p.TargetMode,
		})
		if isSelf {
			s.PlayCue(sounds.CueChatOutbound)
		} else {
			s.PlayCue(sounds.CueChatInbound)
			delete(sess.Composing, p.InvokerID)
			if p.TargetMode == service.ChatTargetClient && s.Prefs.NotifyPrivateMessage && (!s.WindowVisible || !s.WindowActive) && s.NotifyDesktop != nil {
				s.NotifyDesktop("来自 "+p.InvokerName+" 的私聊", p.Message)
			}
		}

	case service.EventPoke:
		p, ok := ev.Payload.(service.PokeEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		tab := findTabByID(sess, "channel")
		text := p.Message
		if text == "" {
			text = "戳了你一下"
		}
		s.AppendMessage(sess, tab, ChatMessage{
			At:         ev.At.Local(),
			SenderID:   p.InvokerID,
			SenderName: p.InvokerName,
			SenderUID:  p.InvokerUID,
			Text:       text,
			IsPoke:     true,
			TargetMode: service.ChatTargetChannel,
		})
		invokerID := p.InvokerID
		invokerName := p.InvokerName
		s.PlayCue(sounds.CuePoke)
		s.PushToast(ToastNotice{
			Title:       fmt.Sprintf("%s 戳了你一下", p.InvokerName),
			Description: p.Message,
			Type:        "warning",
			ActionLabel: "回戳",
			OnAction: func() {
				s.SendPoke(invokerID, invokerName, "回戳一下")
			},
		})
		if s.Prefs.NotifyPoke && (!s.WindowVisible || !s.WindowActive) && s.NotifyDesktop != nil {
			s.NotifyDesktop(fmt.Sprintf("%s 戳了你一下", p.InvokerName), p.Message)
		}

	case service.EventChatComposing:
		p, ok := ev.Payload.(service.ChatComposingEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		sess.Composing[p.ClientID] = time.Now()

	case service.EventChatClosed:
		p, ok := ev.Payload.(service.ChatClosedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		delete(sess.Composing, p.ClientID)

	case service.EventClientTalkingChanged:
		p, ok := ev.Payload.(service.ClientTalkingChangedEvent)
		if !ok || s.IsSessionClosed(p.SessionID) {
			return
		}
		sess := s.SessionByID(p.SessionID)
		if ev.Revision != 0 && ev.Revision < sess.Revision {
			return
		}
		sess.Revision = max(sess.Revision, ev.Revision)
		prevTalk := sess.Talkers[p.ClientID]
		if cl, exists := sess.ClientsByID[p.ClientID]; exists {
			cl.IsTalking, cl.IsWhispering = p.Talking, p.Whispering
			sess.updateClient(cl)
		} else {
			sess.setTalker(p.ClientID, p.Talking, p.Whispering)
		}
		talk := sess.Talkers[p.ClientID]
		if p.ClientID != sess.OwnClientID && talk.Whispering && !prevTalk.Whispering {
			s.PlayCue(sounds.CueWhisperNotify)
		}
		if p.ClientID == sess.OwnClientID && p.SessionID == s.ActiveSessionID {
			s.Voice.Talking = talk.Talking
			s.Voice.Whispering = talk.Whispering
			s.notifyTrayDirty()
		}

	case service.EventVoiceDevice:
		p, ok := ev.Payload.(service.VoiceDeviceEvent)
		if !ok {
			return
		}
		if p.ErrorCode == service.ErrCodeMicrophonePermission {
			s.PushErrorToast(&service.Error{Code: p.ErrorCode, Message: p.Error})
		} else if p.Error != "" {
			s.PushToast(ToastNotice{
				Title:       "音频设备已切换",
				Description: "正在自动恢复默认音频设备",
				Type:        "warning",
			})
		} else if p.Device.Name != "" && runtime.GOOS != "android" {
			kindLabel := "麦克风"
			if p.Kind == service.AudioDeviceKindPlayback {
				kindLabel = "扬声器与耳机"
			}
			s.PushToast(ToastNotice{
				Title:       fmt.Sprintf("%s已切换", kindLabel),
				Description: p.Device.Name,
				Type:        "info",
			})
		}
		s.RefreshDevices()
		s.RefreshVoiceStatus()

	case service.EventIdentityMiningProgress:
		p, ok := ev.Payload.(service.IdentityMiningProgressEvent)
		if !ok {
			return
		}
		if s.Mining.Active && s.Mining.IdentityID == p.IdentityID {
			s.Mining.CurrentLevel = p.CurrentLevel
			s.Mining.TargetLevel = p.TargetLevel
			s.Mining.Attempts = p.Attempts
			s.Mining.ElapsedMs = p.ElapsedMs
			if p.Improved {
				for i := range s.Identities {
					if s.Identities[i].ID == p.IdentityID {
						s.Identities[i].SecurityLevel = p.CurrentLevel
						s.Identities[i].KeyOffset = p.KeyOffset
					}
				}
			}
		}

	case service.EventUpdateProgress:
		p, ok := ev.Payload.(service.UpdateProgressEvent)
		if !ok {
			return
		}
		if s.Update.Phase == UpdatePhaseDownloading || s.Update.Phase == UpdatePhaseVerifying {
			s.Update.DownloadedBytes = p.DownloadedBytes
			s.Update.TotalBytes = p.TotalBytes
			s.Update.Percent = p.Percent
			switch p.Stage {
			case UpdatePhaseDownloading, UpdatePhaseVerifying:
				s.Update.Phase = p.Stage
			}
		}

	case service.EventBluetoothAudioStateChanged:
		p, ok := ev.Payload.(service.BluetoothAudioStateChangedEvent)
		if !ok {
			return
		}
		s.ApplyBluetoothAudioEvent(p)

	case service.EventVLANStateChanged:
		p, ok := ev.Payload.(service.VLANStateChangedEvent)
		if !ok {
			return
		}
		s.ApplyVLANEvent(p)

	case service.EventScreenShareStateChanged:
		p, ok := ev.Payload.(service.ScreenShareStateChangedEvent)
		if !ok {
			return
		}
		s.ApplyScreenShareEvent(p)
	}
}

func findTabByID(sess *SessionState, id string) *ChatTab {
	for _, t := range sess.ChatTabs {
		if t.ID == id {
			return t
		}
	}
	return nil
}
