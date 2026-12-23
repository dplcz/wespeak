package voice

import (
	"runtime"

	"ts3client/voice/pipeline"
)

// EchoCancellationSupported excludes mobile platforms, which may already
// process capture with a system-provided acoustic echo canceller.
func EchoCancellationSupported() bool {
	switch runtime.GOOS {
	case "windows", "linux", "darwin":
		return true
	}
	return false
}

// SetEchoCancellation switches the live capture and playback paths together.
// Reapplying unrelated settings must preserve the learned acoustic path.
func (e *Engine) SetEchoCancellation(enabled bool) {
	if !enabled || !EchoCancellationSupported() {
		e.echo.Store(nil)
		return
	}
	if e.echo.Load() == nil {
		e.echo.CompareAndSwap(nil, pipeline.NewEchoCanceller())
	}
}

// EchoCancellation reports the effective software AEC setting.
func (e *Engine) EchoCancellation() bool { return e.echo.Load() != nil }

// Replace the filter on device or session changes. Any in-flight work on
// the old streams then updates the retired reference history only.
func (e *Engine) resetEcho() {
	if old := e.echo.Load(); old != nil {
		e.echo.CompareAndSwap(old, pipeline.NewEchoCanceller())
	}
}
