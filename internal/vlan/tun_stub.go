//go:build (!windows || !experimental_vlan || (!amd64 && !arm64)) && !android && !ios

package vlan

// TUNSupported reports whether this binary was built with Windows Wintun L3 TUN support.
func TUNSupported() bool { return false }

// TUNIsElevated reports whether the current process holds Administrator privileges for Wintun.
func TUNIsElevated() bool { return false }

// WintunEmbedded reports whether this binary bundles an embedded wintun.dll payload.
func WintunEmbedded() bool { return false }

// InspectWintun returns an unsupported pre-flight report on builds without Wintun support.
func InspectWintun(_ TUNConfig) WintunInfo {
	return WintunInfo{
		Elevated: false,
		Embedded: false,
		Error:    ErrTUNUnsupported.Error(),
	}
}

// OpenTUN returns ErrTUNUnsupported on non-Windows, non-64-bit, or default builds
// without -tags experimental_vlan.
func OpenTUN(_ TUNConfig) (TUNDevice, error) {
	return nil, ErrTUNUnsupported
}
