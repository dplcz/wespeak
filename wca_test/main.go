//go:build windows

package main

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"
	"unsafe"

	"github.com/go-ole/go-ole"
	"github.com/moutend/go-wca/pkg/wca"
)

const (
	targetSampleRate    = 48000
	targetChannels      = 1
	targetBitsPerSample = 32
	waveFormatIEEEFloat = 0x0003 // WAVE_FORMAT_IEEE_FLOAT
	recordSeconds       = 5
)

// 构造 48kHz / 单声道 / float32 格式（天然对齐 thesyncim/gopus）
func makeVoiceWaveFormat() *wca.WAVEFORMATEX {
	blockAlign := uint16(targetChannels * targetBitsPerSample / 8) // 4 bytes
	return &wca.WAVEFORMATEX{
		WFormatTag:      waveFormatIEEEFloat,
		NChannels:       targetChannels,
		NSamplesPerSec:  targetSampleRate,
		NAvgBytesPerSec: uint32(targetSampleRate) * uint32(blockAlign),
		NBlockAlign:     blockAlign,
		WBitsPerSample:  targetBitsPerSample,
		CbSize:          0,
	}
}

func main() {
	// Windows COM (STA) 必须绑定固定 OS 线程，防止 goroutine 跨线程调度导致调用失败
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if err := ole.CoInitializeEx(0, ole.COINIT_APARTMENTTHREADED); err != nil {
		panic(fmt.Errorf("CoInitializeEx 失败: %w", err))
	}
	defer ole.CoUninitialize()

	var mmde *wca.IMMDeviceEnumerator
	if err := wca.CoCreateInstance(
		wca.CLSID_MMDeviceEnumerator,
		0,
		wca.CLSCTX_ALL,
		wca.IID_IMMDeviceEnumerator,
		&mmde,
	); err != nil {
		panic(fmt.Errorf("创建 IMMDeviceEnumerator 失败: %w", err))
	}
	defer mmde.Release()

	// 1. 枚举活跃音频设备
	fmt.Println("=== 1. 枚举当前系统活跃音频设备 ===")
	listDevices(mmde, wca.ECapture, "麦克风 (Capture)")
	listDevices(mmde, wca.ERender, "扬声器 (Render)")

	// 2. 麦克风采集 5 秒
	fmt.Printf("\n=== 2. 开始录音 %d 秒（请对着默认麦克风说话）===\n", recordSeconds)
	recorded, err := captureAudio(mmde, time.Duration(recordSeconds)*time.Second)
	if err != nil {
		panic(fmt.Errorf("录音失败: %w", err))
	}
	fmt.Printf("\n录音完成：共采集 %d 个采样点（约 %.2f 秒）\n",
		len(recorded), float64(len(recorded))/float64(targetSampleRate))

	// 3. 扬声器回放
	fmt.Println("\n=== 3. 开始回放刚才录制的音频 ===")
	if err := renderAudio(mmde, recorded); err != nil {
		panic(fmt.Errorf("回放失败: %w", err))
	}
	fmt.Println("回放完成，测试结束。")
}

// 枚举设备友好名称
func listDevices(mmde *wca.IMMDeviceEnumerator, dataFlow uint32, title string) {
	fmt.Printf("\n[%s]\n", title)
	var dc *wca.IMMDeviceCollection
	if err := mmde.EnumAudioEndpoints(dataFlow, wca.DEVICE_STATE_ACTIVE, &dc); err != nil {
		fmt.Printf("  枚举失败: %v\n", err)
		return
	}
	defer dc.Release()

	var count uint32
	if err := dc.GetCount(&count); err != nil {
		fmt.Printf("  获取设备数量失败: %v\n", err)
		return
	}
	for i := uint32(0); i < count; i++ {
		var dev *wca.IMMDevice
		if err := dc.Item(i, &dev); err != nil {
			continue
		}
		name := getDeviceFriendlyName(dev)
		fmt.Printf("  #%d: %s\n", i, name)
		dev.Release()
	}
}

func getDeviceFriendlyName(dev *wca.IMMDevice) string {
	var ps *wca.IPropertyStore
	if err := dev.OpenPropertyStore(wca.STGM_READ, &ps); err != nil {
		return "(无法读取名称)"
	}
	defer ps.Release()

	var pv wca.PROPVARIANT
	if err := ps.GetValue(&wca.PKEY_Device_FriendlyName, &pv); err != nil {
		return "(无法获取 FriendlyName)"
	}
	return pv.String()
}

// WASAPI 事件驱动采集（自动重采样至 48kHz 单声道 float32）
func captureAudio(mmde *wca.IMMDeviceEnumerator, duration time.Duration) ([]float32, error) {
	var mmd *wca.IMMDevice
	// 语音通话软件也可用 wca.ECommunications 获取“默认通信设备”
	if err := mmde.GetDefaultAudioEndpoint(wca.ECapture, wca.EConsole, &mmd); err != nil {
		return nil, fmt.Errorf("GetDefaultAudioEndpoint(Capture): %w", err)
	}
	defer mmd.Release()
	fmt.Printf("使用麦克风: %s\n", getDeviceFriendlyName(mmd))

	var ac *wca.IAudioClient
	if err := mmd.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &ac); err != nil {
		return nil, fmt.Errorf("Activate(IAudioClient): %w", err)
	}
	defer ac.Release()

	// 打印声卡硬件原生混音格式，观察与 48kHz 单声道的差异
	var mixWfx *wca.WAVEFORMATEX
	if err := ac.GetMixFormat(&mixWfx); err == nil && mixWfx != nil {
		fmt.Printf("声卡原生格式: %d Hz, %d ch, %d bit -> 将由 WASAPI 自动转为 %d Hz, %d ch, float32\n",
			mixWfx.NSamplesPerSec, mixWfx.NChannels, mixWfx.WBitsPerSample,
			targetSampleRate, targetChannels)
		ole.CoTaskMemFree(uintptr(unsafe.Pointer(mixWfx)))
	}

	var defaultPeriod, minPeriod wca.REFERENCE_TIME
	if err := ac.GetDevicePeriod(&defaultPeriod, &minPeriod); err != nil {
		return nil, fmt.Errorf("GetDevicePeriod: %w", err)
	}
	fmt.Printf("声卡默认周期: %.2f ms | 最小周期: %.2f ms\n",
		float64(defaultPeriod)/10000.0, float64(minPeriod)/10000.0)

	streamFlags := uint32(
		wca.AUDCLNT_STREAMFLAGS_EVENTCALLBACK |
			wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM |
			wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY,
	)
	wfx := makeVoiceWaveFormat()
	if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, streamFlags, defaultPeriod, 0, wfx, nil); err != nil {
		return nil, fmt.Errorf("IAudioClient.Initialize(Capture): %w", err)
	}

	readyEvent := wca.CreateEventExA(0, 0, 0, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	defer wca.CloseHandle(readyEvent)
	if err := ac.SetEventHandle(readyEvent); err != nil {
		return nil, fmt.Errorf("SetEventHandle: %w", err)
	}

	var acc *wca.IAudioCaptureClient
	if err := ac.GetService(wca.IID_IAudioCaptureClient, &acc); err != nil {
		return nil, fmt.Errorf("GetService(IAudioCaptureClient): %w", err)
	}
	defer acc.Release()

	if err := ac.Start(); err != nil {
		return nil, fmt.Errorf("ac.Start: %w", err)
	}
	defer ac.Stop()

	targetSamples := int(duration.Seconds() * float64(targetSampleRate))
	pcm := make([]float32, 0, targetSamples+targetSampleRate)
	lastPrint := time.Now()
	callbacks := 0

	for len(pcm) < targetSamples {
		// 最多等 2 秒，避免声卡拔出时死等
		if dw := wca.WaitForSingleObject(readyEvent, 2000); dw != 0 {
			return nil, fmt.Errorf("等待采集事件异常/超时: code=%d", dw)
		}
		callbacks++

		for {
			var packetLength uint32
			if err := acc.GetNextPacketSize(&packetLength); err != nil {
				return nil, fmt.Errorf("GetNextPacketSize: %w", err)
			}
			if packetLength == 0 {
				break
			}

			var (
				data               *byte
				availableFrameSize uint32
				flags              uint32
				devicePosition     uint64
				qpcPosition        uint64
			)
			if err := acc.GetBuffer(&data, &availableFrameSize, &flags, &devicePosition, &qpcPosition); err != nil {
				return nil, fmt.Errorf("GetBuffer: %w", err)
			}

			var chunk []float32
			if flags&wca.AUDCLNT_BUFFERFLAGS_SILENT != 0 || data == nil {
				chunk = make([]float32, availableFrameSize)
				pcm = append(pcm, chunk...)
			} else {
				chunk = unsafe.Slice((*float32)(unsafe.Pointer(data)), availableFrameSize)
				pcm = append(pcm, chunk...)
			}

			if err := acc.ReleaseBuffer(availableFrameSize); err != nil {
				return nil, fmt.Errorf("ReleaseBuffer: %w", err)
			}

			// 每 100ms 刷新一次实时音量条
			if time.Since(lastPrint) >= 100*time.Millisecond {
				rms := calcRMS(chunk)
				bars := int(math.Min(rms*120, 30))
				fmt.Printf("\r音量: [%-30s] RMS=%.4f | 已采集=%5.2fs | 回调次数=%d",
					strings.Repeat("#", bars), rms, float64(len(pcm))/float64(targetSampleRate), callbacks)
				lastPrint = time.Now()
			}
		}
	}

	return pcm[:targetSamples], nil
}

// WASAPI 事件驱动播放（输入 48kHz 单声道 float32）
func renderAudio(mmde *wca.IMMDeviceEnumerator, pcm []float32) error {
	var mmd *wca.IMMDevice
	if err := mmde.GetDefaultAudioEndpoint(wca.ERender, wca.EConsole, &mmd); err != nil {
		return fmt.Errorf("GetDefaultAudioEndpoint(Render): %w", err)
	}
	defer mmd.Release()
	fmt.Printf("使用扬声器: %s\n", getDeviceFriendlyName(mmd))

	var ac *wca.IAudioClient
	if err := mmd.Activate(wca.IID_IAudioClient, wca.CLSCTX_ALL, nil, &ac); err != nil {
		return fmt.Errorf("Activate(IAudioClient): %w", err)
	}
	defer ac.Release()

	var defaultPeriod, minPeriod wca.REFERENCE_TIME
	if err := ac.GetDevicePeriod(&defaultPeriod, &minPeriod); err != nil {
		return fmt.Errorf("GetDevicePeriod: %w", err)
	}

	streamFlags := uint32(
		wca.AUDCLNT_STREAMFLAGS_EVENTCALLBACK |
			wca.AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM |
			wca.AUDCLNT_STREAMFLAGS_SRC_DEFAULT_QUALITY,
	)
	wfx := makeVoiceWaveFormat()
	if err := ac.Initialize(wca.AUDCLNT_SHAREMODE_SHARED, streamFlags, defaultPeriod, 0, wfx, nil); err != nil {
		return fmt.Errorf("IAudioClient.Initialize(Render): %w", err)
	}

	readyEvent := wca.CreateEventExA(0, 0, 0, wca.EVENT_MODIFY_STATE|wca.SYNCHRONIZE)
	defer wca.CloseHandle(readyEvent)
	if err := ac.SetEventHandle(readyEvent); err != nil {
		return fmt.Errorf("SetEventHandle: %w", err)
	}

	var bufferFrameSize uint32
	if err := ac.GetBufferSize(&bufferFrameSize); err != nil {
		return fmt.Errorf("GetBufferSize: %w", err)
	}

	var arc *wca.IAudioRenderClient
	if err := ac.GetService(wca.IID_IAudioRenderClient, &arc); err != nil {
		return fmt.Errorf("GetService(IAudioRenderClient): %w", err)
	}
	defer arc.Release()

	// 启动前先预填充首块缓冲（WASAPI 事件驱动播放标准做法，防止首帧触发异常）
	offset := 0
	writeFrames := func(count uint32) error {
		if count == 0 {
			return nil
		}
		var data *byte
		if err := arc.GetBuffer(count, &data); err != nil {
			return err
		}
		dst := unsafe.Slice((*float32)(unsafe.Pointer(data)), count)
		copied := 0
		if offset < len(pcm) {
			copied = copy(dst, pcm[offset:])
			offset += copied
		}
		// 剩余不足部分补静音 0
		for i := copied; i < len(dst); i++ {
			dst[i] = 0
		}
		return arc.ReleaseBuffer(count, 0)
	}

	if err := writeFrames(bufferFrameSize); err != nil {
		return fmt.Errorf("预填充播放缓冲失败: %w", err)
	}

	if err := ac.Start(); err != nil {
		return fmt.Errorf("ac.Start(Render): %w", err)
	}
	defer ac.Stop()

	for offset < len(pcm) {
		if dw := wca.WaitForSingleObject(readyEvent, 2000); dw != 0 {
			return fmt.Errorf("等待播放事件异常/超时: code=%d", dw)
		}
		var padding uint32
		if err := ac.GetCurrentPadding(&padding); err != nil {
			return fmt.Errorf("GetCurrentPadding: %w", err)
		}
		avail := bufferFrameSize - padding
		if err := writeFrames(avail); err != nil {
			return fmt.Errorf("写入播放缓冲失败: %w", err)
		}
	}

	// 等待最后一块已写入声卡的音频播放完毕，防止末尾被截断
	drainMs := time.Duration(float64(bufferFrameSize)/float64(targetSampleRate)*1000) + 50
	time.Sleep(drainMs * time.Millisecond)
	return nil
}

func calcRMS(samples []float32) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		sum += float64(s) * float64(s)
	}
	return math.Sqrt(sum / float64(len(samples)))
}
