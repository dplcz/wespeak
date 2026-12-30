//go:build windows && (amd64 || arm64)

package screenshare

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
	"unsafe"

	"golang.org/x/sys/windows"
)

const openH264LoadFlags = windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR | windows.LOAD_LIBRARY_SEARCH_SYSTEM32

var (
	// ErrOpenH264Verification indicates a user-supplied openh264 DLL failed path, SHA-256, or Authenticode checks.
	ErrOpenH264Verification = errors.New("screenshare: openh264 DLL verification failed")
)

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

// VerifyOpenH264DLL validates a user-supplied official Cisco openh264 DLL before any dynamic load:
// regular file check, mandatory SHA-256 pinning, and WinVerifyTrustEx Authenticode verification.
// Automatic downloading is intentionally unsupported.
func VerifyOpenH264DLL(dllPath, expectedSHA256 string) error {
	dllPath = strings.TrimSpace(dllPath)
	if dllPath == "" {
		return fmt.Errorf("%w: empty DLL path", ErrOpenH264Verification)
	}
	want, err := normalizeSHA256Hex(expectedSHA256)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOpenH264Verification, err)
	}
	abs, err := filepath.Abs(dllPath)
	if err != nil {
		return fmt.Errorf("%w: resolve path: %v", ErrOpenH264Verification, err)
	}
	st, err := os.Stat(abs)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOpenH264Verification, err)
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a regular file", ErrOpenH264Verification, abs)
	}
	got, err := fileSHA256Hex(abs)
	if err != nil {
		return fmt.Errorf("%w: hash file: %v", ErrOpenH264Verification, err)
	}
	if subtle.ConstantTimeCompare([]byte(got), []byte(want)) != 1 {
		return fmt.Errorf("%w: SHA-256 mismatch", ErrOpenH264Verification)
	}
	if err := verifyAuthenticode(abs); err != nil {
		return fmt.Errorf("%w: %v", ErrOpenH264Verification, err)
	}
	// Verify safe DLL search-path loading only when requested explicitly.
	_ = openH264LoadFlags
	return nil
}
