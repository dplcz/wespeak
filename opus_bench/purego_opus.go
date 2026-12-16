package opus_bench

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/ebitengine/purego"
)

const (
	OpusApplicationVoIP               = 2048
	OpusApplicationAudio              = 2049
	OpusApplicationRestrictedLowDelay = 2051
)

var (
	libOnce sync.Once
	libErr  error

	cOpusEncoderCreate  func(fs int32, channels int32, application int32, errPtr *int32) uintptr
	cOpusEncode         func(st uintptr, pcm *int16, frameSize int32, data *byte, maxDataBytes int32) int32
	cOpusEncoderDestroy func(st uintptr)

	cOpusDecoderCreate  func(fs int32, channels int32, errPtr *int32) uintptr
	cOpusDecode         func(st uintptr, data *byte, length int32, pcm *int16, frameSize int32, decodeFEC int32) int32
	cOpusDecoderDestroy func(st uintptr)
)

func bindProc(handle syscall.Handle, fnPtr any, name string) error {
	addr, err := syscall.GetProcAddress(handle, name)
	if err != nil {
		return fmt.Errorf("GetProcAddress(%s): %w", name, err)
	}
	purego.RegisterFunc(fnPtr, addr)
	return nil
}

func initLibOpus() error {
	libOnce.Do(func() {
		var candidates []string
		if custom := os.Getenv("OPUS_DLL_PATH"); custom != "" {
			candidates = append(candidates, custom)
		}
		if wd, err := os.Getwd(); err == nil {
			candidates = append(candidates,
				filepath.Join(wd, "opus.dll"),
				filepath.Join(wd, "libopus-0.dll"),
				filepath.Join(wd, "libopus.dll"),
			)
		}
		candidates = append(candidates,
			"opus.dll",
			"libopus-0.dll",
			"libopus.dll",
			`C:\msys64\ucrt64\bin\libopus-0.dll`,
			`C:\msys64\mingw64\bin\libopus-0.dll`,
		)

		var handle syscall.Handle
		var lastErr error
		for _, path := range candidates {
			h, err := syscall.LoadLibrary(path)
			if err == nil {
				handle = h
				break
			}
			lastErr = err
		}
		if handle == 0 {
			libErr = fmt.Errorf("failed to LoadLibrary libopus (tried %v): %w", candidates, lastErr)
			return
		}

		procs := []struct {
			fnPtr any
			name  string
		}{
			{&cOpusEncoderCreate, "opus_encoder_create"},
			{&cOpusEncode, "opus_encode"},
			{&cOpusEncoderDestroy, "opus_encoder_destroy"},
			{&cOpusDecoderCreate, "opus_decoder_create"},
			{&cOpusDecode, "opus_decode"},
			{&cOpusDecoderDestroy, "opus_decoder_destroy"},
		}
		for _, p := range procs {
			if err := bindProc(handle, p.fnPtr, p.name); err != nil {
				libErr = err
				return
			}
		}
	})
	return libErr
}

type PuregoEncoder struct {
	ptr uintptr
}

func NewPuregoEncoder(sampleRate, channels, application int) (*PuregoEncoder, error) {
	if err := initLibOpus(); err != nil {
		return nil, err
	}
	var errCode int32
	ptr := cOpusEncoderCreate(int32(sampleRate), int32(channels), int32(application), &errCode)
	if ptr == 0 || errCode != 0 {
		return nil, fmt.Errorf("opus_encoder_create failed: code=%d", errCode)
	}
	return &PuregoEncoder{ptr: ptr}, nil
}

func (e *PuregoEncoder) Encode(pcm []int16, frameSize int, dst []byte) (int, error) {
	n := cOpusEncode(e.ptr, &pcm[0], int32(frameSize), &dst[0], int32(len(dst)))
	if n < 0 {
		return 0, fmt.Errorf("opus_encode failed: code=%d", n)
	}
	return int(n), nil
}

func (e *PuregoEncoder) Close() {
	if e.ptr != 0 {
		cOpusEncoderDestroy(e.ptr)
		e.ptr = 0
	}
}

type PuregoDecoder struct {
	ptr uintptr
}

func NewPuregoDecoder(sampleRate, channels int) (*PuregoDecoder, error) {
	if err := initLibOpus(); err != nil {
		return nil, err
	}
	var errCode int32
	ptr := cOpusDecoderCreate(int32(sampleRate), int32(channels), &errCode)
	if ptr == 0 || errCode != 0 {
		return nil, fmt.Errorf("opus_decoder_create failed: code=%d", errCode)
	}
	return &PuregoDecoder{ptr: ptr}, nil
}

func (d *PuregoDecoder) Decode(packet []byte, pcm []int16, frameSize int) (int, error) {
	n := cOpusDecode(d.ptr, &packet[0], int32(len(packet)), &pcm[0], int32(frameSize), 0)
	if n < 0 {
		return 0, fmt.Errorf("opus_decode failed: code=%d", n)
	}
	return int(n), nil
}

func (d *PuregoDecoder) Close() {
	if d.ptr != 0 {
		cOpusDecoderDestroy(d.ptr)
		d.ptr = 0
	}
}
