package client

import (
	"sync"
	"time"

	"ts3client/book"
	"ts3client/protocol"
	"ts3client/voice/audio"
	"ts3client/voice/pipeline"
)

// Event is implemented by all strongly-typed events emitted by Client.
type Event interface {
	EventType() string
	Timestamp() time.Time
}

// BaseEvent embeds the UTC event timestamp shared by all events.
type BaseEvent struct {
	At time.Time `json:"at"`
}

func (e BaseEvent) Timestamp() time.Time { return e.At }

func nowBase() BaseEvent { return BaseEvent{At: time.Now().UTC()} }

// StateChangedEvent is emitted whenever the client's ConnectionState transitions.
type StateChangedEvent struct {
	BaseEvent
	OldState ConnectionState `json:"oldState"`
	NewState ConnectionState `json:"newState"`
	Err      error           `json:"-"`
}

func (StateChangedEvent) EventType() string { return "state_changed" }

// ReadyEvent is emitted once initserver, initial channellist, and optional auto-subscribe finish.
type ReadyEvent struct {
	BaseEvent
	OwnClientID protocol.ClientId `json:"ownClientId"`
	Server      book.Server       `json:"server"`
	Reconnected bool              `json:"reconnected"`
}

func (ReadyEvent) EventType() string { return "ready" }

// ServerUpdatedEvent is emitted on notifyserveredited, notifyserverupdated, or notifyserverconnectioninfo.
type ServerUpdatedEvent struct {
	BaseEvent
	Server      book.Server        `json:"server"`
	Edited      bool               `json:"edited"`
	InvokerID   *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName *string            `json:"invokerName,omitempty"`
}

func (ServerUpdatedEvent) EventType() string { return "server_updated" }

// ServerGroupsUpdatedEvent is emitted when notifyservergrouplist refreshes server groups.
type ServerGroupsUpdatedEvent struct {
	BaseEvent
	Groups []*book.ServerGroup `json:"groups"`
}

func (ServerGroupsUpdatedEvent) EventType() string { return "server_groups_updated" }

// ChannelGroupsUpdatedEvent is emitted when notifychannelgrouplist refreshes channel groups.
type ChannelGroupsUpdatedEvent struct {
	BaseEvent
	Groups []*book.ChannelGroup `json:"groups"`
}

func (ChannelGroupsUpdatedEvent) EventType() string { return "channel_groups_updated" }

// ChannelAddedEvent is emitted for channellist entries and notifychannelcreated.
type ChannelAddedEvent struct {
	BaseEvent
	Channel         *book.Channel      `json:"channel"`
	FromInitialList bool               `json:"fromInitialList"`
	InvokerID       *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName     *string            `json:"invokerName,omitempty"`
}

func (ChannelAddedEvent) EventType() string { return "channel_added" }

// ChannelUpdatedEvent is emitted on notifychanneledited (normal/low), notifychanneldescriptionchanged, or perm hints.
type ChannelUpdatedEvent struct {
	BaseEvent
	Channel            *book.Channel      `json:"channel"`
	Reason             protocol.Reason    `json:"reason"`
	InvokerID          *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName        *string            `json:"invokerName,omitempty"`
	DescriptionChanged bool               `json:"descriptionChanged"`
}

func (ChannelUpdatedEvent) EventType() string { return "channel_updated" }

// ChannelMovedEvent is emitted on notifychannelmoved.
type ChannelMovedEvent struct {
	BaseEvent
	Channel     *book.Channel      `json:"channel"`
	OldParent   protocol.ChannelId `json:"oldParent"`
	NewParent   protocol.ChannelId `json:"newParent"`
	OldOrder    protocol.ChannelId `json:"oldOrder"`
	NewOrder    protocol.ChannelId `json:"newOrder"`
	InvokerID   protocol.ClientId  `json:"invokerId"`
	InvokerName string             `json:"invokerName"`
}

func (ChannelMovedEvent) EventType() string { return "channel_moved" }

// ChannelRemovedEvent is emitted on notifychanneldeleted with a pre-deletion Channel snapshot.
type ChannelRemovedEvent struct {
	BaseEvent
	ChannelID   protocol.ChannelId `json:"channelId"`
	Channel     *book.Channel      `json:"channel,omitempty"`
	InvokerID   protocol.ClientId  `json:"invokerId"`
	InvokerName string             `json:"invokerName"`
}

func (ChannelRemovedEvent) EventType() string { return "channel_removed" }

// ChannelSubscriptionChangedEvent is emitted on notifychannelsubscribed / notifychannelunsubscribed.
type ChannelSubscriptionChangedEvent struct {
	BaseEvent
	ChannelID  protocol.ChannelId `json:"channelId"`
	Subscribed bool               `json:"subscribed"`
}

func (ChannelSubscriptionChangedEvent) EventType() string { return "channel_subscription_changed" }

// ClientEnteredEvent is emitted on notifycliententerview.
type ClientEnteredEvent struct {
	BaseEvent
	Client      *book.Client       `json:"client"`
	Reason      protocol.Reason    `json:"reason"`
	InvokerID   *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName *string            `json:"invokerName,omitempty"`
}

func (ClientEnteredEvent) EventType() string { return "client_entered" }

// ClientLeftEvent is emitted on notifyclientleftview with a pre-removal Client snapshot.
type ClientLeftEvent struct {
	BaseEvent
	ClientID      protocol.ClientId  `json:"clientId"`
	Client        *book.Client       `json:"client,omitempty"`
	Reason        protocol.Reason    `json:"reason"`
	ReasonMessage string             `json:"reasonMessage,omitempty"`
	InvokerID     *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName   *string            `json:"invokerName,omitempty"`
	BanTime       *time.Duration     `json:"banTime,omitempty"`
}

func (ClientLeftEvent) EventType() string { return "client_left" }

// ClientMovedEvent is emitted on notifyclientmoved.
type ClientMovedEvent struct {
	BaseEvent
	Client        *book.Client       `json:"client"`
	FromChannel   protocol.ChannelId `json:"fromChannel"`
	ToChannel     protocol.ChannelId `json:"toChannel"`
	Reason        protocol.Reason    `json:"reason"`
	ReasonMessage string             `json:"reasonMessage,omitempty"`
	InvokerID     *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName   *string            `json:"invokerName,omitempty"`
}

func (ClientMovedEvent) EventType() string { return "client_moved" }

// ClientUpdatedEvent is emitted when a visible client's attributes, groups, or connection info change.
type ClientUpdatedEvent struct {
	BaseEvent
	Client      *book.Client       `json:"client"`
	InvokerID   *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName *string            `json:"invokerName,omitempty"`
}

func (ClientUpdatedEvent) EventType() string { return "client_updated" }

// TextMessageEvent is emitted on notifytextmessage (private, channel, or server chat).
type TextMessageEvent struct {
	BaseEvent
	TargetMode     protocol.TextMessageTargetMode `json:"targetMode"`
	TargetClientID *protocol.ClientId             `json:"targetClientId,omitempty"`
	Message        string                         `json:"message"`
	InvokerID      protocol.ClientId              `json:"invokerId"`
	InvokerName    string                         `json:"invokerName"`
	InvokerUID     *protocol.Uid                  `json:"invokerUid,omitempty"`
}

func (TextMessageEvent) EventType() string { return "text_message" }

// PokeEvent is emitted on notifyclientpoke (received over CommandLow).
type PokeEvent struct {
	BaseEvent
	InvokerID   protocol.ClientId `json:"invokerId"`
	InvokerName string            `json:"invokerName"`
	InvokerUID  *protocol.Uid     `json:"invokerUid,omitempty"`
	Message     string            `json:"message"`
}

func (PokeEvent) EventType() string { return "poke" }

// ChatComposingEvent is emitted on notifyclientchatcomposing.
type ChatComposingEvent struct {
	BaseEvent
	ClientID  protocol.ClientId `json:"clientId"`
	ClientUID protocol.Uid      `json:"clientUid"`
}

func (ChatComposingEvent) EventType() string { return "chat_composing" }

// ChatClosedEvent is emitted on notifyclientchatclosed.
type ChatClosedEvent struct {
	BaseEvent
	ClientID  protocol.ClientId `json:"clientId"`
	ClientUID protocol.Uid      `json:"clientUid"`
}

func (ChatClosedEvent) EventType() string { return "chat_closed" }

// PluginCommandEvent is emitted on notifyplugincmd.
// Callers using this for control-plane protocols must validate InvokerID/InvokerUID
// against current channel membership and guard against nil pointer fields.
type PluginCommandEvent struct {
	BaseEvent
	Name        string             `json:"name"`
	Data        string             `json:"data"`
	InvokerID   *protocol.ClientId `json:"invokerId,omitempty"`
	InvokerName *string            `json:"invokerName,omitempty"`
	InvokerUID  *protocol.Uid      `json:"invokerUid,omitempty"`
}

func (PluginCommandEvent) EventType() string { return "plugin_command" }

// DisconnectedEvent is emitted when the connection ends (voluntary, kicked/banned, or network error).
type DisconnectedEvent struct {
	BaseEvent
	Reason          protocol.Reason `json:"reason"`
	ReasonMessage   string          `json:"reasonMessage,omitempty"`
	InvokerName     string          `json:"invokerName,omitempty"`
	ServerName      string          `json:"serverName,omitempty"`
	HostMessageQuit bool            `json:"hostMessageQuit,omitempty"`
	BanTime         *time.Duration  `json:"banTime,omitempty"`
	Err             error           `json:"-"`
	Voluntary       bool            `json:"voluntary"`
	WillReconnect   bool            `json:"willReconnect"`
}

func (DisconnectedEvent) EventType() string { return "disconnected" }

// ReconnectingEvent is emitted before each automatic reconnect backoff attempt.
type ReconnectingEvent struct {
	BaseEvent
	Attempt int           `json:"attempt"`
	Delay   time.Duration `json:"delay"`
	Err     error         `json:"-"`
}

func (ReconnectingEvent) EventType() string { return "reconnecting" }

// ClientTalkingChangedEvent is emitted whenever a client starts or stops talking/whispering.
type ClientTalkingChangedEvent struct {
	BaseEvent
	ClientID   protocol.ClientId `json:"clientId"`
	Talking    bool              `json:"talking"`
	Whispering bool              `json:"whispering"`
}

func (ClientTalkingChangedEvent) EventType() string { return "client_talking_changed" }

// AudioLevelEvent carries throttled TX microphone RMS/Peak dBFS levels for UI meters.
type AudioLevelEvent struct {
	BaseEvent
	Level pipeline.AudioLevel `json:"level"`
}

func (AudioLevelEvent) EventType() string { return "audio_level" }

// VoiceDeviceEvent is emitted when an audio capture or playback device is opened, switched, or lost.
type VoiceDeviceEvent struct {
	BaseEvent
	Kind   audio.DeviceKind `json:"kind"`
	Device audio.DeviceInfo `json:"device"`
	Err    error            `json:"-"`
}

func (VoiceDeviceEvent) EventType() string { return "voice_device" }

// --- Non-blocking multi-subscriber event bus ---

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

// publish delivers ev to every subscriber without blocking. If a slow subscriber's buffer
// is full, the oldest queued event is evicted to keep the stream fresh and never stall readLoop.
func (b *eventBus) publish(ev Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.closed {
		return
	}
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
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
