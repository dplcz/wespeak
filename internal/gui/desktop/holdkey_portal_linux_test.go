//go:build linux && !android && (amd64 || arm64)

package desktop

import (
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestPortalTriggerNames(t *testing.T) {
	for key, want := range map[string]string{"V": "v", "F12": "F12", "CapsLock": "Caps_Lock", "PageDown": "Page_Down", "Space": "space", "Enter": "Return", "\\": "backslash", "Mouse4": "", "bad": ""} {
		if got := portalTrigger(key); got != want {
			t.Errorf("trigger(%q) = %q, want %q", key, got, want)
		}
	}
}

const fakeSession dbus.ObjectPath = portalDesktop + "/session/test/one"

type fakeHoldPortal struct {
	bus   *dbus.Conn
	binds atomic.Int32
}

// Respond before returning the method reply to exercise early Response delivery.
func (f *fakeHoldPortal) CreateSession(options portalOptions) (dbus.ObjectPath, *dbus.Error) {
	path := portalDesktop + "/request/test/create"
	err := f.bus.Emit(path, portalReply, uint32(0), portalOptions{"session_handle": dbus.MakeVariant(string(fakeSession))})
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return path, nil
}

func (f *fakeHoldPortal) BindShortcuts(session dbus.ObjectPath, keys []portalShortcut, window string, options portalOptions) (dbus.ObjectPath, *dbus.Error) {
	path := portalDesktop + "/request/test/bind"
	status := uint32(1)
	var response []portalShortcut
	if session == fakeSession && len(keys) == 2 && keys[0].Options["preferred_trigger"].Value() == "v" {
		response = []portalShortcut{{"ptt", portalOptions{"trigger_description": dbus.MakeVariant("Super+V")}}}
		status = 0
	}
	f.binds.Add(1)
	err := f.bus.Emit(path, portalReply, status, portalOptions{"shortcuts": dbus.MakeVariant(response)})
	if err != nil {
		return "", dbus.MakeFailedError(err)
	}
	return path, nil
}

// Run under dbus-run-session so this fake never needs a real desktop portal.
func TestWaylandPortal(t *testing.T) {
	if os.Getenv("WESPEAK_PORTAL_TEST") != "1" || os.Getenv("DBUS_SESSION_BUS_ADDRESS") == "" {
		t.Skip("requires explicit opt-in under dbus-run-session")
	}
	t.Setenv("XDG_SESSION_TYPE", "wayland")
	bus, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	fake := &fakeHoldPortal{bus: bus}
	if err := bus.Export(fake, portalDesktop, strings.TrimSuffix(portalShortcuts, ".")); err != nil {
		t.Fatal(err)
	}
	if reply, err := bus.RequestName(portalService, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("cannot claim test portal: %v (%v)", err, reply)
	}
	wait := func(description string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for !fn() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s (binds=%d)", description, fake.binds.Load())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	emit := func(path dbus.ObjectPath, name string, body ...any) {
		t.Helper()
		if err := bus.Emit(path, name, body...); err != nil {
			t.Fatal(err)
		}
	}
	signal := func(name, id string) {
		emit(portalDesktop, portalShortcuts+name, fakeSession, id, uint64(1), portalOptions{})
	}

	m := NewHoldKeyMonitor().(*portalHoldMonitor)
	defer m.Close()
	events := make(chan bool, 16)
	bindings := []HoldKeyBinding{
		{Action: HoldActionPTT, KeyName: "V", OnChange: func(down bool) { events <- down }},
		{Action: HoldActionWhisper, KeyName: "V", OnChange: func(bool) { t.Error("activated unapproved whisper") }},
	}
	m.Configure(bindings)
	wait("approved binding", func() bool { return m.Available("V", HoldActionPTT) })
	if m.Available("V", HoldActionWhisper) || m.TriggerDescription(HoldActionPTT) != "Super+V" {
		t.Fatal("incorrect portal grants")
	}
	m.Configure(bindings)
	signal("Activated", "whisper")
	signal("Activated", "ptt")
	signal("Activated", "ptt")
	signal("Deactivated", "ptt")
	waitHoldChange(t, events, true)
	waitHoldChange(t, events, false)
	if fake.binds.Load() != 1 {
		t.Fatal("duplicate Configure opened another prompt")
	}

	signal("Activated", "ptt")
	waitHoldChange(t, events, true)
	emit(portalDesktop, portalShortcuts+"ShortcutsChanged", fakeSession, []portalShortcut{{"ptt", portalOptions{"trigger_description": dbus.MakeVariant("Ctrl+K")}}})
	waitHoldChange(t, events, false)
	wait("remapped shortcut", func() bool { return m.TriggerDescription(HoldActionPTT) == "Ctrl+K" })
	signal("Activated", "ptt")
	waitHoldChange(t, events, true)
	emit(fakeSession, portalClosed, portalOptions{})
	waitHoldChange(t, events, false)
	wait("session close", func() bool { return !m.Available("V") })

	m.Configure(bindings[:1])
	wait("cancelled request", func() bool {
		select {
		case <-m.done:
			return true
		default:
			return false
		}
	})
	if m.Available("V") {
		t.Fatal("cancelled binding enabled")
	}
	m.Configure(bindings[:1])
	m.Configure(bindings)
	wait("reopened session", func() bool { return m.Available("V") })
	if fake.binds.Load() != 3 {
		t.Fatal("repeated permission prompt after cancellation")
	}
	signal("Activated", "ptt")
	waitHoldChange(t, events, true)
	if err := bus.Close(); err != nil {
		t.Fatal(err)
	}
	waitHoldChange(t, events, false)
	wait("portal loss", func() bool { return !m.Available("V") })
}
