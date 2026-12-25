//go:build windows && experimental_vlan && (amd64 || arm64)

package vlan

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const wintunLoadFlags = windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | windows.LOAD_LIBRARY_SEARCH_SYSTEM32

type wintunLib struct {
	dll windows.Handle

	createAdapter           uintptr
	openAdapter             uintptr
	closeAdapter            uintptr
	getAdapterLUID          uintptr
	getRunningDriverVersion uintptr
	startSession            uintptr
	endSession              uintptr
	getReadWaitEvent        uintptr
	receivePacket           uintptr
	releaseReceivePacket    uintptr
	allocateSendPacket      uintptr
	sendPacket              uintptr
	path                    string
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

func loadWintun(cfg TUNConfig) (*wintunLib, error) {
	absPath, err := resolveWintunPath(cfg.WintunPath)
	if err != nil {
		return nil, err
	}
	if err := verifyWintunDLL(absPath, cfg.WintunSHA256, cfg.AllowUnsignedWintun); err != nil {
		return nil, err
	}
	if cfg.AllowUnsignedWintun && strings.TrimSpace(cfg.WintunSHA256) == "" && cfg.OnLog != nil {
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
	return lib, nil
}

func (l *wintunLib) close() error {
	if l == nil || l.dll == 0 {
		return nil
	}
	err := windows.FreeLibrary(l.dll)
	l.dll = 0
	return err
}

func (l *wintunLib) create(name, tunnelType string, guid *windows.GUID) (uintptr, error) {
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
		if errno != 0 {
			return 0, errno
		}
		return 0, errors.New("WintunCreateAdapter returned NULL")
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
	r1, _, errno := syscall.SyscallN(l.startSession, adapter, uintptr(capacity))
	if r1 == 0 {
		if errno != 0 {
			return 0, errno
		}
		return 0, errors.New("WintunStartSession returned NULL")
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
