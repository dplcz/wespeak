//go:build !android && !ios

package vlan

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"ts3client/protocol"
)

// HWProbeEndpoint extends ProbeEndpoint with TS3 clientupdate audio hardware and mute controls.
type HWProbeEndpoint interface {
	ProbeEndpoint
	SetAudioHardware(ctx context.Context, inputEnabled, outputEnabled bool) error
	SetInputMuted(ctx context.Context, muted bool) error
	SetOutputMuted(ctx context.Context, muted bool) error
}

// HWProbeCase defines one TX/RX audio-hardware (and optional mute) state combination to test.
type HWProbeCase struct {
	Name        string `json:"name"`
	Reference   bool   `json:"reference,omitempty"`
	TXInputHW   bool   `json:"txInputHW"`
	TXOutputHW  bool   `json:"txOutputHW"`
	TXInputMute bool   `json:"txInputMute,omitempty"`
	RXInputHW   bool   `json:"rxInputHW"`
	RXOutputHW  bool   `json:"rxOutputHW"`
	RXOutMute   bool   `json:"rxOutputMute,omitempty"`
}

// HWProbeCaseResult records VoiceWhisper(NP=0) relay behavior for one HWProbeCase.
type HWProbeCaseResult struct {
	Case         HWProbeCase `json:"case"`
	Sent         int         `json:"sent"`
	Received     int         `json:"received"`
	ByteExact    int         `json:"byteExact"`
	Corrupted    int         `json:"corrupted"`
	SendErrors   int         `json:"sendErrors"`
	LossPct      float64     `json:"lossPct"`
	FirstError   string      `json:"firstError,omitempty"`
	SetupError   string      `json:"setupError,omitempty"`
	DurationMs   int64       `json:"durationMs"`
	RelayedClean bool        `json:"relayedClean"`
}

// HWProbeConfig configures the Phase 0 client_*_hardware=0 VoiceWhisper fallback probe.
type HWProbeConfig struct {
	PacketsPerCase      int
	PacketSize          int
	PacketInterval      time.Duration
	FlagSettleWait      time.Duration
	RxSettleWait        time.Duration
	IncludeMuteBaseline bool
	RunID               uint32
}

// DefaultHWProbeConfig returns recommended defaults for the hardware-flag matrix probe.
func DefaultHWProbeConfig() HWProbeConfig {
	return HWProbeConfig{
		PacketsPerCase:      15,
		PacketSize:          MaxDirectWhisperDataM1,
		PacketInterval:      25 * time.Millisecond,
		FlagSettleWait:      500 * time.Millisecond,
		RxSettleWait:        700 * time.Millisecond,
		IncludeMuteBaseline: true,
	}
}

// Validate checks HWProbeConfig bounds.
func (c HWProbeConfig) Validate() error {
	if c.PacketsPerCase <= 0 || c.PacketsPerCase > 200 {
		return fmt.Errorf("vlan/hw-probe: packets-per-case %d out of [1, 200]", c.PacketsPerCase)
	}
	if c.PacketSize < ProbeHeaderSize || c.PacketSize > MaxDirectWhisperDataM1 {
		return fmt.Errorf("vlan/hw-probe: packet-size %d out of [%d, %d]", c.PacketSize, ProbeHeaderSize, MaxDirectWhisperDataM1)
	}
	if c.PacketInterval < 0 || c.FlagSettleWait < 0 || c.RxSettleWait < 0 {
		return errors.New("vlan/hw-probe: negative duration is invalid")
	}
	return nil
}

// DefaultHWProbeCases returns the hardware flag matrix (plus optional muted reference rows).
func DefaultHWProbeCases(includeMuteBaseline bool) []HWProbeCase {
	cases := []HWProbeCase{
		{Name: "baseline_hw_11_11", TXInputHW: true, TXOutputHW: true, RXInputHW: true, RXOutputHW: true},
		{Name: "tx_no_input_hw", TXInputHW: false, TXOutputHW: true, RXInputHW: true, RXOutputHW: true},
		{Name: "tx_no_output_hw", TXInputHW: true, TXOutputHW: false, RXInputHW: true, RXOutputHW: true},
		{Name: "tx_no_hw", TXInputHW: false, TXOutputHW: false, RXInputHW: true, RXOutputHW: true},
		{Name: "rx_no_input_hw", TXInputHW: true, TXOutputHW: true, RXInputHW: false, RXOutputHW: true},
		{Name: "rx_no_output_hw", TXInputHW: true, TXOutputHW: true, RXInputHW: true, RXOutputHW: false},
		{Name: "rx_no_hw", TXInputHW: true, TXOutputHW: true, RXInputHW: false, RXOutputHW: false},
		{Name: "both_no_hw", TXInputHW: false, TXOutputHW: false, RXInputHW: false, RXOutputHW: false},
	}
	if includeMuteBaseline {
		cases = append(cases,
			HWProbeCase{Name: "ref_tx_in_muted", Reference: true, TXInputHW: true, TXOutputHW: true, TXInputMute: true, RXInputHW: true, RXOutputHW: true},
			HWProbeCase{Name: "ref_rx_out_muted", Reference: true, TXInputHW: true, TXOutputHW: true, RXInputHW: true, RXOutputHW: true, RXOutMute: true},
		)
	}
	return cases
}

// HWProbeReport holds full results and Go/No-Go verdict for the hardware-flag VoiceWhisper probe.
type HWProbeReport struct {
	StartedAt   time.Time           `json:"startedAt"`
	CompletedAt time.Time           `json:"completedAt"`
	RunID       string              `json:"runID"`
	Channel     ProbeChannelInfo    `json:"channel"`
	TXClientID  protocol.ClientId   `json:"txClientID"`
	RXClientID  protocol.ClientId   `json:"rxClientID"`
	Cases       []HWProbeCaseResult `json:"cases"`
	Verdict     string              `json:"verdict"`
	Notes       []string            `json:"notes"`
}

// RunHWProbe tests whether ts3server relays VoiceWhisper(NP=0) frames when client_*_hardware=0.
func RunHWProbe(ctx context.Context, tx, rx HWProbeEndpoint, cfg HWProbeConfig) (*HWProbeReport, error) {
	if tx == nil || rx == nil {
		return nil, errors.New("vlan/hw-probe: tx and rx endpoints are required")
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	runID := cfg.RunID
	if runID == 0 {
		var b [4]byte
		_, _ = rand.Read(b[:])
		runID = binary.BigEndian.Uint32(b[:])
		if runID == 0 {
			runID = 1
		}
	}

	chInfo := tx.ChannelInfo()
	codec := chInfo.Codec
	if codec == 0 {
		codec = uint8(protocol.CodecOpusVoice)
	}

	// Restore clean active/unmuted flags when leaving.
	defer func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = tx.SetAudioHardware(restoreCtx, true, true)
		_ = tx.SetInputMuted(restoreCtx, false)
		_ = rx.SetAudioHardware(restoreCtx, true, true)
		_ = rx.SetOutputMuted(restoreCtx, false)
	}()

	report := &HWProbeReport{
		StartedAt:  time.Now().UTC(),
		RunID:      fmt.Sprintf("%08x", runID),
		Channel:    chInfo,
		TXClientID: tx.OwnClientID(),
		RXClientID: rx.OwnClientID(),
	}

	var mu sync.Mutex
	var activeSeqBase uint32
	var activeEndSeq uint32
	var activeCase *hwCaseCollector
	rxID := rx.OwnClientID()
	txID := tx.OwnClientID()

	rx.SetWhisperReceiver(func(w WhisperRx) {
		if w.IsEOS || w.FromClientID != txID {
			return
		}
		hdr, ok := ParseProbeHeader(w.Data)
		if !ok || hdr.RunID != runID || hdr.Kind != ProbeKindPassthrough {
			return
		}
		mu.Lock()
		c := activeCase
		lo, hi := activeSeqBase, activeEndSeq
		mu.Unlock()
		if c == nil || hdr.Seq < lo || hdr.Seq >= hi {
			return
		}
		c.record(hdr, w.Data)
	})
	defer rx.SetWhisperReceiver(nil)

	cases := DefaultHWProbeCases(cfg.IncludeMuteBaseline)
	seqCursor := uint32(1)
	var state hwTrackState
	state.initialized = false
	for idx, tc := range cases {
		if ctx.Err() != nil {
			break
		}
		caseStart := time.Now()
		res := HWProbeCaseResult{Case: tc}

		if idx > 0 && cfg.FlagSettleWait > 0 {
			// Give ts3server command flood bucket breathing room between clientupdate bursts.
			if err := waitCtx(ctx, cfg.FlagSettleWait); err != nil {
				res.SetupError = err.Error()
				res.DurationMs = time.Since(caseStart).Milliseconds()
				report.Cases = append(report.Cases, res)
				break
			}
		}
		if err := applyHWCaseDelta(ctx, tx, rx, tc, &state); err != nil {
			res.SetupError = err.Error()
			res.DurationMs = time.Since(caseStart).Milliseconds()
			report.Cases = append(report.Cases, res)
			continue
		}
		if err := waitCtx(ctx, cfg.FlagSettleWait); err != nil {
			res.SetupError = err.Error()
			res.DurationMs = time.Since(caseStart).Milliseconds()
			report.Cases = append(report.Cases, res)
			break
		}

		lo := seqCursor
		hi := lo + uint32(cfg.PacketsPerCase)
		seqCursor = hi
		col := newHWCaseCollector(runID, codec, cfg.PacketSize)
		mu.Lock()
		activeCase = col
		activeSeqBase = lo
		activeEndSeq = hi
		mu.Unlock()

		frameBuf := make([]byte, cfg.PacketSize)
		for i := 0; i < cfg.PacketsPerCase; i++ {
			if ctx.Err() != nil {
				break
			}
			seq := lo + uint32(i)
			frame, err := BuildProbeFrame(frameBuf, runID, ProbeKindPassthrough, codec, seq, cfg.PacketSize)
			if err != nil {
				res.SendErrors++
				if res.FirstError == "" {
					res.FirstError = err.Error()
				}
				continue
			}
			res.Sent++
			if err := tx.SendWhisper(codec, rxID, frame, chInfo.Encrypted); err != nil {
				res.SendErrors++
				if res.FirstError == "" {
					res.FirstError = err.Error()
				}
			}
			if i+1 < cfg.PacketsPerCase {
				if err := waitCtx(ctx, cfg.PacketInterval); err != nil {
					break
				}
			}
		}

		_ = waitCtx(ctx, cfg.RxSettleWait)
		mu.Lock()
		activeCase = nil
		mu.Unlock()

		res.Received, res.ByteExact, res.Corrupted = col.snapshot()
		if res.Sent > 0 {
			res.LossPct = float64(res.Sent-res.Received) * 100.0 / float64(res.Sent)
		}
		res.RelayedClean = res.Sent > 0 && res.SendErrors == 0 && res.Corrupted == 0 && res.Received == res.Sent
		res.DurationMs = time.Since(caseStart).Milliseconds()
		report.Cases = append(report.Cases, res)
	}

	report.CompletedAt = time.Now().UTC()
	report.Verdict, report.Notes = evaluateHWProbeReport(report)
	return report, ctx.Err()
}

type hwTrackState struct {
	initialized bool
	txInHW      bool
	txOutHW     bool
	txInMute    bool
	rxInHW      bool
	rxOutHW     bool
	rxOutMute   bool
}

func applyHWCaseDelta(ctx context.Context, tx, rx HWProbeEndpoint, tc HWProbeCase, st *hwTrackState) error {
	if !st.initialized || st.txInHW != tc.TXInputHW || st.txOutHW != tc.TXOutputHW {
		if err := tx.SetAudioHardware(ctx, tc.TXInputHW, tc.TXOutputHW); err != nil {
			return fmt.Errorf("tx SetAudioHardware: %w", err)
		}
		st.txInHW, st.txOutHW = tc.TXInputHW, tc.TXOutputHW
	}
	if !st.initialized || st.txInMute != tc.TXInputMute {
		if err := tx.SetInputMuted(ctx, tc.TXInputMute); err != nil {
			return fmt.Errorf("tx SetInputMuted: %w", err)
		}
		st.txInMute = tc.TXInputMute
	}
	if !st.initialized || st.rxInHW != tc.RXInputHW || st.rxOutHW != tc.RXOutputHW {
		if err := rx.SetAudioHardware(ctx, tc.RXInputHW, tc.RXOutputHW); err != nil {
			return fmt.Errorf("rx SetAudioHardware: %w", err)
		}
		st.rxInHW, st.rxOutHW = tc.RXInputHW, tc.RXOutputHW
	}
	if !st.initialized || st.rxOutMute != tc.RXOutMute {
		if err := rx.SetOutputMuted(ctx, tc.RXOutMute); err != nil {
			return fmt.Errorf("rx SetOutputMuted: %w", err)
		}
		st.rxOutMute = tc.RXOutMute
	}
	st.initialized = true
	return nil
}

func waitCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type hwCaseCollector struct {
	mu        sync.Mutex
	runID     uint32
	codec     uint8
	size      int
	seen      map[uint32]bool
	received  int
	byteExact int
	corrupted int
}

func newHWCaseCollector(runID uint32, codec uint8, size int) *hwCaseCollector {
	return &hwCaseCollector{
		runID: runID,
		codec: codec,
		size:  size,
		seen:  make(map[uint32]bool),
	}
}

func (c *hwCaseCollector) record(hdr ProbeHeader, got []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.seen[hdr.Seq] {
		return
	}
	c.seen[hdr.Seq] = true
	c.received++
	if hdr.Codec == c.codec && int(hdr.TotalLen) == c.size {
		if _, ok := VerifyProbeFrame(got, hdr, nil); ok {
			c.byteExact++
			return
		}
	}
	c.corrupted++
}

func (c *hwCaseCollector) snapshot() (received, byteExact, corrupted int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.received, c.byteExact, c.corrupted
}

func evaluateHWProbeReport(r *HWProbeReport) (string, []string) {
	var notes []string
	var baseline *HWProbeCaseResult
	var heavyDrops []string
	var partialDrops []string
	var setupErrors []string

	for i := range r.Cases {
		res := &r.Cases[i]
		if res.Case.Name == "baseline_hw_11_11" {
			baseline = res
			continue
		}
		if res.Case.Reference {
			notes = append(notes, fmt.Sprintf("Reference %s: rx=%d/%d (loss=%.1f%%)", res.Case.Name, res.Received, res.Sent, res.LossPct))
			continue
		}
		if res.SetupError != "" {
			setupErrors = append(setupErrors, res.Case.Name)
			continue
		}
		if res.Sent > 0 && (res.Received == 0 || res.LossPct >= 80.0) {
			heavyDrops = append(heavyDrops, fmt.Sprintf("%s(rx=%d/%d)", res.Case.Name, res.Received, res.Sent))
		} else if res.Received < res.Sent || res.Corrupted > 0 {
			partialDrops = append(partialDrops, fmt.Sprintf("%s(rx=%d/%d,bad=%d)", res.Case.Name, res.Received, res.Sent, res.Corrupted))
		}
	}

	if baseline == nil || baseline.SetupError != "" || baseline.Received == 0 {
		notes = append(notes, "Baseline (hw=1,1 -> 1,1) did not relay VoiceWhisper packets; verify whisper power permissions on the server.")
		return "inconclusive_baseline_failed", notes
	}
	if len(setupErrors) > 0 {
		notes = append(notes, "Setup errors in cases: "+strings.Join(setupErrors, ", "))
	}
	if len(heavyDrops) > 0 {
		notes = append(notes, "ts3server dropped VoiceWhisper when audio hardware flags were 0: "+strings.Join(heavyDrops, ", "))
		notes = append(notes, "Action required before FEAT-031/FEAT-030 rollout: keep client_*_hardware=1 while VLAN is active (similar to serverMuteDeferred) or warn users without audio hardware.")
		return "ts3server_drops_no_hardware", notes
	}
	if len(partialDrops) > 0 {
		notes = append(notes, "Partial packet loss observed in: "+strings.Join(partialDrops, ", "))
		return "partial_loss_check_manually", notes
	}
	notes = append(notes, "All client_*_hardware=0 combinations relayed VoiceWhisper cleanly with 0 corruption.")
	return "no_hardware_relays_cleanly", notes
}

// FormatHWProbeReport renders a concise table for the client_*_hardware=0 probe.
func FormatHWProbeReport(r *HWProbeReport) string {
	if r == nil {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "=== FEAT-031/030 Phase 0 Audio-Hardware VoiceWhisper Probe (run=%s) ===\n", r.RunID)
	fmt.Fprintf(&b, "Channel : %s (id=%d codec=%s encrypted=%v)\n", r.Channel.Name, r.Channel.ID, r.Channel.CodecName, r.Channel.Encrypted)
	fmt.Fprintf(&b, "Peers   : TX=%d -> RX=%d\n", r.TXClientID, r.RXClientID)
	fmt.Fprintf(&b, "Verdict : %s\n\n", r.Verdict)
	fmt.Fprintf(&b, "%-20s %-13s %-13s %-8s %-6s %-7s\n", "CASE", "TX(in/out/m)", "RX(in/out/m)", "RX/SENT", "EXACT", "LOSS")
	for _, c := range r.Cases {
		txs := fmt.Sprintf("%d/%d/%d", b2i(c.Case.TXInputHW), b2i(c.Case.TXOutputHW), b2i(c.Case.TXInputMute))
		rxs := fmt.Sprintf("%d/%d/%d", b2i(c.Case.RXInputHW), b2i(c.Case.RXOutputHW), b2i(c.Case.RXOutMute))
		if c.SetupError != "" {
			fmt.Fprintf(&b, "%-20s %-13s %-13s SETUP_ERR: %s\n", c.Case.Name, txs, rxs, c.SetupError)
			continue
		}
		fmt.Fprintf(&b, "%-20s %-13s %-13s %3d/%-4d %-6d %5.1f%%\n", c.Case.Name, txs, rxs, c.Received, c.Sent, c.ByteExact, c.LossPct)
	}
	if len(r.Notes) > 0 {
		fmt.Fprintln(&b, "\n[Notes]")
		for _, n := range r.Notes {
			fmt.Fprintf(&b, "  * %s\n", n)
		}
	}
	return b.String()
}

func b2i(v bool) int {
	if v {
		return 1
	}
	return 0
}
