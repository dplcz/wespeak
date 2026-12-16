package opus_bench

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"testing"

	gopus "github.com/thesyncim/gopus"
	goopus "github.com/tphakala/go-opus/opus"
)

const (
	wavSampleRate = 48000
	wavChannels   = 1
	wavFrameSize  = 960 // 20ms @ 48kHz
	wavMaxPacket  = 1275
	defaultWav    = "voice_48k_mono.wav"
)

func getWavPath() string {
	if p := os.Getenv("VOICE_WAV_PATH"); p != "" {
		return p
	}
	return defaultWav
}

// 读取标准 48kHz / 单声道 / 16-bit PCM WAV（正确跳过 LIST/INFO 等扩展块）
func loadMono48kWav(path string) ([]int16, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) < 12 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, fmt.Errorf("不是有效的 RIFF/WAVE 文件: %s", path)
	}

	var (
		gotFmt        bool
		audioFormat   uint16
		numChannels   uint16
		sr            uint32
		bitsPerSample uint16
		pcmBytes      []byte
	)

	offset := 12
	for offset+8 <= len(raw) {
		chunkID := string(raw[offset : offset+4])
		chunkSize := int(binary.LittleEndian.Uint32(raw[offset+4 : offset+8]))
		dataStart := offset + 8
		dataEnd := dataStart + chunkSize
		if dataEnd > len(raw) {
			break
		}

		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return nil, fmt.Errorf("fmt 块长度异常: %d", chunkSize)
			}
			audioFormat = binary.LittleEndian.Uint16(raw[dataStart : dataStart+2])
			numChannels = binary.LittleEndian.Uint16(raw[dataStart+2 : dataStart+4])
			sr = binary.LittleEndian.Uint32(raw[dataStart+4 : dataStart+8])
			bitsPerSample = binary.LittleEndian.Uint16(raw[dataStart+14 : dataStart+16])
			gotFmt = true
		case "data":
			pcmBytes = raw[dataStart:dataEnd]
		}

		// WAV 块按 2 字节对齐
		offset = dataEnd + (chunkSize & 1)
	}

	if !gotFmt || len(pcmBytes) == 0 {
		return nil, fmt.Errorf("WAV 缺少 fmt 或 data 块")
	}
	if audioFormat != 1 || numChannels != wavChannels || sr != wavSampleRate || bitsPerSample != 16 {
		return nil, fmt.Errorf(
			"格式不匹配(当前 format=%d, ch=%d, sr=%d, bits=%d)，请用 ffmpeg 转换: "+
				"ffmpeg -i input -ar 48000 -ac 1 -c:a pcm_s16le %s",
			audioFormat, numChannels, sr, bitsPerSample, defaultWav,
		)
	}

	numSamples := len(pcmBytes) / 2
	samples := make([]int16, numSamples)
	for i := 0; i < numSamples; i++ {
		samples[i] = int16(binary.LittleEndian.Uint16(pcmBytes[i*2 : i*2+2]))
	}
	return samples, nil
}

// 写入标准 48kHz / 单声道 / 16-bit PCM WAV，方便直接播放试听
func writeMono48kWav(path string, samples []int16) error {
	dataSize := uint32(len(samples) * 2)
	buf := make([]byte, 44+dataSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36+dataSize)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)              // PCM fmt 长度
	binary.LittleEndian.PutUint16(buf[20:22], 1)               // PCM = 1
	binary.LittleEndian.PutUint16(buf[22:24], wavChannels)     // 单声道
	binary.LittleEndian.PutUint32(buf[24:28], wavSampleRate)   // 采样率
	binary.LittleEndian.PutUint32(buf[28:32], wavSampleRate*2) // ByteRate
	binary.LittleEndian.PutUint16(buf[32:34], 2)               // BlockAlign
	binary.LittleEndian.PutUint16(buf[34:36], 16)              // BitsPerSample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], dataSize)

	for i, s := range samples {
		binary.LittleEndian.PutUint16(buf[44+i*2:44+i*2+2], uint16(s))
	}
	return os.WriteFile(path, buf, 0o644)
}

func splitFramesInt16(samples []int16) [][]int16 {
	numFrames := len(samples) / wavFrameSize
	frames := make([][]int16, numFrames)
	for i := range numFrames {
		frames[i] = samples[i*wavFrameSize : (i+1)*wavFrameSize]
	}
	return frames
}

func splitFramesFloat32(int16Frames [][]int16) [][]float32 {
	out := make([][]float32, len(int16Frames))
	for i, f := range int16Frames {
		ff := make([]float32, len(f))
		for j, s := range f {
			ff[j] = float32(s) / 32768.0
		}
		out[i] = ff
	}
	return out
}

func float32SliceToInt16(in []float32) []int16 {
	out := make([]int16, len(in))
	for i, v := range in {
		if v > 1.0 {
			v = 1.0
		} else if v < -1.0 {
			v = -1.0
		}
		out[i] = int16(math.Round(float64(v) * 32767.0))
	}
	return out
}

func calcRMS(samples []int16) float64 {
	if len(samples) == 0 {
		return 0
	}
	var sum float64
	for _, s := range samples {
		v := float64(s) / 32768.0
		sum += v * v
	}
	return math.Sqrt(sum / float64(len(samples)))
}

func encodeStreamLibopus(frames [][]int16) ([][]byte, error) {
	enc, err := NewPuregoEncoder(wavSampleRate, wavChannels, OpusApplicationVoIP)
	if err != nil {
		return nil, err
	}
	defer enc.Close()

	packets := make([][]byte, len(frames))
	buf := make([]byte, wavMaxPacket)
	for i, f := range frames {
		n, err := enc.Encode(f, wavFrameSize, buf)
		if err != nil {
			return nil, fmt.Errorf("libopus encode frame %d: %w", i, err)
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		packets[i] = pkt
	}
	return packets, nil
}

func encodeStreamGopus(frames [][]float32) ([][]byte, error) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  wavSampleRate,
		Channels:    wavChannels,
		Application: gopus.ApplicationVoIP,
	})
	if err != nil {
		return nil, err
	}

	packets := make([][]byte, len(frames))
	buf := make([]byte, wavMaxPacket)
	for i, f := range frames {
		n, err := enc.Encode(f, buf)
		if err != nil {
			return nil, fmt.Errorf("gopus encode frame %d: %w", i, err)
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		packets[i] = pkt
	}
	return packets, nil
}

func decodeStreamLibopus(packets [][]byte) ([]int16, error) {
	dec, err := NewPuregoDecoder(wavSampleRate, wavChannels)
	if err != nil {
		return nil, err
	}
	defer dec.Close()

	out := make([]int16, 0, len(packets)*wavFrameSize)
	pcm := make([]int16, wavFrameSize)
	for i, pkt := range packets {
		n, err := dec.Decode(pkt, pcm, wavFrameSize)
		if err != nil {
			return nil, fmt.Errorf("libopus decode frame %d: %w", i, err)
		}
		out = append(out, pcm[:n]...)
	}
	return out, nil
}

func decodeStreamGopus(packets [][]byte) ([]int16, error) {
	dec, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(wavSampleRate, wavChannels))
	if err != nil {
		return nil, err
	}

	out := make([]int16, 0, len(packets)*wavFrameSize)
	pcmF32 := make([]float32, wavFrameSize)
	for i, pkt := range packets {
		n, err := dec.Decode(pkt, pcmF32)
		if err != nil {
			return nil, fmt.Errorf("gopus decode frame %d: %w", i, err)
		}
		out = append(out, float32SliceToInt16(pcmF32[:n])...)
	}
	return out, nil
}

func packetStats(packets [][]byte) (avgBytes float64, minB, maxB int, avgKbps float64) {
	if len(packets) == 0 {
		return 0, 0, 0, 0
	}
	minB = len(packets[0])
	var total int
	for _, p := range packets {
		l := len(p)
		total += l
		if l < minB {
			minB = l
		}
		if l > maxB {
			maxB = l
		}
	}
	avgBytes = float64(total) / float64(len(packets))
	durationSec := float64(len(packets)) * 0.020
	avgKbps = float64(total*8) / durationSec / 1000.0
	return
}

// =========================================================================
// 一、 真实 WAV 人声双向互通验证（输出 4 份 WAV 供直接戴耳机 A/B 对比听感）
// =========================================================================

func TestWavBidirectionalInterop(t *testing.T) {
	wavPath := getWavPath()
	samples, err := loadMono48kWav(wavPath)
	if err != nil {
		t.Skipf("跳过真实人声互通测试（请先准备 %s）: %v", wavPath, err)
	}

	framesI16 := splitFramesInt16(samples)
	if len(framesI16) == 0 {
		t.Fatalf("音频过短，不足 1 帧 (20ms)")
	}
	framesF32 := splitFramesFloat32(framesI16)
	origRMS := calcRMS(samples[:len(framesI16)*wavFrameSize])

	t.Logf("输入人声: %s | 帧数=%d (时长 %.2fs) | 原始 RMS=%.4f",
		wavPath, len(framesI16), float64(len(framesI16))*0.02, origRMS)

	// 1. 分别用 libopus 和 thesyncim/gopus 编码整段真实人声
	libPkts, err := encodeStreamLibopus(framesI16)
	if err != nil {
		t.Fatalf("libopus 编码失败: %v", err)
	}
	gopusPkts, err := encodeStreamGopus(framesF32)
	if err != nil {
		t.Fatalf("gopus 编码失败: %v", err)
	}

	avgB, minB, maxB, kbps := packetStats(libPkts)
	t.Logf("[编码统计] libopus        : avg=%.1f B/帧 (min=%d, max=%d) | 平均码率=%.1f kbps", avgB, minB, maxB, kbps)
	avgB, minB, maxB, kbps = packetStats(gopusPkts)
	t.Logf("[编码统计] thesyncim/gopus: avg=%.1f B/帧 (min=%d, max=%d) | 平均码率=%.1f kbps", avgB, minB, maxB, kbps)

	// 2. 四路交叉解码并写出 WAV 文件
	routes := []struct {
		name    string
		outFile string
		decode  func() ([]int16, error)
	}{
		{"libopus -> libopus (官方基准)", "out_1_libopus_to_libopus.wav", func() ([]int16, error) { return decodeStreamLibopus(libPkts) }},
		{"gopus   -> libopus (验 gopus 编码合规性)", "out_2_gopus_to_libopus.wav", func() ([]int16, error) { return decodeStreamLibopus(gopusPkts) }},
		{"libopus -> gopus   (验 gopus 解码兼容性)", "out_3_libopus_to_gopus.wav", func() ([]int16, error) { return decodeStreamGopus(libPkts) }},
		{"gopus   -> gopus   (纯 Go 全链路)", "out_4_gopus_to_gopus.wav", func() ([]int16, error) { return decodeStreamGopus(gopusPkts) }},
	}

	for _, r := range routes {
		pcmOut, err := r.decode()
		if err != nil {
			t.Errorf("链路 [%s] 失败: %v", r.name, err)
			continue
		}
		if err := writeMono48kWav(r.outFile, pcmOut); err != nil {
			t.Errorf("写出 %s 失败: %v", r.outFile, err)
			continue
		}
		rms := calcRMS(pcmOut)
		t.Logf("[互通成功] %-38s -> %-29s | RMS=%.4f (占比 %.1f%%)",
			r.name, r.outFile, rms, (rms/origRMS)*100)
	}
}

// =========================================================================
// 二、 真实人声全帧 Benchmark（编码 + 统一包源公平解码）
// =========================================================================

func mustLoadBenchFrames(b *testing.B) ([][]int16, [][]float32) {
	b.Helper()
	wavPath := getWavPath()
	samples, err := loadMono48kWav(wavPath)
	if err != nil {
		b.Skipf("跳过真实人声基准测试（请先准备 %s）: %v", wavPath, err)
	}
	framesI16 := splitFramesInt16(samples)
	if len(framesI16) == 0 {
		b.Fatalf("音频过短，不足 1 帧 (20ms)")
	}
	return framesI16, splitFramesFloat32(framesI16)
}

// --- A. 真实人声全帧循环编码对比 ---

func BenchmarkRealVoice_Encode_PuregoLibopus(b *testing.B) {
	framesI16, _ := mustLoadBenchFrames(b)
	enc, err := NewPuregoEncoder(wavSampleRate, wavChannels, OpusApplicationVoIP)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	defer enc.Close()

	buf := make([]byte, wavMaxPacket)
	nFrames := len(framesI16)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := enc.Encode(framesI16[i%nFrames], wavFrameSize, buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRealVoice_Encode_ThesyncimGopus(b *testing.B) {
	_, framesF32 := mustLoadBenchFrames(b)
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  wavSampleRate,
		Channels:    wavChannels,
		Application: gopus.ApplicationVoIP,
	})
	if err != nil {
		b.Fatal(err)
	}

	buf := make([]byte, wavMaxPacket)
	nFrames := len(framesF32)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := enc.Encode(framesF32[i%nFrames], buf); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRealVoice_Encode_TphakalaGoOpus_CELT(b *testing.B) {
	framesI16, _ := mustLoadBenchFrames(b)
	enc, err := goopus.NewEncoder(goopus.EncoderConfig{
		SampleRate: wavSampleRate,
		Channels:   wavChannels,
	})
	if err != nil {
		b.Fatal(err)
	}

	buf := make([]byte, wavMaxPacket)
	nFrames := len(framesI16)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := enc.Encode(framesI16[i%nFrames], buf); err != nil {
			b.Fatal(err)
		}
	}
}

// --- B. 统一包源公平解码对比（三者全部解码同一份官方 libopus 编码的真实人声包） ---

func BenchmarkRealVoice_FairDecode_PuregoLibopus(b *testing.B) {
	framesI16, _ := mustLoadBenchFrames(b)
	pkts, err := encodeStreamLibopus(framesI16)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	dec, err := NewPuregoDecoder(wavSampleRate, wavChannels)
	if err != nil {
		b.Fatal(err)
	}
	defer dec.Close()

	pcmOut := make([]int16, wavFrameSize)
	nPkts := len(pkts)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(pkts[i%nPkts], pcmOut, wavFrameSize); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRealVoice_FairDecode_ThesyncimGopus(b *testing.B) {
	framesI16, _ := mustLoadBenchFrames(b)
	pkts, err := encodeStreamLibopus(framesI16)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	dec, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(wavSampleRate, wavChannels))
	if err != nil {
		b.Fatal(err)
	}

	pcmOut := make([]float32, wavFrameSize)
	nPkts := len(pkts)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(pkts[i%nPkts], pcmOut); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkRealVoice_FairDecode_TphakalaGoOpus(b *testing.B) {
	framesI16, _ := mustLoadBenchFrames(b)
	pkts, err := encodeStreamLibopus(framesI16)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	dec, err := goopus.NewDecoder(wavSampleRate, wavChannels)
	if err != nil {
		b.Fatal(err)
	}

	pcmOut := make([]int16, wavFrameSize)
	nPkts := len(pkts)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(pkts[i%nPkts], pcmOut); err != nil {
			b.Fatal(err)
		}
	}
}
