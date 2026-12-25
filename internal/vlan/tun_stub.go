//go:build (!windows || !experimental_vlan || (!amd64 && !arm64)) && !android && !ios

package vlan

// TUNSupported reports whether this binary was built with Windows Wintun L3 TUN support.
func TUNSupported() bool { return false }

// OpenTUN returns ErrTUNUnsupported on non-Windows, non-64-bit, or default builds
// without -tags experimental_vlan.
func OpenTUN(_ TUNConfig) (TUNDevice, error) {
	return nil, ErrTUNUnsupported
}
