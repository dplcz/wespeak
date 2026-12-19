//go:build !windows

package btaudio

import "context"

type stubBackend struct{}

// NewSystemBackend returns a non-Windows placeholder backend that reports
// Supported() == false and returns ErrUnsupported for device operations.
func NewSystemBackend() Backend {
	return &stubBackend{}
}

func (*stubBackend) Supported() bool {
	return false
}

func (*stubBackend) ListDevices(context.Context) ([]Device, error) {
	return nil, ErrUnsupported
}

func (*stubBackend) Connect(context.Context, string, ConnectOptions) (Session, error) {
	return nil, ErrUnsupported
}

func (*stubBackend) Close() error {
	return nil
}
