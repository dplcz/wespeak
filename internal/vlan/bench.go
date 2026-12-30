//go:build !android && !ios

package vlan

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"ts3client/protocol"
)

// BenchConfig configures a WVL1 DataPing benchmark comparing unfragmented vs fragmented sizes.
type BenchConfig struct {
	Sizes        []int
	Count        int
	Interval     time.Duration
	SettleWait   time.Duration
	PeerClientID protocol.ClientId
}

// DefaultBenchConfig returns the Phase 2 default comparing 440B (unfragmented) vs 1280B (3-frag).
func DefaultBenchConfig() BenchConfig {
	return BenchConfig{
		Sizes:      []int{DefaultMTU, FragMTU},
		Count:      50,
		Interval:   100 * time.Millisecond,
		SettleWait: 1 * time.Second,
	}
}

// Validate checks BenchConfig bounds.
func (c *BenchConfig) Validate() error {
	if len(c.Sizes) == 0 {
		return errors.New("vlan bench: sizes must not be empty")
	}
	for _, s := range c.Sizes {
		if s < 12 || s > FragMTU {
			return fmt.Errorf("vlan bench: size %d out of [12, %d]", s, FragMTU)
		}
	}
	if c.Count <= 0 {
		return errors.New("vlan bench: count must be > 0")
	}
	if c.Interval < 0 {
		return errors.New("vlan bench: interval must be >= 0")
	}
	if c.SettleWait <= 0 {
		c.SettleWait = 1 * time.Second
	}
	return nil
}

// BenchTierResult captures RTT, loss, ordering, throughput, and security counter deltas for one payload size.
type BenchTierResult struct {
	Size              int           `json:"size"`
	FragsPerPing      int           `json:"fragsPerPing"`
	Sent              int           `json:"sent"`
	SendErrors        int           `json:"sendErrors"`
	Received          int           `json:"received"`
	Lost              int           `json:"lost"`
	LossPct           float64       `json:"lossPct"`
	OutOfOrder        int           `json:"outOfOrder"`
	Duplicates        int           `json:"duplicates"`
	MinRTT            time.Duration `json:"minRtt"`
	AvgRTT            time.Duration `json:"avgRtt"`
	P50RTT            time.Duration `json:"p50Rtt"`
	P95RTT            time.Duration `json:"p95Rtt"`
	P99RTT            time.Duration `json:"p99Rtt"`
	MaxRTT            time.Duration `json:"maxRtt"`
	Duration          time.Duration `json:"duration"`
	GoodputKBps       float64       `json:"goodputKBps"`
	TXWireKBps        float64       `json:"txWireKBps"`
	CtrlPingBefore    time.Duration `json:"ctrlPingBefore"`
	CtrlPingAfter     time.Duration `json:"ctrlPingAfter"`
	TXPacketsDelta    uint64        `json:"txPacketsDelta"`
	RXPacketsDelta    uint64        `json:"rxPacketsDelta"`
	TXBytesDelta      uint64        `json:"txBytesDelta"`
	RXBytesDelta      uint64        `json:"rxBytesDelta"`
	FragTimeoutsDelta uint64        `json:"fragTimeoutsDelta"`
	FragErrorsDelta   uint64        `json:"fragErrorsDelta"`
	DecryptErrDelta   uint64        `json:"decryptErrorsDelta"`
	ReplayDropDelta   uint64        `json:"replayDropsDelta"`
	RateDropDelta     uint64        `json:"droppedRateLimitDelta"`
	VoiceYieldDelta   uint64        `json:"droppedVoiceYieldDelta"`
	Flood524Delta     uint64        `json:"ctrlFlood524Delta"`
}

// BenchReport summarizes a full DataPing benchmark run across all configured payload sizes.
type BenchReport struct {
	StartedAt time.Time         `json:"startedAt"`
	TargetID  protocol.ClientId `json:"targetId"`
	TargetVIP string            `json:"targetVip,omitempty"`
	MTU       int               `json:"mtu"`
	AllowFrag bool              `json:"allowFrag"`
	Tiers     []BenchTierResult `json:"tiers"`
}

// BenchRunner adapts a Manager (or mock) to RunDataPingBench.
type BenchRunner interface {
	SendDataPing(target protocol.ClientId, payloadSize int) (uint32, error)
	AddDataPongListener(fn func(from protocol.ClientId, seq uint32, rtt time.Duration)) func()
	Stats() Stats
	Config() Config
}

// FragsForMaxPayload returns how many WVL1 datagrams a plaintext payload of size requires
// given an active single-frame wire ceiling maxWire (including 10 B header + 16 B GCM tag).
func FragsForMaxPayload(size, maxWire int) int {
	maxUnfrag := maxWire - FrameHeaderSize - GCMTagSize
	if maxUnfrag <= 0 {
		return 0
	}
	if size <= maxUnfrag {
		return 1
	}
	chunk := maxUnfrag - FragHeaderSize
	if chunk <= 0 {
		return 0
	}
	return (size + chunk - 1) / chunk
}

// FragsForUnicastSize returns how many WVL1 whisper datagrams a plaintext payload of size requires for M=1.
func FragsForUnicastSize(size int) int {
	return FragsForMaxPayload(size, MaxDirectWhisperDataM1)
}

// RunDataPingBench executes sequential DataPing tiers (default 440B vs 1280B) against target.
// ctrlPingFn may be nil.
func RunDataPingBench(ctx context.Context, r BenchRunner, target protocol.ClientId, cfg BenchConfig, ctrlPingFn func() time.Duration) (*BenchReport, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if r == nil {
		return nil, errors.New("vlan bench: runner is required")
	}

	st0 := r.Stats()
	if !st0.Enabled {
		return nil, ErrDisabled
	}
	targetVIP := ""
	found := false
	for _, p := range st0.Peers {
		if p.ClientID == target && p.Established {
			targetVIP = p.VIP
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("%w: client %d", ErrPeerNotFound, target)
	}

	rCfg := r.Config()
	rep := &BenchReport{
		StartedAt: time.Now(),
		TargetID:  target,
		TargetVIP: targetVIP,
		MTU:       rCfg.MTU,
		AllowFrag: rCfg.AllowFrag,
		Tiers:     make([]BenchTierResult, 0, len(cfg.Sizes)),
	}

	for _, size := range cfg.Sizes {
		tier, err := runBenchTier(ctx, r, target, size, cfg, ctrlPingFn)
		rep.Tiers = append(rep.Tiers, tier)
		if err != nil {
			return rep, err
		}
	}
	return rep, nil
}

func runBenchTier(ctx context.Context, r BenchRunner, target protocol.ClientId, size int, cfg BenchConfig, ctrlPingFn func() time.Duration) (BenchTierResult, error) {
	var (
		mu       sync.Mutex
		inflight = make(map[uint32]bool, cfg.Count)
		early    = make(map[uint32]time.Duration)
		seen     = make(map[uint32]bool, cfg.Count)
		rtts     = make([]time.Duration, 0, cfg.Count)
		maxSeq   uint32
		ooo      int
		dups     int
		tierDone = make(chan struct{})
		expected = cfg.Count
		closed   bool
	)

	recordPongLocked := func(seq uint32, rtt time.Duration) {
		if seen[seq] {
			dups++
			return
		}
		seen[seq] = true
		if seq < maxSeq {
			ooo++
		} else {
			maxSeq = seq
		}
		rtts = append(rtts, rtt)
		if len(rtts) >= expected && !closed {
			closed = true
			close(tierDone)
		}
	}

	unsub := r.AddDataPongListener(func(from protocol.ClientId, seq uint32, rtt time.Duration) {
		if from != target {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		if !inflight[seq] {
			// Buffer synchronous/zero-latency pongs arriving before SendDataPing returns seq.
			if _, exists := early[seq]; !exists {
				early[seq] = rtt
			}
			return
		}
		recordPongLocked(seq, rtt)
	})
	defer unsub()

	before := r.Stats()
	var pingBefore time.Duration
	if ctrlPingFn != nil {
		pingBefore = ctrlPingFn()
	}

	start := time.Now()
	sent := 0
	sendErrs := 0
	for i := 0; i < cfg.Count; i++ {
		if err := ctx.Err(); err != nil {
			return BenchTierResult{}, err
		}
		seq, err := r.SendDataPing(target, size)
		if err != nil {
			sendErrs++
		} else {
			mu.Lock()
			inflight[seq] = true
			sent++
			if rtt, ok := early[seq]; ok {
				delete(early, seq)
				recordPongLocked(seq, rtt)
			}
			mu.Unlock()
		}
		if i+1 < cfg.Count && cfg.Interval > 0 {
			t := time.NewTimer(cfg.Interval)
			select {
			case <-t.C:
			case <-ctx.Done():
				t.Stop()
				return BenchTierResult{}, ctx.Err()
			}
		}
	}

	mu.Lock()
	expected = sent
	allDone := sent == 0 || len(rtts) >= sent
	mu.Unlock()

	if !allDone {
		t := time.NewTimer(cfg.SettleWait)
		select {
		case <-tierDone:
			t.Stop()
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return BenchTierResult{}, ctx.Err()
		}
	}
	dur := time.Since(start)
	after := r.Stats()
	var pingAfter time.Duration
	if ctrlPingFn != nil {
		pingAfter = ctrlPingFn()
	}

	mu.Lock()
	got := len(rtts)
	rttsCopy := append([]time.Duration(nil), rtts...)
	oooCopy := ooo
	dupCopy := dups
	mu.Unlock()

	fragsForSize := FragsForUnicastSize
	if mgr, ok := r.(*Manager); ok {
		if maxWire := mgr.MaxPayloadForTarget(target); maxWire > FrameHeaderSize+GCMTagSize {
			fragsForSize = func(size int) int {
				return FragsForMaxPayload(size, maxWire)
			}
		} else if mgr.Config().AllowJumbo {
			fragsForSize = func(size int) int {
				return FragsForMaxPayload(size, JumboWhisperMaxPayload-7)
			}
		}
	}
	res := BenchTierResult{
		Size:              size,
		FragsPerPing:      fragsForSize(size),
		Sent:              sent,
		SendErrors:        sendErrs,
		Received:          got,
		Lost:              sent - got,
		OutOfOrder:        oooCopy,
		Duplicates:        dupCopy,
		Duration:          dur,
		CtrlPingBefore:    pingBefore,
		CtrlPingAfter:     pingAfter,
		TXPacketsDelta:    deltaU64(after.TXPackets, before.TXPackets),
		RXPacketsDelta:    deltaU64(after.RXPackets, before.RXPackets),
		TXBytesDelta:      deltaU64(after.TXBytes, before.TXBytes),
		RXBytesDelta:      deltaU64(after.RXBytes, before.RXBytes),
		FragTimeoutsDelta: deltaU64(after.FragTimeouts, before.FragTimeouts),
		FragErrorsDelta:   deltaU64(after.FragErrors, before.FragErrors),
		DecryptErrDelta:   deltaU64(after.DecryptErrors, before.DecryptErrors),
		ReplayDropDelta:   deltaU64(after.ReplayDrops, before.ReplayDrops),
		RateDropDelta:     deltaU64(after.DroppedRateLimit, before.DroppedRateLimit),
		VoiceYieldDelta:   deltaU64(after.DroppedVoiceYield, before.DroppedVoiceYield),
		Flood524Delta:     deltaU64(after.CtrlFlood524, before.CtrlFlood524),
	}
	if sent > 0 {
		res.LossPct = float64(res.Lost) * 100 / float64(sent)
	}
	if dur > 0 {
		secs := dur.Seconds()
		// Round-trip app payload delivered (ping + pong echo) in KB/s.
		res.GoodputKBps = float64(got*size*2) / 1024.0 / secs
		res.TXWireKBps = float64(res.TXBytesDelta) / 1024.0 / secs
	}
	if len(rttsCopy) > 0 {
		sort.Slice(rttsCopy, func(i, j int) bool { return rttsCopy[i] < rttsCopy[j] })
		var sum time.Duration
		for _, d := range rttsCopy {
			sum += d
		}
		res.MinRTT = rttsCopy[0]
		res.MaxRTT = rttsCopy[len(rttsCopy)-1]
		res.AvgRTT = sum / time.Duration(len(rttsCopy))
		res.P50RTT = percentileDuration(rttsCopy, 0.50)
		res.P95RTT = percentileDuration(rttsCopy, 0.95)
		res.P99RTT = percentileDuration(rttsCopy, 0.99)
	}
	return res, nil
}

func percentileDuration(sorted []time.Duration, p float64) time.Duration {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(p*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func deltaU64(after, before uint64) uint64 {
	if after < before {
		return 0
	}
	return after - before
}

// FormatBenchReport renders a concise tabular summary comparing 440B vs 1280B DataPing tiers.
func FormatBenchReport(rep *BenchReport) string {
	if rep == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== FEAT-029 Phase 2 DataPing Benchmark ===\n")
	fmt.Fprintf(&b, "Target: client=%d vip=%s  MTU=%d  AllowFrag=%v\n",
		rep.TargetID, rep.TargetVIP, rep.MTU, rep.AllowFrag)
	fmt.Fprintf(&b, "%-6s %-5s %-9s %-6s %-4s %-4s %-8s %-8s %-8s %-8s %-9s %-9s %-8s %-7s\n",
		"SizeB", "Frags", "Rx/Sent", "Loss%", "OOO", "Dup", "P50ms", "P95ms", "P99ms", "Maxms", "GoodKB/s", "TXKB/s", "PingAft", "Drops")
	for _, t := range rep.Tiers {
		drops := fmt.Sprintf("rl=%d,vy=%d,ft=%d,de=%d,rp=%d,f524=%d",
			t.RateDropDelta, t.VoiceYieldDelta, t.FragTimeoutsDelta, t.DecryptErrDelta, t.ReplayDropDelta, t.Flood524Delta)
		fmt.Fprintf(&b, "%-6d %-5d %-9s %-6.1f %-4d %-4d %-8.2f %-8.2f %-8.2f %-8.2f %-9.2f %-9.2f %-8.2f %s\n",
			t.Size,
			t.FragsPerPing,
			fmt.Sprintf("%d/%d", t.Received, t.Sent),
			t.LossPct,
			t.OutOfOrder,
			t.Duplicates,
			float64(t.P50RTT.Microseconds())/1000.0,
			float64(t.P95RTT.Microseconds())/1000.0,
			float64(t.P99RTT.Microseconds())/1000.0,
			float64(t.MaxRTT.Microseconds())/1000.0,
			t.GoodputKBps,
			t.TXWireKBps,
			float64(t.CtrlPingAfter.Microseconds())/1000.0,
			drops,
		)
	}
	return b.String()
}
