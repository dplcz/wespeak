package service

import (
	"sync"
	"time"
)

// Stable event name constants ready for 1-to-1 mapping to egoist/mygo mygo.NewEvent[T](name).
const (
	EventConnectionStateChanged     = "ts3:connection:state_changed"
	EventReady                      = "ts3:connection:ready"
	EventDisconnected               = "ts3:connection:disconnected"
	EventReconnecting               = "ts3:connection:reconnecting"
	EventServerUpdated              = "ts3:server:updated"
	EventServerGroupsUpdated        = "ts3:server:groups_updated"
	EventChannelGroupsUpdated       = "ts3:channel:groups_updated"
	EventChannelTreeSnapshot        = "ts3:channel:tree_snapshot"
	EventChannelAdded               = "ts3:channel:added"
	EventChannelUpdated             = "ts3:channel:updated"
	EventChannelMoved               = "ts3:channel:moved"
	EventChannelRemoved             = "ts3:channel:removed"
	EventChannelSubscriptionChanged = "ts3:channel:subscription_changed"
	EventClientEntered              = "ts3:client:entered"
	EventClientLeft                 = "ts3:client:left"
	EventClientMoved                = "ts3:client:moved"
	EventClientUpdated              = "ts3:client:updated"
	EventTextMessage                = "ts3:chat:text_message"
	EventPoke                       = "ts3:chat:poke"
	EventChatComposing              = "ts3:chat:composing"
	EventChatClosed                 = "ts3:chat:closed"
	EventClientTalkingChanged       = "ts3:voice:talking_changed"
	EventAudioLevel                 = "ts3:voice:audio_level"
	EventVoiceDevice                = "ts3:voice:device"
	EventBluetoothAudioStateChanged = "ts3:bluetooth_audio:state_changed"
	EventVLANStateChanged           = "ts3:vlan:state_changed"
	EventScreenShareStateChanged    = "ts3:screen:state_changed"
	EventIdentityMiningProgress     = "ts3:identity:mining_progress"
	EventUpdateProgress             = "ts3:update:progress"
)

// Event is the unified event envelope delivered to subscribers of App.
// Every Payload is a concrete JSON-serializable struct matching Name.
type Event struct {
	Name      string    `json:"name"`
	SessionID string    `json:"sessionId,omitempty"`
	Revision  uint64    `json:"revision,omitempty"`
	At        time.Time `json:"at"`
	Payload   any       `json:"payload"`
}

// --- Concrete JSON-serializable Event Payloads (1-to-1 for mygo.NewEvent[T]) ---

type ConnectionStateChangedEvent struct {
	SessionID string `json:"sessionId,omitempty"`
	OldState  string `json:"oldState"`
	NewState  string `json:"newState"`
	Error     string `json:"error,omitempty"`
}

type ReadyEvent struct {
	SessionID    string           `json:"sessionId"`
	Address      string           `json:"address,omitempty"`
	BookmarkID   string           `json:"bookmarkId,omitempty"`
	BookmarkName string           `json:"bookmarkName,omitempty"`
	OwnClientID  uint16           `json:"ownClientId"`
	Server       ServerSummaryDTO `json:"server"`
	Reconnected  bool             `json:"reconnected"`
}

type DisconnectedEvent struct {
	SessionID       string `json:"sessionId"`
	Reason          string `json:"reason"`
	ReasonMessage   string `json:"reasonMessage,omitempty"`
	InvokerName     string `json:"invokerName,omitempty"`
	ServerName      string `json:"serverName,omitempty"`
	HostMessageQuit bool   `json:"hostMessageQuit,omitempty"`
	BanTimeSec      *int64 `json:"banTimeSec,omitempty"`
	Error           string `json:"error,omitempty"`
	Voluntary       bool   `json:"voluntary"`
	WillReconnect   bool   `json:"willReconnect"`
}

type ReconnectingEvent struct {
	SessionID string `json:"sessionId"`
	Attempt   int    `json:"attempt"`
	DelayMs   int64  `json:"delayMs"`
	Error     string `json:"error,omitempty"`
}

type ServerUpdatedEvent struct {
	SessionID   string           `json:"sessionId"`
	Revision    uint64           `json:"revision"`
	Server      ServerSummaryDTO `json:"server"`
	Edited      bool             `json:"edited"`
	InvokerID   *uint16          `json:"invokerId,omitempty"`
	InvokerName *string          `json:"invokerName,omitempty"`
}

type ServerGroupsUpdatedEvent struct {
	SessionID string           `json:"sessionId"`
	Revision  uint64           `json:"revision"`
	Groups    []ServerGroupDTO `json:"groups"`
}

type ChannelGroupsUpdatedEvent struct {
	SessionID string            `json:"sessionId"`
	Revision  uint64            `json:"revision"`
	Groups    []ChannelGroupDTO `json:"groups"`
}

type ChannelTreeSnapshotEvent struct {
	Snapshot ChannelTreeSnapshotDTO `json:"snapshot"`
}

type ChannelAddedEvent struct {
	SessionID       string     `json:"sessionId"`
	Revision        uint64     `json:"revision"`
	Channel         ChannelDTO `json:"channel"`
	FromInitialList bool       `json:"fromInitialList"`
	InvokerID       *uint16    `json:"invokerId,omitempty"`
	InvokerName     *string    `json:"invokerName,omitempty"`
}

type ChannelUpdatedEvent struct {
	SessionID          string     `json:"sessionId"`
	Revision           uint64     `json:"revision"`
	Channel            ChannelDTO `json:"channel"`
	Reason             string     `json:"reason,omitempty"`
	InvokerID          *uint16    `json:"invokerId,omitempty"`
	InvokerName        *string    `json:"invokerName,omitempty"`
	DescriptionChanged bool       `json:"descriptionChanged"`
}

type ChannelMovedEvent struct {
	SessionID   string     `json:"sessionId"`
	Revision    uint64     `json:"revision"`
	Channel     ChannelDTO `json:"channel"`
	OldParentID uint64     `json:"oldParentId"`
	NewParentID uint64     `json:"newParentId"`
	OldOrder    uint64     `json:"oldOrder"`
	NewOrder    uint64     `json:"newOrder"`
	InvokerID   uint16     `json:"invokerId"`
	InvokerName string     `json:"invokerName,omitempty"`
}

type ChannelRemovedEvent struct {
	SessionID   string      `json:"sessionId"`
	Revision    uint64      `json:"revision"`
	ChannelID   uint64      `json:"channelId"`
	Channel     *ChannelDTO `json:"channel,omitempty"`
	InvokerID   uint16      `json:"invokerId"`
	InvokerName string      `json:"invokerName,omitempty"`
}

type ChannelSubscriptionChangedEvent struct {
	SessionID  string `json:"sessionId"`
	Revision   uint64 `json:"revision"`
	ChannelID  uint64 `json:"channelId"`
	Subscribed bool   `json:"subscribed"`
}

type ClientEnteredEvent struct {
	SessionID   string    `json:"sessionId"`
	Revision    uint64    `json:"revision"`
	Client      ClientDTO `json:"client"`
	ChannelName string    `json:"channelName,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	InvokerID   *uint16   `json:"invokerId,omitempty"`
	InvokerName *string   `json:"invokerName,omitempty"`
}

type ClientLeftEvent struct {
	SessionID     string     `json:"sessionId"`
	Revision      uint64     `json:"revision"`
	ClientID      uint16     `json:"clientId"`
	Client        *ClientDTO `json:"client,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	ReasonMessage string     `json:"reasonMessage,omitempty"`
	InvokerID     *uint16    `json:"invokerId,omitempty"`
	InvokerName   *string    `json:"invokerName,omitempty"`
	BanTimeSec    *int64     `json:"banTimeSec,omitempty"`
}

type ClientMovedEvent struct {
	SessionID       string    `json:"sessionId"`
	Revision        uint64    `json:"revision"`
	Client          ClientDTO `json:"client"`
	FromChannelID   uint64    `json:"fromChannelId"`
	FromChannelName string    `json:"fromChannelName,omitempty"`
	ToChannelID     uint64    `json:"toChannelId"`
	ToChannelName   string    `json:"toChannelName,omitempty"`
	Reason          string    `json:"reason,omitempty"`
	ReasonMessage   string    `json:"reasonMessage,omitempty"`
	InvokerID       *uint16   `json:"invokerId,omitempty"`
	InvokerName     *string   `json:"invokerName,omitempty"`
}

type ClientUpdatedEvent struct {
	SessionID   string    `json:"sessionId"`
	Revision    uint64    `json:"revision"`
	Client      ClientDTO `json:"client"`
	InvokerID   *uint16   `json:"invokerId,omitempty"`
	InvokerName *string   `json:"invokerName,omitempty"`
}

type TextMessageEvent struct {
	SessionID      string  `json:"sessionId"`
	TargetMode     string  `json:"targetMode"`
	TargetClientID *uint16 `json:"targetClientId,omitempty"`
	Message        string  `json:"message"`
	InvokerID      uint16  `json:"invokerId"`
	InvokerName    string  `json:"invokerName"`
	InvokerUID     string  `json:"invokerUid,omitempty"`
}

type PokeEvent struct {
	SessionID   string `json:"sessionId"`
	InvokerID   uint16 `json:"invokerId"`
	InvokerName string `json:"invokerName"`
	InvokerUID  string `json:"invokerUid,omitempty"`
	Message     string `json:"message"`
}

type ChatComposingEvent struct {
	SessionID string `json:"sessionId"`
	ClientID  uint16 `json:"clientId"`
	ClientUID string `json:"clientUid"`
}

type ChatClosedEvent struct {
	SessionID string `json:"sessionId"`
	ClientID  uint16 `json:"clientId"`
	ClientUID string `json:"clientUid"`
}

type ClientTalkingChangedEvent struct {
	SessionID   string `json:"sessionId"`
	ClientID    uint16 `json:"clientId"`
	ClientName  string `json:"clientName,omitempty"`
	Talking     bool   `json:"talking"`
	Whispering  bool   `json:"whispering"`
	ActiveCount int    `json:"activeCount"`
}

type AudioLevelEvent struct {
	SessionID string        `json:"sessionId"`
	Level     AudioLevelDTO `json:"level"`
}

type VoiceDeviceEvent struct {
	SessionID string         `json:"sessionId"`
	Kind      string         `json:"kind"`
	Device    AudioDeviceDTO `json:"device"`
	Error     string         `json:"error,omitempty"`
	ErrorCode ErrorCode      `json:"errorCode,omitempty"`
}

type BluetoothAudioStateChangedEvent struct {
	Status BluetoothAudioStatusDTO `json:"status"`
}

type VLANStateChangedEvent struct {
	Status VLANStatusResp `json:"status"`
}

type IdentityMiningProgressEvent struct {
	IdentityID   string `json:"identityId"`
	IdentityName string `json:"identityName"`
	CurrentLevel int    `json:"currentLevel"`
	TargetLevel  int    `json:"targetLevel"`
	KeyOffset    uint64 `json:"keyOffset"`
	CursorOffset uint64 `json:"cursorOffset"`
	Attempts     uint64 `json:"attempts"`
	ElapsedMs    int64  `json:"elapsedMs"`
	Improved     bool   `json:"improved"`
}

type UpdateProgressEvent struct {
	Stage           string  `json:"stage"`
	DownloadedBytes int64   `json:"downloadedBytes"`
	TotalBytes      int64   `json:"totalBytes"`
	Percent         float64 `json:"percent"`
}

// --- Non-blocking multi-subscriber event bus with volatile-event shedding ---

type eventBus struct {
	mu     sync.RWMutex
	nextID uint64
	subs   map[uint64]chan Event
	closed bool
}

func newEventBus() *eventBus {
	return &eventBus{
		subs: make(map[uint64]chan Event),
	}
}

func (b *eventBus) subscribe(bufSize int) (<-chan Event, func()) {
	if bufSize <= 0 {
		bufSize = 128
	}
	ch := make(chan Event, bufSize)

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		close(ch)
		return ch, func() {}
	}
	id := b.nextID
	b.nextID++
	b.subs[id] = ch
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if c, ok := b.subs[id]; ok {
				delete(b.subs, id)
				close(c)
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// ScreenShareStateChangedEvent notifies UI layers whenever share/watch state changes.
type ScreenShareStateChangedEvent struct {
	Status ScreenStatusResp `json:"status"`
}

func isVolatileEvent(name string) bool {
	return name == EventAudioLevel || name == EventIdentityMiningProgress || name == EventUpdateProgress
}

// publish delivers ev to every subscriber without ever blocking.
// Under backpressure, volatile events (e.g. AudioLevelEvent) are shed directly so they never
// evict critical state/chat/disconnect events; critical events evict one oldest entry if needed.
func (b *eventBus) publish(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	volatile := isVolatileEvent(ev.Name)

	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			if volatile {
				continue
			}
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- ev:
			default:
			}
		}
	}
}

func (b *eventBus) close() {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return
	}
	b.closed = true
	for id, ch := range b.subs {
		close(ch)
		delete(b.subs, id)
	}
	b.mu.Unlock()
}
