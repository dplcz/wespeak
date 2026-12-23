//go:build !windows && (!linux || android || ohos)

package btaudio

import "context"

type stubBackend struct{}

// NewSystemBackend returns a placeholder backend on unsupported platforms that reports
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
