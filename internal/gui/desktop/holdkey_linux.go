//go:build linux && !android && (amd64 || arm64)

package desktop

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// XCB uses a separate, ungrabbed connection. A broken display is an error
// on this connection, not a process-wide Xlib I/O error. Cookies returned
// by these requests contain a single uint32 sequence number.
type xcbAPI struct {
	connect    func(uintptr, uintptr) uintptr
	disconnect func(uintptr)
	hasError   func(uintptr) int32
	fd         func(uintptr) int32
	flush      func(uintptr) int32
	poll       func(uintptr, uint32, *unsafe.Pointer, uintptr) int32
	free       func(unsafe.Pointer)
	setup      func(uintptr) *xcbSetup
	roots      func(*xcbSetup) xcbScreenIterator
	mapping    func(uintptr, uint8, uint8) uint32
	keymap     func(uintptr) uint32
	pointer    func(uintptr, uint32) uint32
}

type xcbSetup struct {
	_              [34]byte
	minKey, maxKey uint8
	_              [4]byte
}

type xcbScreenIterator struct {
	Root             *uint32 // First field of xcb_screen_t.
	Remaining, Index int32
}

var loadXCB = sync.OnceValue(func() *xcbAPI {
	lib, err := purego.Dlopen("libxcb.so.1", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	x := &xcbAPI{}
	if !bindHoldFunc(lib, "xcb_connect", &x.connect) ||
		!bindHoldFunc(lib, "xcb_disconnect", &x.disconnect) ||
		!bindHoldFunc(lib, "xcb_connection_has_error", &x.hasError) ||
		!bindHoldFunc(lib, "xcb_get_file_descriptor", &x.fd) ||
		!bindHoldFunc(lib, "xcb_flush", &x.flush) ||
		!bindHoldFunc(lib, "xcb_poll_for_reply", &x.poll) ||
		!bindHoldFunc(lib, "free", &x.free) ||
		!bindHoldFunc(lib, "xcb_get_setup", &x.setup) ||
		!bindHoldFunc(lib, "xcb_setup_roots_iterator", &x.roots) ||
		!bindHoldFunc(lib, "xcb_get_keyboard_mapping", &x.mapping) ||
		!bindHoldFunc(lib, "xcb_query_keymap", &x.keymap) ||
		!bindHoldFunc(lib, "xcb_query_pointer", &x.pointer) {
		purego.Dlclose(lib)
		return nil
	}
	return x
})

// Core X11's pointer mask stops at button 5 (wheel). XI2 exposes the
// complete button bitset, including back and forward (buttons 8 and 9).
type xiAPI struct {
	version       func(uintptr, uint16, uint16) uint32
	clientPointer func(uintptr, uint32) uint32
	query         func(uintptr, uint32, uint16) uint32
}

var loadXI = sync.OnceValue(func() *xiAPI {
	lib, err := purego.Dlopen("libxcb-xinput.so.0", purego.RTLD_LAZY|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	xi := &xiAPI{}
	if !bindHoldFunc(lib, "xcb_input_xi_query_version", &xi.version) ||
		!bindHoldFunc(lib, "xcb_input_xi_get_client_pointer", &xi.clientPointer) ||
		!bindHoldFunc(lib, "xcb_input_xi_query_pointer", &xi.query) {
		purego.Dlclose(lib)
		return nil
	}
	return xi
})

type x11Source struct {
	*xcbAPI
	conn    uintptr
	codes   map[string][]uint8
	keys    [32]byte
	xi      *xiAPI
	root    uint32
	device  uint16
	buttons uint32
}

var xButtons = map[string]uint{"Mouse3": 2, "Mouse4": 8, "Mouse5": 9}

func waylandSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || strings.EqualFold(os.Getenv("XDG_SESSION_TYPE"), "wayland")
}

func NewHoldKeyMonitor() HoldKeyMonitor {
	if waylandSession() {
		return &portalHoldMonitor{}
	}
	return &nativeHoldMonitor{open: openHoldSource}
}

func openHoldSource(names []string) holdSource {
	// XWayland cannot see input going to native Wayland applications.
	// Leave these sessions to focused-window handling.
	if os.Getenv("DISPLAY") == "" || waylandSession() {
		return nil
	}
	x := loadXCB()
	if x == nil {
		return nil
	}
	conn := x.connect(0, 0)
	if conn == 0 {
		return nil
	}
	s := &x11Source{xcbAPI: x, conn: conn}
	if x.hasError(conn) != 0 {
		s.close()
		return nil
	}
	var keyboard, mouse bool
	for _, name := range names {
		if xButtons[name] != 0 {
			mouse = true
		} else {
			keyboard = true
		}
	}
	setup := x.setup(conn)
	if keyboard && !s.loadKeyCodes(setup) {
		s.close()
		return nil
	}
	if mouse {
		s.initPointer(setup)
		if s.device == 0 && !keyboard {
			s.close()
			return nil
		}
	}
	return s
}

func (s *x11Source) close() { s.disconnect(s.conn) }

// Bound waits for replies, so a stalled server cannot leave PTT pressed.
// All successful replies belong to the caller and must be freed with free.
func (s *x11Source) reply(seq uint32) unsafe.Pointer {
	if s.flush(s.conn) <= 0 {
		return nil
	}
	fd := []unix.PollFd{{Fd: s.fd(s.conn), Events: unix.POLLIN}}
	deadline := time.Now().Add(150 * time.Millisecond)
	for time.Now().Before(deadline) {
		var p unsafe.Pointer
		if s.poll(s.conn, seq, &p, 0) != 0 {
			return p
		}
		n, err := unix.Poll(fd, max(0, int(time.Until(deadline).Milliseconds())+1))
		if err == unix.EINTR {
			continue
		}
		if err != nil || n == 0 || fd[0].Revents&unix.POLLIN == 0 {
			return nil
		}
	}
	return nil
}

func (s *x11Source) initPointer(setup *xcbSetup) {
	xi := loadXI()
	if xi == nil {
		return
	}
	root := s.roots(setup)
	if root.Root == nil || root.Remaining < 1 {
		return
	}
	s.root = *root.Root
	// Resolve this client's master pointer instead of assuming device 2.
	// A core pointer query asks the server to assign one to a new client.
	for _, seq := range []uint32{xi.version(s.conn, 2, 0), s.pointer(s.conn, s.root)} {
		reply := s.reply(seq)
		if reply == nil {
			return
		}
		s.free(reply)
	}
	reply := s.reply(xi.clientPointer(s.conn, 0))
	if reply == nil {
		return
	}
	defer s.free(reply)
	p := (*struct {
		_        [8]byte
		Set, Pad byte
		Device   uint16
	})(reply)
	if p.Set != 0 {
		s.xi, s.device = xi, p.Device
	}
}

func (s *x11Source) loadKeyCodes(setup *xcbSetup) bool {
	if setup.minKey < 8 || setup.maxKey < setup.minKey {
		return false
	}
	count := setup.maxKey - setup.minKey + 1
	raw := s.reply(s.mapping(s.conn, setup.minKey, count))
	if raw == nil {
		return false
	}
	defer s.free(raw)
	h := (*struct {
		Type, PerCode uint8
		Sequence      uint16
		Length        uint32
	})(raw)
	n := int(h.PerCode) * int(count)
	if n == 0 || h.Length < uint32(n) {
		return false
	}
	// X11 GetKeyboardMapping places keysyms after a 32-byte header.
	// Use the primary layout, matching the names in the binding UI.
	symbols := unsafe.Slice((*uint32)(unsafe.Add(raw, 32)), n)
	s.codes = make(map[string][]uint8)
	for i := 0; i < int(count); i++ {
		name := xKeyName(symbols[i*int(h.PerCode)])
		if name != "" {
			s.codes[name] = append(s.codes[name], setup.minKey+uint8(i))
		}
	}
	return true
}

var xKeyNames = map[uint32]string{
	0xff1b: "Escape", 0xff09: "Tab", 0xffe5: "CapsLock",
	0xffe1: "Shift", 0xffe2: "Shift", 0xffe3: "Ctrl", 0xffe4: "Ctrl", 0xffe9: "Alt", 0xffea: "Alt",
	0xff50: "Home", 0xff57: "End", 0xff55: "PageUp", 0xff56: "PageDown", 0xffff: "Delete", 0xff63: "Insert",
	0x20: "Space", 0x60: "Backquote", 0x5c: "\\",
	0xff0d: "Enter", 0xff8d: "Enter",
}

func xKeyName(sym uint32) string {
	switch {
	case sym >= 0xffbe && sym <= 0xffc9:
		return "F" + strconv.Itoa(int(sym-0xffbe)+1)
	case sym >= 'a' && sym <= 'z', sym >= 'A' && sym <= 'Z', sym >= '0' && sym <= '9', strings.ContainsRune("-=[];,./", rune(sym)):
		return NormalizeHoldKeyName(string(rune(sym)))
	}
	return xKeyNames[sym]
}

func (s *x11Source) supports(name string) bool {
	return len(s.codes[name]) > 0 || s.device != 0 && xButtons[name] != 0
}

func (s *x11Source) sample() bool {
	if s.codes != nil {
		raw := s.reply(s.keymap(s.conn))
		if raw == nil {
			return false
		}
		// xcb_query_keymap_reply_t contains an 8-byte header and 32 key bytes.
		p := (*struct {
			_      [4]byte
			Length uint32
			Keys   [32]byte
		})(raw)
		ok := p.Length >= 2
		if ok {
			s.keys = p.Keys
		}
		s.free(raw)
		if !ok {
			return false
		}
	}
	if s.device != 0 {
		raw := s.reply(s.xi.query(s.conn, s.root, s.device))
		if raw == nil {
			return false
		}
		// XIQueryPointer has a 56-byte fixed section and a variable mask.
		// Only the first word (buttons 0..31) is needed.
		p := (*struct {
			_      [4]byte
			Length uint32
			_      [26]byte
			Words  uint16
			_      [20]byte
			Mask   uint32
		})(raw)
		ok := p.Length >= 7 && p.Words > 0
		if ok {
			s.buttons = p.Mask
		}
		s.free(raw)
		if !ok {
			return false
		}
	}
	return true
}

func (s *x11Source) down(name string) bool {
	if button := xButtons[name]; button != 0 {
		return s.buttons&(1<<button) != 0
	}
	for _, code := range s.codes[name] {
		if s.keys[code/8]&(1<<(code%8)) != 0 {
			return true
		}
	}
	return false
}
