//go:build windows && live

package desktop

import (
	"os"
	"runtime"
	"testing"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"

	"ts3client/internal/gui/store"
)

// mygo requires the original main thread for its native event loop. No visible
// window, device, real user configuration, or simulated keyboard input is used.
func TestMain(m *testing.M) {
	result := make(chan int, 1)
	mygo.App.WhenReady(func() {
		go func() {
			result <- m.Run()
			mygo.App.Quit()
		}()
	})
	if err := mygo.App.Run(); err != nil {
		panic(err)
	}
	os.Exit(<-result)
}

// Run explicitly with go test -tags live -count=1 -run '^TestWindowsGlobalHotkey$' ./internal/gui/desktop
func TestWindowsGlobalHotkey(t *testing.T) {
	const (
		mods      = 0x01 | 0x02 | 0x04 // Alt + Ctrl + Shift
		enter     = 0x0d
		backslash = 0xdc
		f11       = 0x7a
		prefix    = "CmdOrCtrl+Alt+Shift+"
	)
	// Use an independent thread registration to test what the OS actually
	// grants, including collisions outside mygo's own registry.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	register := user32DLL.NewProc("RegisterHotKey")
	unregister := user32DLL.NewProc("UnregisterHotKey")
	claim := func(vk, modifiers uintptr) bool {
		t.Helper()
		ok, _, err := register.Call(0, vk, modifiers, vk)
		if ok == 0 && err != windows.ERROR_HOTKEY_ALREADY_REGISTERED {
			t.Fatalf("RegisterHotKey(%#x): %v", vk, err)
		}
		return ok != 0
	}
	release := func(vk uintptr) {
		t.Helper()
		if ok, _, err := unregister.Call(0, vk); ok == 0 {
			t.Errorf("UnregisterHotKey(%#x): %v", vk, err)
		}
	}
	check := func(key string, vk, modifiers uintptr, active bool) {
		t.Helper()
		free := claim(vk, modifiers)
		if free {
			release(vk)
		}
		if registered := mygo.GlobalShortcut.IsRegistered(key); registered != active || free == active {
			t.Fatalf("%s: mygo registered=%t, Windows free=%t, want active=%t", key, registered, free, active)
		}
	}
	sc := NewShortcutController(&store.AppStore{}, func() {})
	defer mygo.RunOnMain(sc.Close)
	bind := func(key string, want bool) {
		t.Helper()
		var ok bool
		mygo.RunOnMain(func() { ok = sc.BindGlobalHotkey("show", key) })
		if ok != want {
			t.Fatalf("bind %q: got %t, want %t", key, ok, want)
		}
	}
	bind(prefix+"Enter", true)
	check(prefix+"Enter", enter, mods, true)
	func() {
		if !claim(f11, mods) {
			t.Fatal("test combination Ctrl+Alt+Shift+F11 is already in use")
		}
		defer release(f11)
		bind(prefix+"F11", false)
		check(prefix+"Enter", enter, mods, true)
	}()
	bind(prefix+"\\", true)
	check(prefix+"Enter", enter, mods, false)
	check(prefix+"\\", backslash, mods, true)
	bind("", true)
	check(prefix+"\\", backslash, mods, false)
	// No modifier bits: these must be standalone registrations at the OS
	// level, independent of the chord tests above. Release each immediately.
	for _, tc := range []struct {
		name string
		vk   uintptr
	}{{"Enter", enter}, {"\\", backslash}} {
		t.Logf("check standalone %q registration and release", tc.name)
		bind(tc.name, true)
		check(tc.name, tc.vk, 0, true)
		bind("", true)
		check(tc.name, tc.vk, 0, false)
	}
	bind(prefix+"F11", true)
	check(prefix+"F11", f11, mods, true)
	mygo.RunOnMain(sc.Close)
	check(prefix+"F11", f11, mods, false)
}
