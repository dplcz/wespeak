//go:build windows && experimental_vlan && (amd64 || arm64)

package vlan

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

func TestWindowsIPHelperStructLayouts(t *testing.T) {
	if got := unsafe.Sizeof(mibUnicastIPAddressRow{}); got != 80 {
		t.Fatalf("mibUnicastIPAddressRow size = %d, want 80", got)
	}
	if got := unsafe.Offsetof(mibUnicastIPAddressRow{}.InterfaceLUID); got != 32 {
		t.Fatalf("InterfaceLUID offset = %d, want 32", got)
	}
	if got := unsafe.Offsetof(mibUnicastIPAddressRow{}.OnLinkPrefixLength); got != 60 {
		t.Fatalf("OnLinkPrefixLength offset = %d, want 60", got)
	}
	if got := unsafe.Offsetof(mibUnicastIPAddressRow{}.DadState); got != 64 {
		t.Fatalf("DadState offset = %d, want 64", got)
	}
	if got := unsafe.Offsetof(mibUnicastIPAddressRow{}.CreationTimeStamp); got != 72 {
		t.Fatalf("CreationTimeStamp offset = %d, want 72", got)
	}

	if got := unsafe.Sizeof(mibIPInterfaceRow{}); got != 176 {
		t.Fatalf("mibIPInterfaceRow size = %d, want 176", got)
	}
	if got := unsafe.Offsetof(mibIPInterfaceRow{}.InterfaceLUID); got != 8 {
		t.Fatalf("InterfaceLUID offset = %d, want 8", got)
	}
	if got := unsafe.Offsetof(mibIPInterfaceRow{}.SitePrefixLength); got != 144 {
		t.Fatalf("SitePrefixLength offset = %d, want 144", got)
	}
	if got := unsafe.Offsetof(mibIPInterfaceRow{}.Metric); got != 148 {
		t.Fatalf("Metric offset = %d, want 148", got)
	}
	if got := unsafe.Offsetof(mibIPInterfaceRow{}.NlMTU); got != 152 {
		t.Fatalf("NlMTU offset = %d, want 152", got)
	}
	if got := unsafe.Offsetof(mibIPInterfaceRow{}.DisableDefaultRoutes); got != 172 {
		t.Fatalf("DisableDefaultRoutes offset = %d, want 172", got)
	}
}

func TestDeterministicAdapterGUID(t *testing.T) {
	a1 := deterministicAdapterGUID("WeSpeakVLAN")
	a2 := deterministicAdapterGUID("WeSpeakVLAN")
	b := deterministicAdapterGUID("WeSpeakVLAN-Alt")
	if a1 != a2 {
		t.Fatalf("GUID not deterministic: %+v != %+v", a1, a2)
	}
	if a1 == b {
		t.Fatal("distinct adapter names produced identical GUID")
	}
	if (a1.Data3 & 0xF000) != 0x4000 {
		t.Fatalf("expected UUID v4 version nibble, got 0x%04X", a1.Data3)
	}
	if (a1.Data4[0] & 0xC0) != 0x80 {
		t.Fatalf("expected RFC 4122 variant bits, got 0x%02X", a1.Data4[0])
	}
}

func TestVerifyWintunDLLAndPathChecks(t *testing.T) {
	dir := t.TempDir()
	dummy := filepath.Join(dir, "wintun.dll")
	data := []byte("not-a-signed-pe-binary")
	if err := os.WriteFile(dummy, data, 0o600); err != nil {
		t.Fatalf("write dummy: %v", err)
	}
	sum := sha256.Sum256(data)
	wantHex := hex.EncodeToString(sum[:])

	if _, err := resolveWintunPath(dir); !errors.Is(err, ErrWintunVerification) {
		t.Fatalf("expected directory path rejected, got %v", err)
	}
	if _, err := resolveWintunPath(filepath.Join(dir, "missing.dll")); !errors.Is(err, ErrWintunVerification) {
		t.Fatalf("expected missing path rejected, got %v", err)
	}
	if err := verifyWintunDLL(dummy, "SHA256:"+wantHex, true); err != nil {
		t.Fatalf("expected matching SHA-256 with allowUnsigned=true to pass, got %v", err)
	}
	if err := verifyWintunDLL(dummy, "0000000000000000000000000000000000000000000000000000000000000000", true); !errors.Is(err, ErrWintunVerification) {
		t.Fatalf("expected SHA-256 mismatch rejected, got %v", err)
	}
	if err := verifyWintunDLL(dummy, wantHex, false); !errors.Is(err, ErrWintunVerification) {
		t.Fatalf("expected unsigned dummy binary rejected by WinVerifyTrustEx, got %v", err)
	}

	info := InspectWintun(TUNConfig{WintunPath: dummy, WintunSHA256: wantHex, AllowUnsignedWintun: false})
	if info.SHA256 != wantHex || info.AuthenticodeValid || info.Error == "" {
		t.Fatalf("unexpected InspectWintun(unsigned) result: %+v", info)
	}
	infoAllow := InspectWintun(TUNConfig{WintunPath: dummy, WintunSHA256: wantHex, AllowUnsignedWintun: true})
	if infoAllow.SHA256 != wantHex || infoAllow.Error != "" {
		t.Fatalf("unexpected InspectWintun(allowUnsigned) result: %+v", infoAllow)
	}
}

func TestUnmanagedMemoryCopyHelpers(t *testing.T) {
	src := []byte("wespeak-wintun-ring-buffer-test")
	backing := make([]byte, len(src))
	dst := make([]byte, len(src))
	copyToUnmanaged(uintptr(unsafe.Pointer(&backing[0])), src)
	copyFromUnmanaged(dst, uintptr(unsafe.Pointer(&backing[0])), len(src))
	if string(dst) != string(src) {
		t.Fatalf("got %q, want %q", string(dst), string(src))
	}
}

func TestClampWindowsIPv4MTU(t *testing.T) {
	if got := clampWindowsIPv4MTU(440); got != 576 {
		t.Fatalf("clampWindowsIPv4MTU(440) = %d, want 576", got)
	}
	if got := clampWindowsIPv4MTU(576); got != 576 {
		t.Fatalf("clampWindowsIPv4MTU(576) = %d, want 576", got)
	}
	if got := clampWindowsIPv4MTU(1280); got != 1280 {
		t.Fatalf("clampWindowsIPv4MTU(1280) = %d, want 1280", got)
	}
}
