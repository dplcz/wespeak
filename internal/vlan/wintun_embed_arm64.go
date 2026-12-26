//go:build windows && experimental_vlan && embed_wintun && arm64

package vlan

import _ "embed"

//go:embed embedded/wintun_arm64.dll
var embeddedWintunDLL []byte

// embeddedWintunSHA256 may be pinned at build time via:
// -ldflags "-X ts3client/internal/vlan.embeddedWintunSHA256=<hex>"
var embeddedWintunSHA256 string

func embeddedWintun() ([]byte, string, bool) {
	if len(embeddedWintunDLL) == 0 {
		return nil, "", false
	}
	return embeddedWintunDLL, embeddedWintunSHA256, true
}
