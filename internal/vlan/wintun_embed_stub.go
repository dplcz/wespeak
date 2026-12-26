//go:build !(windows && experimental_vlan && embed_wintun && (amd64 || arm64))

package vlan

func embeddedWintun() ([]byte, string, bool) {
	return nil, "", false
}
