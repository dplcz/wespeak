package opus_bench

import (
	"math"
	"testing"

	"github.com/thesyncim/gopus"
	goopus "github.com/tphakala/go-opus/opus"
)

const (
	sampleRate = 48000
	channels   = 1
	frameSize  = 960 // 20ms @ 48kHz
	maxPacket  = 1275
)

// 生成非静音模拟语音 PCM（多频正弦叠加，避免触发 Opus 静音快速路径）
func makeVoiceLikePCM(n int) []int16 {
	pcm := make([]int16, n)
	for i := range n {
		t := float64(i) / float64(sampleRate)
		// 基频 180Hz + 谐波 540Hz / 1200Hz / 2800Hz，模拟人声共振峰
		v := 0.45*math.Sin(2*math.Pi*180*t) +
			0.25*math.Sin(2*math.Pi*540*t) +
			0.18*math.Sin(2*math.Pi*1200*t) +
			0.10*math.Sin(2*math.Pi*2800*t)
		pcm[i] = int16(v * 20000)
	}
	return pcm
}

// ---------- 1. purego + libopus ----------

func BenchmarkPuregoLibopus_Encode20ms_VoIP(b *testing.B) {
	enc, err := NewPuregoEncoder(sampleRate, channels, OpusApplicationVoIP)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	defer enc.Close()

	pcm := makeVoiceLikePCM(frameSize * channels)
	buf := make([]byte, maxPacket)

	// 预热状态机（Opus 编码器前几帧会初始化缓冲）
	for range 5 {
		_, _ = enc.Encode(pcm, frameSize, buf)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := enc.Encode(pcm, frameSize, buf)
		if err != nil || n == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkPuregoLibopus_Decode20ms(b *testing.B) {
	enc, err := NewPuregoEncoder(sampleRate, channels, OpusApplicationVoIP)
	if err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	defer enc.Close()
	dec, err := NewPuregoDecoder(sampleRate, channels)
	if err != nil {
		b.Fatal(err)
	}
	defer dec.Close()

	pcmIn := makeVoiceLikePCM(frameSize * channels)
	pktBuf := make([]byte, maxPacket)
	var pktLen int
	for range 5 {
		pktLen, err = enc.Encode(pcmIn, frameSize, pktBuf)
		if err != nil {
			b.Fatal(err)
		}
	}
	packet := append([]byte(nil), pktBuf[:pktLen]...)
	pcmOut := make([]int16, frameSize*channels)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(packet, pcmOut, frameSize); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPuregoLibopus_RoundtripParallel(b *testing.B) {
	if err := initLibOpus(); err != nil {
		b.Skipf("libopus unavailable: %v", err)
	}
	pcmIn := makeVoiceLikePCM(frameSize * channels)

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		enc, err := NewPuregoEncoder(sampleRate, channels, OpusApplicationVoIP)
		if err != nil {
			b.Error(err)
			return
		}
		defer enc.Close()
		dec, err := NewPuregoDecoder(sampleRate, channels)
		if err != nil {
			b.Error(err)
			return
		}
		defer dec.Close()

		pkt := make([]byte, maxPacket)
		out := make([]int16, frameSize*channels)
		for pb.Next() {
			n, err := enc.Encode(pcmIn, frameSize, pkt)
			if err != nil {
				b.Error(err)
				return
			}
			if _, err := dec.Decode(pkt[:n], out, frameSize); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
func makeVoiceLikePCMFloat32(n int) []float32 {
	pcm := make([]float32, n)
	for i := range n {
		t := float64(i) / float64(sampleRate)
		v := 0.45*math.Sin(2*math.Pi*180*t) +
			0.25*math.Sin(2*math.Pi*540*t) +
			0.18*math.Sin(2*math.Pi*1200*t) +
			0.10*math.Sin(2*math.Pi*2800*t)
		pcm[i] = float32(v * 0.6)
	}
	return pcm
}

// ---------- 2. thesyncim/gopus ----------

func BenchmarkThesyncimGopus_Encode20ms_VoIP(b *testing.B) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  sampleRate,
		Channels:    channels,
		Application: gopus.ApplicationVoIP,
	})
	if err != nil {
		b.Fatal(err)
	}

	pcm := makeVoiceLikePCMFloat32(frameSize * channels)
	buf := make([]byte, maxPacket)
	for range 5 {
		_, _ = enc.Encode(pcm, buf)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := enc.Encode(pcm, buf)
		if err != nil || n == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkThesyncimGopus_Decode20ms(b *testing.B) {
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{
		SampleRate:  sampleRate,
		Channels:    channels,
		Application: gopus.ApplicationVoIP,
	})
	if err != nil {
		b.Fatal(err)
	}
	dec, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(sampleRate, channels))
	if err != nil {
		b.Fatal(err)
	}

	pcmIn := makeVoiceLikePCMFloat32(frameSize * channels)
	pktBuf := make([]byte, maxPacket)
	var pktLen int
	for range 5 {
		pktLen, err = enc.Encode(pcmIn, pktBuf)
		if err != nil {
			b.Fatal(err)
		}
	}
	packet := append([]byte(nil), pktBuf[:pktLen]...)
	pcmOut := make([]float32, frameSize*channels)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(packet, pcmOut); err != nil {
			b.Fatal(err)
		}
	}
}

// ---------- 3. tphakala/go-opus ----------

func BenchmarkTphakalaGoOpus_Encode20ms_CELT(b *testing.B) {
	enc, err := goopus.NewEncoder(goopus.EncoderConfig{
		SampleRate: sampleRate,
		Channels:   channels,
	})
	if err != nil {
		b.Fatal(err)
	}

	pcm := makeVoiceLikePCM(frameSize * channels)
	buf := make([]byte, maxPacket)
	for range 5 {
		_, _ = enc.Encode(pcm, buf)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		n, err := enc.Encode(pcm, buf)
		if err != nil || n == 0 {
			b.Fatal(err)
		}
	}
}

func BenchmarkTphakalaGoOpus_Decode20ms(b *testing.B) {
	enc, err := goopus.NewEncoder(goopus.EncoderConfig{
		SampleRate: sampleRate,
		Channels:   channels,
	})
	if err != nil {
		b.Fatal(err)
	}
	dec, err := goopus.NewDecoder(sampleRate, channels)
	if err != nil {
		b.Fatal(err)
	}

	pcmIn := makeVoiceLikePCM(frameSize * channels)
	pktBuf := make([]byte, maxPacket)
	var pktLen int
	for range 5 {
		pktLen, err = enc.Encode(pcmIn, pktBuf)
		if err != nil {
			b.Fatal(err)
		}
	}
	packet := append([]byte(nil), pktBuf[:pktLen]...)
	pcmOut := make([]int16, frameSize*channels)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := dec.Decode(packet, pcmOut); err != nil {
			b.Fatal(err)
		}
	}
}
