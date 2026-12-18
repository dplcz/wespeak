//go:build !windows

package btaudio

import "context"

type stubBackend struct{}

func newPlatformBackend() Backend {
	return &stubBackend{}
}

func (s *stubBackend) Supported() bool {
	return false
}

func (s *stubBackend) ListDevices(context.Context) ([]Device, error) {
	return nil, ErrUnsupported
}

func (s *stubBackend) Connect(context.Context, string, ConnectOptions) (Session, error) {
	return nil, ErrUnsupported
}

func (s *stubBackend) Close() error {
	return nil
}
