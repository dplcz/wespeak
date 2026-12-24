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
	claim := func(vk uintptr) bool {
		t.Helper()
		ok, _, err := register.Call(0, vk, mods, vk)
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
	check := func(key string, vk uintptr, active bool) {
		t.Helper()
		free := claim(vk)
		if free {
			release(vk)
		}
		if registered := mygo.GlobalShortcut.IsRegistered(prefix + key); registered != active || free == active {
			t.Fatalf("%s: mygo registered=%t, Windows free=%t, want active=%t", key, registered, free, active)
		}
	}
	sc := NewShortcutController(&store.AppStore{}, func() {})
	defer mygo.RunOnMain(sc.Close)
	bind := func(key string, want bool) {
		t.Helper()
		if key != "" {
			key = prefix + key
		}
		var ok bool
		mygo.RunOnMain(func() { ok = sc.BindGlobalHotkey("show", key) })
		if ok != want {
			t.Fatalf("bind %q: got %t, want %t", key, ok, want)
		}
	}
	bind("Enter", true)
	check("Enter", enter, true)
	func() {
		if !claim(f11) {
			t.Fatal("test combination Ctrl+Alt+Shift+F11 is already in use")
		}
		defer release(f11)
		bind("F11", false)
		check("Enter", enter, true)
	}()
	bind("\\", true)
	check("Enter", enter, false)
	check("\\", backslash, true)
	bind("", true)
	check("\\", backslash, false)
	bind("F11", true)
	check("F11", f11, true)
	mygo.RunOnMain(sc.Close)
	check("F11", f11, false)
}
