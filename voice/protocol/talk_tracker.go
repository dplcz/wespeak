package protocol

import (
	"sync"
	"time"

	tsproto "ts3client/protocol"
)

// DefaultTalkTimeout is the inactivity duration after which a talking client is marked silent
// if an explicit empty end-of-stream packet (§4.6) was lost over UDP.
const DefaultTalkTimeout = 300 * time.Millisecond

// TalkChange describes a client's transition between silent, talking, and whispering states.
type TalkChange struct {
	ClientID   tsproto.ClientId
	Talking    bool
	Whispering bool
}

type talkEntry struct {
	talking    bool
	whispering bool
	lastSeen   time.Time
}

// TalkTracker tracks active talking/whispering clients driven by incoming Voice/VoiceWhisper
// packets, explicit empty end-of-stream frames, and the 300ms inactivity timeout.
type TalkTracker struct {
	mu      sync.Mutex
	timeout time.Duration
	active  map[tsproto.ClientId]talkEntry
}

// NewTalkTracker creates a TalkTracker with the given inactivity timeout (<= 0 defaults to 300ms).
func NewTalkTracker(timeout time.Duration) *TalkTracker {
	if timeout <= 0 {
		timeout = DefaultTalkTimeout
	}
	return &TalkTracker{
		timeout: timeout,
		active:  make(map[tsproto.ClientId]talkEntry),
	}
}

// Timeout returns the configured speech inactivity timeout.
func (t *TalkTracker) Timeout() time.Duration {
	return t.timeout
}

// Count returns the current number of remote speakers, including whispers.
func (t *TalkTracker) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.active)
}

// OnPacket processes an incoming voice packet for clientID at timestamp now.
// It returns a TalkChange and changed=true only when the client's (Talking, Whispering) state changed.
func (t *TalkTracker) OnPacket(clientID tsproto.ClientId, whisper bool, endOfStream bool, now time.Time) (TalkChange, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	cur, exists := t.active[clientID]
	if endOfStream {
		if !exists {
			return TalkChange{ClientID: clientID}, false
		}
		delete(t.active, clientID)
		return TalkChange{
			ClientID:   clientID,
			Talking:    false,
			Whispering: false,
		}, true
	}

	next := talkEntry{
		talking:    true,
		whispering: whisper,
		lastSeen:   now,
	}
	t.active[clientID] = next
	if exists && cur.talking == next.talking && cur.whispering == next.whispering {
		return TalkChange{
			ClientID:   clientID,
			Talking:    next.talking,
			Whispering: next.whispering,
		}, false
	}
	return TalkChange{
		ClientID:   clientID,
		Talking:    next.talking,
		Whispering: next.whispering,
	}, true
}

// Expire checks all active talkers against now and returns transitions for any client
// that has been silent for at least Timeout().
func (t *TalkTracker) Expire(now time.Time) []TalkChange {
	t.mu.Lock()
	defer t.mu.Unlock()

	var expired []TalkChange
	for clid, entry := range t.active {
		if now.Sub(entry.lastSeen) >= t.timeout {
			delete(t.active, clid)
			expired = append(expired, TalkChange{
				ClientID:   clid,
				Talking:    false,
				Whispering: false,
			})
		}
	}
	return expired
}

// Remove immediately clears a client (e.g. on ClientLeftView or channel switch) and reports
// whether it had been actively talking/whispering.
func (t *TalkTracker) Remove(clientID tsproto.ClientId) (TalkChange, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.active[clientID]; !exists {
		return TalkChange{ClientID: clientID}, false
	}
	delete(t.active, clientID)
	return TalkChange{
		ClientID:   clientID,
		Talking:    false,
		Whispering: false,
	}, true
}

// Reset clears all tracked speakers (e.g. on disconnect or channel move) and returns
// stop transitions for every previously active client.
func (t *TalkTracker) Reset() []TalkChange {
	t.mu.Lock()
	defer t.mu.Unlock()

	if len(t.active) == 0 {
		return nil
	}
	changes := make([]TalkChange, 0, len(t.active))
	for clid := range t.active {
		changes = append(changes, TalkChange{
			ClientID:   clid,
			Talking:    false,
			Whispering: false,
		})
	}
	clear(t.active)
	return changes
}

// State returns whether clientID is currently marked talking and/or whispering.
func (t *TalkTracker) State(clientID tsproto.ClientId) (talking, whispering bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if e, ok := t.active[clientID]; ok {
		return e.talking, e.whispering
	}
	return false, false
}
