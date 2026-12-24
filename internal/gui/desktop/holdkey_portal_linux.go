//go:build linux && !android && (amd64 || arm64)

package desktop

import (
	"context"
	"crypto/rand"
	"maps"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/godbus/dbus/v5"
)

const (
	portalService                   = "org.freedesktop.portal.Desktop"
	portalDesktop   dbus.ObjectPath = "/org/freedesktop/portal/desktop"
	portalShortcuts                 = "org.freedesktop.portal.GlobalShortcuts."
	portalReply                     = "org.freedesktop.portal.Request.Response"
	portalClosed                    = "org.freedesktop.portal.Session.Closed"
)

type portalOptions = map[string]dbus.Variant
type portalShortcut struct {
	ID      string
	Options portalOptions
}

type portalAssignment struct {
	key, description string
}

type portalHoldMonitor struct {
	mu        sync.Mutex
	closed    bool
	requested map[HoldKeyAction]string
	cancel    context.CancelFunc
	done      chan struct{}
	assigned  atomic.Pointer[map[HoldKeyAction]portalAssignment]
}

func (m *portalHoldMonitor) Available(raw string, action ...HoldKeyAction) bool {
	assigned := m.assigned.Load()
	if assigned == nil {
		return false
	}
	name := NormalizeHoldKeyName(raw)
	for a, b := range *assigned {
		if b.key == name && (len(action) == 0 || action[0] == a) {
			return true
		}
	}
	return false
}

func (m *portalHoldMonitor) TriggerDescription(action HoldKeyAction) string {
	if assigned := m.assigned.Load(); assigned != nil {
		return (*assigned)[action].description
	}
	return ""
}

func (m *portalHoldMonitor) stopLocked() {
	if m.cancel != nil {
		m.cancel()
		<-m.done
		m.cancel = nil
	}
}

func (m *portalHoldMonitor) Close() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.closed = true
	m.stopLocked()
}

var portalKeysyms = map[string]string{
	"Space": "space", "CapsLock": "Caps_Lock", "Backquote": "grave",
	"Enter": "Return", "\\": "backslash",
	"PageUp": "Page_Up", "PageDown": "Page_Down", "Ctrl": "Control_L", "Alt": "Alt_L", "Shift": "Shift_L",
	"-": "minus", "=": "equal", "[": "bracketleft", "]": "bracketright",
	";": "semicolon", ",": "comma", ".": "period", "/": "slash",
}

// The portal takes XKB keysym names. Mouse buttons have no representation
// in the XDG Shortcuts specification, so keep those in the focused view.
func portalTrigger(name string) string {
	if sym := portalKeysyms[name]; sym != "" {
		return sym
	}
	if _, ok := UIKeyFromName(name); !ok || xButtons[name] != 0 {
		return ""
	}
	if len(name) == 1 {
		return strings.ToLower(name)
	}
	return name
}

func (m *portalHoldMonitor) Configure(bindings []HoldKeyBinding) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	requested := make(map[HoldKeyAction]string)
	var keys []portalShortcut
	callbacks := make(map[HoldKeyAction]func(bool))
	labels := map[HoldKeyAction]string{HoldActionPTT: "按住说话", HoldActionWhisper: "按住发送悄悄话"}
	for _, b := range bindings {
		name := NormalizeHoldKeyName(b.KeyName)
		trigger := portalTrigger(name)
		description := labels[b.Action]
		if b.OnChange == nil || trigger == "" || description == "" || requested[b.Action] != "" {
			continue
		}
		keys = append(keys, portalShortcut{string(b.Action), portalOptions{
			"description":       dbus.MakeVariant(description),
			"preferred_trigger": dbus.MakeVariant(trigger),
		}})
		requested[b.Action], callbacks[b.Action] = name, b.OnChange
	}
	// Sync runs on unrelated settings changes. Never reopen a consent
	// dialog automatically after dismissal or session revocation.
	if maps.Equal(requested, m.requested) {
		return
	}
	m.stopLocked()
	m.requested = requested
	if len(keys) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.cancel, m.done = cancel, make(chan struct{})
	go func() {
		defer close(m.done)
		m.run(ctx, keys, callbacks)
	}()
}

type holdPortal struct {
	bus     *dbus.Conn
	signals chan *dbus.Signal
	owner   string
	session dbus.ObjectPath
}

func (m *portalHoldMonitor) run(ctx context.Context, keys []portalShortcut, callbacks map[HoldKeyAction]func(bool)) {
	// A dedicated bus connection keeps teardown scoped to this session.
	// Sequential delivery preserves press/release order even during bursts.
	bus, err := dbus.ConnectSessionBus(dbus.WithSignalHandler(dbus.NewSequentialSignalHandler()))
	if err != nil {
		return
	}
	defer bus.Close()
	p := holdPortal{bus: bus, signals: make(chan *dbus.Signal, 32)}
	bus.Signal(p.signals)
	if bus.AddMatchSignalContext(ctx, dbus.WithMatchSender(portalService), dbus.WithMatchPathNamespace(portalDesktop)) != nil ||
		bus.AddMatchSignalContext(ctx, dbus.WithMatchSender("org.freedesktop.DBus"), dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, portalService)) != nil {
		return
	}
	result := p.request(ctx, "CreateSession", portalOptions{
		"handle_token":         dbus.MakeVariant("ws" + rand.Text()),
		"session_handle_token": dbus.MakeVariant("ws" + rand.Text()),
	})
	// The portal historically encoded session_handle as a string.
	switch handle := result["session_handle"].Value().(type) {
	case string:
		p.session = dbus.ObjectPath(handle)
	case dbus.ObjectPath:
		p.session = handle
	}
	if !p.session.IsValid() || !strings.HasPrefix(string(p.session), string(portalDesktop)+"/session/") {
		return
	}
	defer bus.Object(p.owner, p.session).Call("org.freedesktop.portal.Session.Close", dbus.FlagNoReplyExpected)
	result = p.request(ctx, "BindShortcuts", p.session, keys, "", portalOptions{"handle_token": dbus.MakeVariant("ws" + rand.Text())})
	shortcuts, ok := result["shortcuts"]
	if !ok {
		return
	}
	m.listen(ctx, &p, shortcuts, callbacks)
}

func (m *portalHoldMonitor) listen(ctx context.Context, p *holdPortal, shortcuts dbus.Variant, callbacks map[HoldKeyAction]func(bool)) {
	var assigned map[HoldKeyAction]portalAssignment
	held := make(map[HoldKeyAction]bool)
	apply := func(items []portalShortcut) {
		next := make(map[HoldKeyAction]portalAssignment)
		for _, item := range items {
			a := HoldKeyAction(item.ID)
			desc, _ := item.Options["trigger_description"].Value().(string)
			if callbacks[a] != nil && strings.TrimSpace(desc) != "" {
				next[a] = portalAssignment{m.requested[a], desc}
			}
		}
		for a, active := range held {
			if active && next[a] != assigned[a] {
				held[a] = false
				callbacks[a](false)
			}
		}
		assigned = next
		m.assigned.Store(&next)
	}
	var items []portalShortcut
	if shortcuts.Store(&items) != nil {
		return
	}
	apply(items)
	defer apply(nil)
	for {
		s := p.next(ctx)
		if s == nil {
			return
		}
		if s.Path != portalDesktop || len(s.Body) < 2 || s.Body[0] != p.session {
			continue
		}
		switch s.Name {
		case portalShortcuts + "ShortcutsChanged":
			var changed []portalShortcut
			if dbus.Store(s.Body[1:2], &changed) != nil {
				return
			}
			apply(changed)
		case portalShortcuts + "Activated", portalShortcuts + "Deactivated":
			id, _ := s.Body[1].(string)
			a := HoldKeyAction(id)
			down := s.Name == portalShortcuts+"Activated"
			if _, ok := assigned[a]; ok && held[a] != down {
				held[a] = down
				callbacks[a](down)
			}
		}
	}
}

// Match the returned request path even when Response arrives before the
// method reply. No global shortcut is active until BindShortcuts succeeds.
func (p *holdPortal) request(ctx context.Context, method string, args ...any) portalOptions {
	var path dbus.ObjectPath
	target := p.owner
	if target == "" {
		target = portalService
	}
	obj := p.bus.Object(target, portalDesktop)
	if obj.CallWithContext(ctx, portalShortcuts+method, 0, args...).Store(&path) != nil {
		return nil
	}
	// Resolve the unique owner after the first call activates the portal.
	if p.owner == "" && p.bus.BusObject().CallWithContext(ctx, "org.freedesktop.DBus.GetNameOwner", 0, portalService).Store(&p.owner) != nil {
		return nil
	}
	for {
		s := p.next(ctx)
		if s == nil {
			p.bus.Object(p.owner, path).Call("org.freedesktop.portal.Request.Close", dbus.FlagNoReplyExpected)
			return nil
		}
		if s.Name != portalReply || s.Path != path {
			continue
		}
		if len(s.Body) != 2 || s.Body[0] != uint32(0) {
			return nil
		}
		result, _ := s.Body[1].(portalOptions)
		return result
	}
}

// Match rules alone do not block unsolicited directed messages. Validate
// the sender too and terminate as soon as our portal disappears.
func (p *holdPortal) next(ctx context.Context) *dbus.Signal {
	for {
		select {
		case <-ctx.Done():
			return nil
		case s := <-p.signals:
			if s == nil {
				return nil
			}
			if s.Sender == "org.freedesktop.DBus" && s.Name == "org.freedesktop.DBus.NameOwnerChanged" && len(s.Body) == 3 && s.Body[0] == portalService && s.Body[1] == p.owner {
				return nil
			}
			if s.Sender != p.owner {
				continue
			}
			if s.Name == portalClosed && s.Path == p.session {
				return nil
			}
			return s
		}
	}
}
