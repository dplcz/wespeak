//go:build windows && experimental_vlan && (amd64 || arm64)

package vlan

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	wintunLoadFlags    = windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | windows.LOAD_LIBRARY_SEARCH_SYSTEM32
	wintunLogInfo      = 0
	wintunLogWarn      = 1
	wintunLogErr       = 2
	wintunLogCap       = 8
	wintunLogMaxUTF16  = 512
)

var (
	procLstrlenW = windows.NewLazySystemDLL("kernel32.dll").NewProc("lstrlenW")

	wintunLoggerOnce sync.Once
	wintunLoggerCB   uintptr
	wintunLoggerMu   sync.Mutex
	wintunLoggerSink func(level int, msg string)
)

func readUnmanagedUTF16(ptr uintptr) string {
	if ptr == 0 {
		return ""
	}
	n, _, _ := procLstrlenW.Call(ptr)
	if n == 0 {
		return ""
	}
	if n > wintunLogMaxUTF16 {
		n = wintunLogMaxUTF16
	}
	raw := make([]byte, n*2)
	copyFromUnmanaged(raw, ptr, len(raw))
	u16 := make([]uint16, n)
	for i := range u16 {
		u16[i] = binary.LittleEndian.Uint16(raw[i*2 : i*2+2])
	}
	return strings.TrimSpace(string(utf16.Decode(u16)))
}

func ensureWintunLoggerCallback() uintptr {
	wintunLoggerOnce.Do(func() {
		wintunLoggerCB = syscall.NewCallback(func(level, _timestamp, msgPtr uintptr) uintptr {
			msg := readUnmanagedUTF16(msgPtr)
			if msg == "" {
				return 0
			}
			wintunLoggerMu.Lock()
			sink := wintunLoggerSink
			wintunLoggerMu.Unlock()
			if sink != nil {
				sink(int(level), msg)
			}
			return 0
		})
	})
	return wintunLoggerCB
}

type wintunLib struct {
	dll windows.Handle

	createAdapter           uintptr
	openAdapter             uintptr
	closeAdapter            uintptr
	getAdapterLUID          uintptr
	getRunningDriverVersion uintptr
	setLogger               uintptr
	startSession            uintptr
	endSession              uintptr
	getReadWaitEvent        uintptr
	receivePacket           uintptr
	releaseReceivePacket    uintptr
	allocateSendPacket      uintptr
	sendPacket              uintptr
	path                    string

	logMu  sync.Mutex
	logs   []string
	onLog  func(format string, args ...any)
}

func resolveWintunPath(explicit string) (string, error) {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		abs, err := filepath.Abs(explicit)
		if err != nil {
			return "", fmt.Errorf("%w: resolve path %q: %v", ErrWintunVerification, explicit, err)
		}
		if err := ensureRegularFile(abs); err != nil {
			return "", fmt.Errorf("%w: %v", ErrWintunVerification, err)
		}
		return abs, nil
	}

	var candidates []string
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), "wintun.dll"))
	}
	if sysDir, err := windows.GetSystemDirectory(); err == nil && sysDir != "" {
		candidates = append(candidates, filepath.Join(sysDir, "wintun.dll"))
	}
	for _, cand := range candidates {
		abs, err := filepath.Abs(cand)
		if err != nil {
			continue
		}
		if ensureRegularFile(abs) == nil {
			return abs, nil
		}
	}
	return "", fmt.Errorf("%w: wintun.dll not found next to executable or in System32 (pass -wintun <path>; automatic download is disabled)", ErrWintunVerification)
}

func ensureRegularFile(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%q is not a regular file", path)
	}
	return nil
}

func normalizeSHA256Hex(raw string) (string, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	s = strings.TrimPrefix(s, "sha256:")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != sha256.Size*2 {
		return "", fmt.Errorf("invalid SHA-256 hex length %d (want %d)", len(s), sha256.Size*2)
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", fmt.Errorf("invalid SHA-256 hex: %w", err)
	}
	return s, nil
}

func fileSHA256Hex(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyAuthenticode(absPath string) error {
	pathPtr, err := windows.UTF16PtrFromString(absPath)
	if err != nil {
		return err
	}
	fileInfo := windows.WinTrustFileInfo{
		Size:     uint32(unsafe.Sizeof(windows.WinTrustFileInfo{})),
		FilePath: pathPtr,
	}
	trustData := windows.WinTrustData{
		Size:                            uint32(unsafe.Sizeof(windows.WinTrustData{})),
		UIChoice:                        windows.WTD_UI_NONE,
		RevocationChecks:                windows.WTD_REVOKE_NONE,
		UnionChoice:                     windows.WTD_CHOICE_FILE,
		FileOrCatalogOrBlobOrSgnrOrCert: unsafe.Pointer(&fileInfo),
		StateAction:                     windows.WTD_STATEACTION_VERIFY,
		ProvFlags:                       windows.WTD_REVOCATION_CHECK_NONE | windows.WTD_CACHE_ONLY_URL_RETRIEVAL,
	}
	actionID := windows.WINTRUST_ACTION_GENERIC_VERIFY_V2

	var pinner runtime.Pinner
	pinner.Pin(pathPtr)
	pinner.Pin(&fileInfo)
	pinner.Pin(&trustData)
	pinner.Pin(&actionID)
	defer pinner.Unpin()

	verifyErr := windows.WinVerifyTrustEx(windows.InvalidHWND, &actionID, &trustData)
	if trustData.StateData != 0 {
		trustData.StateAction = windows.WTD_STATEACTION_CLOSE
		_ = windows.WinVerifyTrustEx(windows.InvalidHWND, &actionID, &trustData)
	}
	if verifyErr != nil {
		return fmt.Errorf("Authenticode signature invalid or untrusted: %w", verifyErr)
	}
	return nil
}

func verifyWintunDLL(absPath, expectedSHA256 string, allowUnsigned bool) error {
	if strings.TrimSpace(expectedSHA256) != "" {
		want, err := normalizeSHA256Hex(expectedSHA256)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrWintunVerification, err)
		}
		got, err := fileSHA256Hex(absPath)
		if err != nil {
			return fmt.Errorf("%w: hash %q: %v", ErrWintunVerification, absPath, err)
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
			return fmt.Errorf("%w: SHA-256 mismatch for %q (got %s, want %s)", ErrWintunVerification, absPath, got, want)
		}
	}
	if !allowUnsigned {
		if err := verifyAuthenticode(absPath); err != nil {
			return fmt.Errorf("%w: %v", ErrWintunVerification, err)
		}
	}
	return nil
}

// TUNIsElevated reports whether the current Windows process holds Administrator privileges.
func TUNIsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// WintunEmbedded reports whether this binary bundles an embedded wintun.dll payload.
func WintunEmbedded() bool {
	_, _, ok := embeddedWintun()
	return ok
}

func defaultWintunExtractDir() (string, error) {
	if cfgDir, err := os.UserConfigDir(); err == nil && strings.TrimSpace(cfgDir) != "" {
		return filepath.Join(cfgDir, "WeSpeak", "wintun"), nil
	}
	if exe, err := os.Executable(); err == nil && strings.TrimSpace(exe) != "" {
		return filepath.Join(filepath.Dir(exe), "wintun"), nil
	}
	return "", errors.New("cannot resolve default directory for embedded wintun.dll")
}

func extractEmbeddedWintun(extractDir string) (string, string, error) {
	data, pinnedSHA, ok := embeddedWintun()
	if !ok {
		return "", "", fmt.Errorf("%w: no embedded wintun.dll in this build", ErrWintunVerification)
	}
	sum := sha256.Sum256(data)
	actualSHA := hex.EncodeToString(sum[:])
	if strings.TrimSpace(pinnedSHA) != "" {
		want, err := normalizeSHA256Hex(pinnedSHA)
		if err != nil {
			return "", "", fmt.Errorf("%w: embedded pin: %v", ErrWintunVerification, err)
		}
		if subtle.ConstantTimeCompare([]byte(actualSHA), []byte(want)) != 1 {
			return "", "", fmt.Errorf("%w: embedded wintun.dll SHA-256 mismatch (got %s, want %s)", ErrWintunVerification, actualSHA, want)
		}
	}

	baseDir := strings.TrimSpace(extractDir)
	if baseDir == "" {
		var err error
		baseDir, err = defaultWintunExtractDir()
		if err != nil {
			return "", "", fmt.Errorf("%w: %v", ErrWintunVerification, err)
		}
	}
	targetDir := filepath.Join(baseDir, actualSHA[:12])
	targetPath := filepath.Join(targetDir, "wintun.dll")
	if ensureRegularFile(targetPath) == nil {
		if existingSHA, err := fileSHA256Hex(targetPath); err == nil && subtle.ConstantTimeCompare([]byte(existingSHA), []byte(actualSHA)) == 1 {
			abs, absErr := filepath.Abs(targetPath)
			if absErr != nil {
				return targetPath, actualSHA, nil
			}
			return abs, actualSHA, nil
		}
	}

	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return "", "", fmt.Errorf("%w: create cache dir %q: %v", ErrWintunVerification, targetDir, err)
	}
	tmp, err := os.CreateTemp(targetDir, "wintun-*.tmp")
	if err != nil {
		return "", "", fmt.Errorf("%w: create temp file in %q: %v", ErrWintunVerification, targetDir, err)
	}
	tmpName := tmp.Name()
	cleanupTmp := true
	defer func() {
		if cleanupTmp {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("%w: write embedded wintun.dll: %v", ErrWintunVerification, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return "", "", fmt.Errorf("%w: sync embedded wintun.dll: %v", ErrWintunVerification, err)
	}
	if err := tmp.Close(); err != nil {
		return "", "", fmt.Errorf("%w: close embedded wintun.dll: %v", ErrWintunVerification, err)
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, targetPath); err != nil {
		// On Windows, Rename fails if targetPath exists with mismatched bytes or lock; retry once after removing.
		if remErr := os.Remove(targetPath); remErr == nil {
			err = os.Rename(tmpName, targetPath)
		}
		if err != nil {
			return "", "", fmt.Errorf("%w: install embedded wintun.dll to %q: %v", ErrWintunVerification, targetPath, err)
		}
	}
	cleanupTmp = false
	abs, absErr := filepath.Abs(targetPath)
	if absErr != nil {
		return targetPath, actualSHA, nil
	}
	return abs, actualSHA, nil
}

func resolveWintunPathForConfig(cfg TUNConfig) (absPath, expectedSHA string, usedEmbedded bool, err error) {
	if strings.TrimSpace(cfg.WintunPath) != "" {
		abs, err := resolveWintunPath(cfg.WintunPath)
		return abs, cfg.WintunSHA256, false, err
	}
	if WintunEmbedded() {
		abs, embeddedSHA, err := extractEmbeddedWintun(cfg.ExtractDir)
		if err != nil {
			return "", "", true, err
		}
		if strings.TrimSpace(cfg.WintunSHA256) != "" {
			want, nerr := normalizeSHA256Hex(cfg.WintunSHA256)
			if nerr != nil {
				return "", "", true, fmt.Errorf("%w: %v", ErrWintunVerification, nerr)
			}
			if subtle.ConstantTimeCompare([]byte(embeddedSHA), []byte(want)) != 1 {
				return "", "", true, fmt.Errorf("%w: embedded wintun.dll SHA-256 mismatch (got %s, want %s)", ErrWintunVerification, embeddedSHA, want)
			}
		}
		return abs, embeddedSHA, true, nil
	}
	abs, err := resolveWintunPath("")
	return abs, cfg.WintunSHA256, false, err
}

// InspectWintun checks process elevation, locates (or extracts if embedded) wintun.dll,
// computes its SHA-256 digest, and verifies Authenticode signature status without loading the DLL.
func InspectWintun(cfg TUNConfig) WintunInfo {
	info := WintunInfo{
		Elevated: TUNIsElevated(),
		Embedded: WintunEmbedded(),
	}
	absPath, expectedSHA, usedEmbedded, err := resolveWintunPathForConfig(cfg)
	info.Embedded = usedEmbedded || info.Embedded
	if err != nil {
		info.Error = err.Error()
		return info
	}
	info.Path = absPath
	gotSHA, err := fileSHA256Hex(absPath)
	if err != nil {
		info.Error = fmt.Errorf("%w: hash %q: %v", ErrWintunVerification, absPath, err).Error()
		return info
	}
	info.SHA256 = gotSHA
	if strings.TrimSpace(expectedSHA) != "" {
		want, nerr := normalizeSHA256Hex(expectedSHA)
		if nerr != nil {
			info.Error = fmt.Errorf("%w: %v", ErrWintunVerification, nerr).Error()
			return info
		}
		if subtle.ConstantTimeCompare([]byte(gotSHA), []byte(want)) != 1 {
			info.Error = fmt.Errorf("%w: SHA-256 mismatch for %q (got %s, want %s)", ErrWintunVerification, absPath, gotSHA, want).Error()
			return info
		}
	}
	authErr := verifyAuthenticode(absPath)
	info.AuthenticodeValid = authErr == nil
	if authErr != nil && !cfg.AllowUnsignedWintun {
		info.Error = fmt.Errorf("%w: %v", ErrWintunVerification, authErr).Error()
	}
	return info
}

func loadWintun(cfg TUNConfig) (*wintunLib, error) {
	absPath, expectedSHA, _, err := resolveWintunPathForConfig(cfg)
	if err != nil {
		return nil, err
	}
	if err := verifyWintunDLL(absPath, expectedSHA, cfg.AllowUnsignedWintun); err != nil {
		return nil, err
	}
	if cfg.AllowUnsignedWintun && strings.TrimSpace(expectedSHA) == "" && cfg.OnLog != nil {
		cfg.OnLog("[vlan-tun] WARNING: loading wintun.dll without Authenticode check or SHA-256 pin: %s", absPath)
	}

	dll, err := windows.LoadLibraryEx(absPath, 0, wintunLoadFlags)
	if err != nil {
		return nil, fmt.Errorf("vlan: LoadLibraryEx(%q): %w", absPath, err)
	}
	lib := &wintunLib{dll: dll, path: absPath}
	fail := func(name string, err error) (*wintunLib, error) {
		_ = lib.close()
		return nil, fmt.Errorf("vlan: resolve %s in %q: %w", name, absPath, err)
	}

	procs := []struct {
		name string
		dst  *uintptr
	}{
		{"WintunCreateAdapter", &lib.createAdapter},
		{"WintunOpenAdapter", &lib.openAdapter},
		{"WintunCloseAdapter", &lib.closeAdapter},
		{"WintunGetAdapterLUID", &lib.getAdapterLUID},
		{"WintunGetRunningDriverVersion", &lib.getRunningDriverVersion},
		{"WintunSetLogger", &lib.setLogger},
		{"WintunStartSession", &lib.startSession},
		{"WintunEndSession", &lib.endSession},
		{"WintunGetReadWaitEvent", &lib.getReadWaitEvent},
		{"WintunReceivePacket", &lib.receivePacket},
		{"WintunReleaseReceivePacket", &lib.releaseReceivePacket},
		{"WintunAllocateSendPacket", &lib.allocateSendPacket},
		{"WintunSendPacket", &lib.sendPacket},
	}
	for _, p := range procs {
		addr, err := windows.GetProcAddress(dll, p.name)
		if err != nil || addr == 0 {
			if err == nil {
				err = errors.New("procedure address is null")
			}
			return fail(p.name, err)
		}
		*p.dst = addr
	}
	lib.onLog = cfg.OnLog
	lib.installLogger()
	return lib, nil
}

func (l *wintunLib) installLogger() {
	if l == nil || l.setLogger == 0 {
		return
	}
	wintunLoggerMu.Lock()
	wintunLoggerSink = func(level int, msg string) {
		lvl := "INFO"
		switch level {
		case wintunLogWarn:
			lvl = "WARN"
		case wintunLogErr:
			lvl = "ERR"
		}
		line := fmt.Sprintf("%s: %s", lvl, msg)
		l.logMu.Lock()
		l.logs = append(l.logs, line)
		if len(l.logs) > wintunLogCap {
			l.logs = append([]string(nil), l.logs[len(l.logs)-wintunLogCap:]...)
		}
		l.logMu.Unlock()
		if l.onLog != nil && level >= wintunLogWarn {
			l.onLog("[vlan-tun] wintun %s", line)
		}
	}
	wintunLoggerMu.Unlock()
	_, _, _ = syscall.SyscallN(l.setLogger, ensureWintunLoggerCallback())
}

func (l *wintunLib) resetLogs() {
	l.logMu.Lock()
	l.logs = nil
	l.logMu.Unlock()
}

func (l *wintunLib) lastLogsSummary() string {
	l.logMu.Lock()
	defer l.logMu.Unlock()
	if len(l.logs) == 0 {
		return ""
	}
	return strings.Join(l.logs, " | ")
}

func (l *wintunLib) close() error {
	if l == nil || l.dll == 0 {
		return nil
	}
	if l.setLogger != 0 {
		_, _, _ = syscall.SyscallN(l.setLogger, 0)
	}
	wintunLoggerMu.Lock()
	wintunLoggerSink = nil
	wintunLoggerMu.Unlock()
	err := windows.FreeLibrary(l.dll)
	l.dll = 0
	return err
}

func (l *wintunLib) create(name, tunnelType string, guid *windows.GUID) (uintptr, error) {
	l.resetLogs()
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return 0, err
	}
	typePtr, err := windows.UTF16PtrFromString(tunnelType)
	if err != nil {
		return 0, err
	}
	var guidPtr uintptr
	if guid != nil {
		guidPtr = uintptr(unsafe.Pointer(guid))
	}
	r1, _, errno := syscall.SyscallN(l.createAdapter, uintptr(unsafe.Pointer(namePtr)), uintptr(unsafe.Pointer(typePtr)), guidPtr)
	if r1 == 0 {
		detail := l.lastLogsSummary()
		var baseErr error = errors.New("WintunCreateAdapter returned NULL")
		if errno != 0 {
			baseErr = errno
		}
		if detail != "" {
			return 0, fmt.Errorf("%w (%s)", baseErr, detail)
		}
		return 0, baseErr
	}
	return r1, nil
}

func (l *wintunLib) closeAdapterHandle(adapter uintptr) {
	if adapter != 0 {
		_, _, _ = syscall.SyscallN(l.closeAdapter, adapter)
	}
}

func (l *wintunLib) adapterLUID(adapter uintptr) uint64 {
	var luid uint64
	_, _, _ = syscall.SyscallN(l.getAdapterLUID, adapter, uintptr(unsafe.Pointer(&luid)))
	return luid
}

func (l *wintunLib) runningDriverVersion() uint32 {
	r1, _, _ := syscall.SyscallN(l.getRunningDriverVersion)
	return uint32(r1)
}

func (l *wintunLib) startSessionHandle(adapter uintptr, capacity uint32) (uintptr, error) {
	l.resetLogs()
	r1, _, errno := syscall.SyscallN(l.startSession, adapter, uintptr(capacity))
	if r1 == 0 {
		detail := l.lastLogsSummary()
		var baseErr error = errors.New("WintunStartSession returned NULL")
		if errno != 0 {
			baseErr = errno
		}
		if detail != "" {
			return 0, fmt.Errorf("%w (%s)", baseErr, detail)
		}
		return 0, baseErr
	}
	return r1, nil
}

func (l *wintunLib) endSessionHandle(session uintptr) {
	if session != 0 {
		_, _, _ = syscall.SyscallN(l.endSession, session)
	}
}

func (l *wintunLib) readWaitEvent(session uintptr) windows.Handle {
	r1, _, _ := syscall.SyscallN(l.getReadWaitEvent, session)
	return windows.Handle(r1)
}

func (l *wintunLib) recvPacket(session uintptr) (uintptr, uint32, error) {
	var pktSize uint32
	r1, _, errno := syscall.SyscallN(l.receivePacket, session, uintptr(unsafe.Pointer(&pktSize)))
	if r1 == 0 {
		if errno != 0 {
			return 0, 0, errno
		}
		return 0, 0, errors.New("WintunReceivePacket failed")
	}
	return r1, pktSize, nil
}

func (l *wintunLib) releasePacket(session, pktPtr uintptr) {
	_, _, _ = syscall.SyscallN(l.releaseReceivePacket, session, pktPtr)
}

func (l *wintunLib) allocSendPacket(session uintptr, size uint32) (uintptr, error) {
	r1, _, errno := syscall.SyscallN(l.allocateSendPacket, session, uintptr(size))
	if r1 == 0 {
		if errno != 0 {
			return 0, errno
		}
		return 0, errors.New("WintunAllocateSendPacket failed")
	}
	return r1, nil
}

func (l *wintunLib) submitSendPacket(session, pktPtr uintptr) {
	_, _, _ = syscall.SyscallN(l.sendPacket, session, pktPtr)
}
