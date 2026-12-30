package service

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ts3client/client"
	"ts3client/protocol"
	"ts3client/storage"
)

const vlanChannelSuffix = "_vlan"

// VLANService exposes the desktop-only experimental FEAT-029 channel VLAN controls.
// Every exported method follows func(context.Context, ReqStruct) (RespStruct, error)
// and leaks zero internal package types so mobile builds and mygo bindings stay clean.
type VLANService struct {
	app *App

	opCh chan struct{}

	mu               sync.Mutex
	closed           bool
	baseCtx          context.Context
	baseCancel       context.CancelFunc
	lastNotice       string
	lastError        string
	tunAutoAttempted bool

	lastProbeAt       time.Time
	lastRateAt        time.Time
	lastTXBytes       uint64
	lastRXBytes       uint64
	lastDropped       uint64
	lastTXBPS         uint64
	lastRXBPS         uint64
	lastDropRate      uint64
	lastScreenTXBytes uint64
	lastScreenRXBytes uint64
	lastScreenTXBPS   uint64
	lastScreenRXBPS   uint64
}

// --- Bindable DTOs (pure JSON structs, camelCase tags, zero internal types) ---

type VLANGetStatusReq struct {
	SessionID string `json:"sessionId,omitempty"`
	Probe     bool   `json:"probe,omitempty"`
}

type VLANGetConfigReq struct{}

type VLANUpdateConfigReq struct {
	SessionID               string `json:"sessionId,omitempty"`
	AcceptedRisk            bool   `json:"acceptedRisk"`
	AutoEnableOnVLANChannel bool   `json:"autoEnableOnVlanChannel"`
	AllowJumbo              bool   `json:"allowJumbo"`
	BroadcastPorts          string `json:"broadcastPorts,omitempty"`
	WintunPath              string `json:"wintunPath,omitempty"`
	WintunSHA256            string `json:"wintunSha256,omitempty"`
	AllowUnsignedWintun     bool   `json:"allowUnsignedWintun"`
	P2PAcceptedPrivacyRisk  bool   `json:"p2pAcceptedPrivacyRisk"`
	P2PEnabled              bool   `json:"p2pEnabled"`
	P2PEnableSTUN           *bool  `json:"p2pEnableStun,omitempty"`
	P2PEnableUPnP           *bool  `json:"p2pEnableUpnp,omitempty"`
	P2PCustomSTUNServers    string `json:"p2pCustomStunServers,omitempty"`
}

type VLANConfigResp struct {
	AcceptedRisk            bool   `json:"acceptedRisk"`
	AutoEnableOnVLANChannel bool   `json:"autoEnableOnVlanChannel"`
	AllowJumbo              bool   `json:"allowJumbo"`
	BroadcastPorts          string `json:"broadcastPorts,omitempty"`
	WintunPath              string `json:"wintunPath,omitempty"`
	WintunSHA256            string `json:"wintunSha256,omitempty"`
	AllowUnsignedWintun     bool   `json:"allowUnsignedWintun"`
	P2PAcceptedPrivacyRisk  bool   `json:"p2pAcceptedPrivacyRisk"`
	P2PEnabled              bool   `json:"p2pEnabled"`
	P2PEnableSTUN           bool   `json:"p2pEnableStun"`
	P2PEnableUPnP           bool   `json:"p2pEnableUpnp"`
	P2PCustomSTUNServers    string `json:"p2pCustomStunServers,omitempty"`
	FixedMTU                int    `json:"fixedMtu"`
	FixedPPS                int    `json:"fixedPps"`
	FixedBytesPerSec        int    `json:"fixedBytesPerSec"`
	FixedBroadcastPPS       int    `json:"fixedBroadcastPps"`
	FixedMaxNodes           int    `json:"fixedMaxNodes"`
	ExtractDir              string `json:"extractDir,omitempty"`
}

type VLANInspectWintunReq struct {
	WintunPath          string `json:"wintunPath,omitempty"`
	WintunSHA256        string `json:"wintunSha256,omitempty"`
	AllowUnsignedWintun bool   `json:"allowUnsignedWintun"`
}

type VLANInspectWintunResp struct {
	Supported         bool   `json:"supported"`
	Embedded          bool   `json:"embedded"`
	Elevated          bool   `json:"elevated"`
	Path              string `json:"path,omitempty"`
	SHA256            string `json:"sha256,omitempty"`
	AuthenticodeValid bool   `json:"authenticodeValid"`
	Error             string `json:"error,omitempty"`
}

type VLANRekeyReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type VLANRetryP2PReq struct {
	SessionID string `json:"sessionId,omitempty"`
	ClientID  uint16 `json:"clientId,omitempty"`
}

type VLANStartTUNReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type VLANStopTUNReq struct {
	SessionID string `json:"sessionId,omitempty"`
}

type VLANPeerDTO struct {
	ClientID       uint16    `json:"clientId"`
	UID            string    `json:"uid"`
	VIP            string    `json:"vip"`
	Established    bool      `json:"established"`
	Epoch          uint32    `json:"epoch"`
	HasGroupKey    bool      `json:"hasGroupKey"`
	MTU            int       `json:"mtu"`
	Frag           bool      `json:"frag"`
	Jumbo          bool      `json:"jumbo"`
	PathMode       string    `json:"pathMode,omitempty"`
	P2PState       string    `json:"p2pState,omitempty"`
	P2PMTU         int       `json:"p2pMtu,omitempty"`
	DirectRTTMs    int64     `json:"directRttMs,omitempty"`
	BackoffLocked  bool      `json:"backoffLocked,omitempty"`
	FallbackReason string    `json:"fallbackReason,omitempty"`
	LastSeen       time.Time `json:"lastSeen"`
	RTTMs          float64   `json:"rttMs,omitempty"`
	ProbeLossPct   float64   `json:"probeLossPct,omitempty"`
}

type VLANTUNStatusDTO struct {
	Running                bool     `json:"running"`
	AdapterName            string   `json:"adapterName,omitempty"`
	VIP                    string   `json:"vip,omitempty"`
	Subnet                 string   `json:"subnet,omitempty"`
	MTU                    int      `json:"mtu"`
	TCPMSS                 int      `json:"tcpMss"`
	BroadcastPorts         []uint16 `json:"broadcastPorts,omitempty"`
	TXPackets              uint64   `json:"txPackets"`
	TXBytes                uint64   `json:"txBytes"`
	RXPackets              uint64   `json:"rxPackets"`
	RXBytes                uint64   `json:"rxBytes"`
	TXBroadcastPackets     uint64   `json:"txBroadcastPackets"`
	RXBroadcastPackets     uint64   `json:"rxBroadcastPackets"`
	TXMSSClamped           uint64   `json:"txMssClamped"`
	RXMSSClamped           uint64   `json:"rxMssClamped"`
	DroppedNonIPv4         uint64   `json:"droppedNonIpv4"`
	DroppedMalformed       uint64   `json:"droppedMalformed"`
	DroppedSpoofedTX       uint64   `json:"droppedSpoofedTx"`
	DroppedSpoofedRX       uint64   `json:"droppedSpoofedRx"`
	DroppedNoRoute         uint64   `json:"droppedNoRoute"`
	DroppedOversized       uint64   `json:"droppedOversized"`
	DroppedBroadcastDenied uint64   `json:"droppedBroadcastDenied"`
	DroppedBroadcastRate   uint64   `json:"droppedBroadcastRate"`
	TXErrors               uint64   `json:"txErrors"`
	RXErrors               uint64   `json:"rxErrors"`
}

type VLANStatusResp struct {
	Supported            bool             `json:"supported"`
	TUNSupported         bool             `json:"tunSupported"`
	TUNEmbedded          bool             `json:"tunEmbedded"`
	TUNElevated          bool             `json:"tunElevated"`
	Connected            bool             `json:"connected"`
	CurrentChannelID     uint64           `json:"currentChannelId"`
	CurrentChannelName   string           `json:"currentChannelName,omitempty"`
	CurrentChannelIsVLAN bool             `json:"currentChannelIsVlan"`
	Enabled              bool             `json:"enabled"`
	P2PEnabled           bool             `json:"p2pEnabled"`
	InputMuteLocalOnly   bool             `json:"inputMuteLocalOnly,omitempty"`
	OutputMuteLocalOnly  bool             `json:"outputMuteLocalOnly,omitempty"`
	AllowJumbo           bool             `json:"allowJumbo"`
	OwnVIP               string           `json:"ownVip,omitempty"`
	OwnEpoch             uint32           `json:"ownEpoch"`
	MTU                  int              `json:"mtu"`
	Peers                []VLANPeerDTO    `json:"peers,omitempty"`
	TXPackets            uint64           `json:"txPackets"`
	TXBytes              uint64           `json:"txBytes"`
	RXPackets            uint64           `json:"rxPackets"`
	RXBytes              uint64           `json:"rxBytes"`
	TXBytesPerSec        uint64           `json:"txBytesPerSec"`
	RXBytesPerSec        uint64           `json:"rxBytesPerSec"`
	ScreenTXPackets      uint64           `json:"screenTxPackets,omitempty"`
	ScreenTXBytes        uint64           `json:"screenTxBytes,omitempty"`
	ScreenRXPackets      uint64           `json:"screenRxPackets,omitempty"`
	ScreenRXBytes        uint64           `json:"screenRxBytes,omitempty"`
	ScreenTXBytesPerSec  uint64           `json:"screenTxBytesPerSec,omitempty"`
	ScreenRXBytesPerSec  uint64           `json:"screenRxBytesPerSec,omitempty"`
	DroppedTotal         uint64           `json:"droppedTotal"`
	DroppedPerSec        uint64           `json:"droppedPerSec"`
	DecryptErrors        uint64           `json:"decryptErrors"`
	ReplayDrops          uint64           `json:"replayDrops"`
	MalformedFrames      uint64           `json:"malformedFrames"`
	FragTimeouts         uint64           `json:"fragTimeouts"`
	FragErrors           uint64           `json:"fragErrors"`
	DroppedRateLimit     uint64           `json:"droppedRateLimit"`
	DroppedInvalidCtrl   uint64           `json:"droppedInvalidCtrl"`
	DroppedCrossChannel  uint64           `json:"droppedCrossChannel"`
	AvgRTTMs             float64          `json:"avgRttMs"`
	MaxRTTMs             float64          `json:"maxRttMs"`
	ProbeLossPct         float64          `json:"probeLossPct"`
	Quality              string           `json:"quality,omitempty"` // "" | "waiting" | "probing" | "good" | "fair" | "poor"
	SigErrors            uint64           `json:"sigErrors"`
	CtrlFlood524         uint64           `json:"ctrlFlood524"`
	KeepalivesSent       uint64           `json:"keepalivesSent"`
	ExpiredPeers         uint64           `json:"expiredPeers"`
	RekeyCount           uint64           `json:"rekeyCount"`
	TUN                  VLANTUNStatusDTO `json:"tun"`
	Warnings             []string         `json:"warnings,omitempty"`
	Notice               string           `json:"notice,omitempty"`
	LastError            string           `json:"lastError,omitempty"`
}

func newVLANService(app *App) *VLANService {
	ctx, cancel := context.WithCancel(context.Background())
	return &VLANService{
		app:        app,
		opCh:       make(chan struct{}, 1),
		baseCtx:    ctx,
		baseCancel: cancel,
	}
}

func isVLANPlatformSupported() bool {
	return runtime.GOOS != "android" && runtime.GOOS != "ios"
}

func isVLANChannelName(name string) bool {
	return strings.HasSuffix(strings.ToLower(strings.TrimSpace(name)), vlanChannelSuffix)
}

func buildClientVLANConfig(s storage.VLANSettings) client.VLANConfig {
	bps := float64(client.VLANOptimalFragBPS)
	allowFrag := true
	allowJumbo := false
	if s.AllowJumbo {
		allowFrag = false
		allowJumbo = true
		bps = float64(client.VLANOptimalJumboBPS)
	}
	enableSTUN := s.P2PEnableSTUN
	enableUPnP := s.P2PEnableUPnP
	var customSTUN []string
	if parsed, err := parseVLANCustomSTUNServers(s.P2PCustomSTUNServers); err == nil {
		customSTUN = parsed
	}
	return client.VLANConfig{
		Enabled:              false,
		MaxNodes:             client.VLANMaxNodes,
		MTU:                  client.VLANOptimalMTU,
		AllowFrag:            allowFrag,
		AllowJumbo:           allowJumbo,
		P2P:                  s.P2PAcceptedPrivacyRisk && s.P2PEnabled,
		P2PEnableSTUN:        &enableSTUN,
		P2PEnableUPnP:        &enableUPnP,
		P2PCustomSTUNServers: customSTUN,
		GlobalPPS:            client.VLANOptimalPPS,
		GlobalBytesPerSec:    bps,
		PerPeerPPS:           client.VLANOptimalPPS,
		PerPeerBytesPerSec:   bps,
		YieldToVoice:         false,
	}
}

func parseVLANCustomSTUNServers(raw string) ([]string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	seen := make(map[string]bool)
	var out []string
	for _, part := range strings.Split(raw, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		host, portStr, err := net.SplitHostPort(tok)
		if err != nil || strings.TrimSpace(host) == "" {
			return nil, invalidArg("invalid custom probe server %q (want host:port)", tok)
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port < 1 || port > 65535 {
			return nil, invalidArg("invalid port in custom probe server %q", tok)
		}
		norm := net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port))
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, nil
}

func parseVLANBroadcastPorts(raw string) ([]uint16, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	seen := make(map[uint16]bool)
	var out []uint16
	for _, part := range strings.Split(raw, ",") {
		tok := strings.TrimSpace(part)
		if tok == "" {
			continue
		}
		n, err := strconv.Atoi(tok)
		if err != nil || n < 1 || n > 65535 {
			return nil, invalidArg("invalid broadcast port %q (want 1..65535)", tok)
		}
		port := uint16(n)
		if !seen[port] {
			seen[port] = true
			out = append(out, port)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out, nil
}

func formatVLANBroadcastPorts(ports []uint16) string {
	if len(ports) == 0 {
		return ""
	}
	parts := make([]string, len(ports))
	for i, p := range ports {
		parts[i] = strconv.Itoa(int(p))
	}
	return strings.Join(parts, ",")
}

func normalizeVLANSHA256(raw string) (string, error) {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return "", nil
	}
	s = strings.TrimPrefix(s, "sha256:")
	s = strings.ReplaceAll(s, " ", "")
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 64 {
		return "", invalidArg("wintunSha256 must be 64 hex chars")
	}
	if _, err := hex.DecodeString(s); err != nil {
		return "", invalidArg("invalid wintunSha256 hex: %v", err)
	}
	return s, nil
}

func (s *VLANService) wintunExtractDir() string {
	dir := strings.TrimSpace(s.app.ConfigDir())
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "wintun")
}

func (s *VLANService) buildClientTUNConfig(cfg storage.VLANSettings) (client.VLANTUNConfig, error) {
	ports, err := parseVLANBroadcastPorts(cfg.BroadcastPorts)
	if err != nil {
		return client.VLANTUNConfig{}, err
	}
	sha, err := normalizeVLANSHA256(cfg.WintunSHA256)
	if err != nil {
		return client.VLANTUNConfig{}, err
	}
	return client.VLANTUNConfig{
		WintunPath:          strings.TrimSpace(cfg.WintunPath),
		WintunSHA256:        sha,
		ExtractDir:          s.wintunExtractDir(),
		AllowUnsignedWintun: cfg.AllowUnsignedWintun,
		MTU:                 client.VLANOptimalMTU,
		BroadcastPorts:      ports,
		BroadcastPPS:        client.VLANDefaultBroadcastPPS,
	}, nil
}

func (s *VLANService) lockOp(ctx context.Context) error {
	select {
	case s.opCh <- struct{}{}:
		return nil
	case <-ctx.Done():
		return mapError(ctx.Err())
	}
}

func (s *VLANService) unlockOp() {
	<-s.opCh
}

func (s *VLANService) close() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	cancel := s.baseCancel
	s.tunAutoAttempted = false
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func (s *VLANService) configRespFromSettings(v storage.VLANSettings) VLANConfigResp {
	bps := client.VLANOptimalFragBPS
	if v.AllowJumbo {
		bps = client.VLANOptimalJumboBPS
	}
	return VLANConfigResp{
		AcceptedRisk:            v.AcceptedRisk,
		AutoEnableOnVLANChannel: v.AutoEnableOnVLANChannel,
		AllowJumbo:              v.AllowJumbo,
		BroadcastPorts:          v.BroadcastPorts,
		WintunPath:              v.WintunPath,
		WintunSHA256:            v.WintunSHA256,
		AllowUnsignedWintun:     v.AllowUnsignedWintun,
		P2PAcceptedPrivacyRisk:  v.P2PAcceptedPrivacyRisk,
		P2PEnabled:              v.P2PEnabled,
		P2PEnableSTUN:           v.P2PEnableSTUN,
		P2PEnableUPnP:           v.P2PEnableUPnP,
		P2PCustomSTUNServers:    v.P2PCustomSTUNServers,
		FixedMTU:                client.VLANOptimalMTU,
		FixedPPS:                client.VLANOptimalPPS,
		FixedBytesPerSec:        bps,
		FixedBroadcastPPS:       client.VLANDefaultBroadcastPPS,
		FixedMaxNodes:           client.VLANMaxNodes,
		ExtractDir:              s.wintunExtractDir(),
	}
}

func (s *VLANService) loadVLANSettings() (storage.VLANSettings, error) {
	st, err := s.app.store.Settings.Load()
	if err != nil {
		return storage.VLANSettings{}, mapError(err)
	}
	return st.VLAN, nil
}

func (s *VLANService) GetConfig(_ context.Context, _ VLANGetConfigReq) (VLANConfigResp, error) {
	v, err := s.loadVLANSettings()
	if err != nil {
		return VLANConfigResp{}, err
	}
	return s.configRespFromSettings(v), nil
}

func (s *VLANService) UpdateConfig(ctx context.Context, req VLANUpdateConfigReq) (VLANConfigResp, error) {
	if err := s.lockOp(ctx); err != nil {
		return VLANConfigResp{}, err
	}
	defer s.unlockOp()

	ports, err := parseVLANBroadcastPorts(req.BroadcastPorts)
	if err != nil {
		return VLANConfigResp{}, err
	}
	sha, err := normalizeVLANSHA256(req.WintunSHA256)
	if err != nil {
		return VLANConfigResp{}, err
	}
	stunServers, err := parseVLANCustomSTUNServers(req.P2PCustomSTUNServers)
	if err != nil {
		return VLANConfigResp{}, err
	}
	if req.AutoEnableOnVLANChannel && !req.AcceptedRisk {
		return VLANConfigResp{}, invalidArg("must accept experimental VLAN risk notice before enabling auto mode")
	}
	if req.P2PEnabled && !req.P2PAcceptedPrivacyRisk {
		return VLANConfigResp{}, invalidArg("must accept P2P privacy risk notice before enabling direct connection")
	}

	cur, err := s.loadVLANSettings()
	if err != nil {
		return VLANConfigResp{}, err
	}
	enableSTUN := cur.P2PEnableSTUN
	if req.P2PEnableSTUN != nil {
		enableSTUN = *req.P2PEnableSTUN
	}
	enableUPnP := cur.P2PEnableUPnP
	if req.P2PEnableUPnP != nil {
		enableUPnP = *req.P2PEnableUPnP
	}

	next := storage.VLANSettings{
		AcceptedRisk:            req.AcceptedRisk,
		AutoEnableOnVLANChannel: req.AutoEnableOnVLANChannel,
		AllowJumbo:              req.AllowJumbo,
		BroadcastPorts:          formatVLANBroadcastPorts(ports),
		WintunPath:              strings.TrimSpace(req.WintunPath),
		WintunSHA256:            sha,
		AllowUnsignedWintun:     req.AllowUnsignedWintun,
		P2PAcceptedPrivacyRisk:  req.P2PAcceptedPrivacyRisk,
		P2PEnabled:              req.P2PEnabled,
		P2PEnableSTUN:           enableSTUN,
		P2PEnableUPnP:           enableUPnP,
		P2PCustomSTUNServers:    strings.Join(stunServers, ","),
	}

	if _, err := s.app.store.Settings.Update(func(st *storage.Settings) error {
		st.VLAN = next
		return nil
	}); err != nil {
		return VLANConfigResp{}, mapError(err)
	}

	if sess, err := s.app.currentSession(req.SessionID); err == nil && sess != nil {
		if !sess.cli.VLANStatus().Enabled {
			_ = sess.cli.ConfigureVLAN(buildClientVLANConfig(next))
		}
		if next.AutoEnableOnVLANChannel {
			s.mu.Lock()
			s.tunAutoAttempted = false
			s.mu.Unlock()
		}
		s.applyAutoPolicyLocked(ctx, sess, true)
	}

	return s.configRespFromSettings(next), nil
}

func (s *VLANService) InspectWintun(_ context.Context, req VLANInspectWintunReq) (VLANInspectWintunResp, error) {
	if !isVLANPlatformSupported() {
		return VLANInspectWintunResp{
			Supported: false,
			Error:     client.ErrVLANUnsupported.Error(),
		}, nil
	}
	sha, err := normalizeVLANSHA256(req.WintunSHA256)
	if err != nil {
		return VLANInspectWintunResp{
			Supported: client.VLANTUNSupported(),
			Embedded:  client.VLANTUNEmbedded(),
			Elevated:  client.VLANTUNIsElevated(),
			Error:     err.Error(),
		}, nil
	}
	info := client.InspectWintunDLL(client.VLANTUNConfig{
		WintunPath:          strings.TrimSpace(req.WintunPath),
		WintunSHA256:        sha,
		ExtractDir:          s.wintunExtractDir(),
		AllowUnsignedWintun: req.AllowUnsignedWintun,
	})
	return VLANInspectWintunResp{
		Supported:         info.Supported,
		Embedded:          info.Embedded,
		Elevated:          info.Elevated,
		Path:              info.Path,
		SHA256:            info.SHA256,
		AuthenticodeValid: info.AuthenticodeValid,
		Error:             info.Error,
	}, nil
}

func (s *VLANService) GetStatus(_ context.Context, req VLANGetStatusReq) (VLANStatusResp, error) {
	sess, err := s.app.currentSession(req.SessionID)
	if err != nil {
		return VLANStatusResp{}, err
	}
	if req.Probe && sess != nil && sess.cli.VLANStatus().Enabled {
		now := time.Now()
		s.mu.Lock()
		shouldProbe := now.Sub(s.lastProbeAt) >= 2*time.Second
		if shouldProbe {
			s.lastProbeAt = now
		}
		s.mu.Unlock()
		if shouldProbe {
			_ = sess.cli.ProbeVLANPeers()
		}
	}
	return s.snapshotStatus(sess), nil
}

func (s *VLANService) Rekey(ctx context.Context, req VLANRekeyReq) (VLANStatusResp, error) {
	if err := s.lockOp(ctx); err != nil {
		return VLANStatusResp{}, err
	}
	defer s.unlockOp()

	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VLANStatusResp{}, err
	}
	if err := sess.cli.RekeyVLAN(ctx); err != nil {
		s.setFeedback("", friendlyVLANError(err))
		return VLANStatusResp{}, mapError(err)
	}
	s.setFeedback("已触发会话密钥轮换。", "")
	snap := s.snapshotStatus(sess)
	s.emitState(sess.id, snap)
	return snap, nil
}

// RetryP2P clears direct-connection backoff locks and triggers a retry for ClientID (or all peers when 0).
func (s *VLANService) RetryP2P(ctx context.Context, req VLANRetryP2PReq) (VLANStatusResp, error) {
	if err := s.lockOp(ctx); err != nil {
		return VLANStatusResp{}, err
	}
	defer s.unlockOp()

	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VLANStatusResp{}, err
	}
	if !sess.cli.VLANStatus().Enabled {
		s.setFeedback("", friendlyVLANError(client.ErrVLANDisabled))
		return VLANStatusResp{}, mapError(client.ErrVLANDisabled)
	}
	if !sess.cli.VLANP2PStatus().Enabled {
		s.setFeedback("当前会话未开启点对点直连。", "")
		snap := s.snapshotStatus(sess)
		s.emitState(sess.id, snap)
		return snap, nil
	}
	sess.cli.RetryVLANP2P(ctx, protocol.ClientId(req.ClientID))
	s.setFeedback("已重新发起直连尝试。", "")
	snap := s.snapshotStatus(sess)
	s.emitState(sess.id, snap)
	return snap, nil
}

func (s *VLANService) StartTUN(ctx context.Context, req VLANStartTUNReq) (VLANStatusResp, error) {
	if err := s.lockOp(ctx); err != nil {
		return VLANStatusResp{}, err
	}
	defer s.unlockOp()

	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VLANStatusResp{}, err
	}
	vcfg, err := s.loadVLANSettings()
	if err != nil {
		return VLANStatusResp{}, err
	}
	if err := s.startTUNInternal(sess, vcfg); err != nil {
		s.setFeedback("", friendlyVLANError(err))
		return VLANStatusResp{}, mapError(err)
	}
	s.setFeedback("虚拟网卡已启动。", "")
	snap := s.snapshotStatus(sess)
	s.emitState(sess.id, snap)
	return snap, nil
}

func (s *VLANService) StopTUN(ctx context.Context, req VLANStopTUNReq) (VLANStatusResp, error) {
	if err := s.lockOp(ctx); err != nil {
		return VLANStatusResp{}, err
	}
	defer s.unlockOp()

	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return VLANStatusResp{}, err
	}
	if err := sess.cli.StopVLANTUN(); err != nil {
		s.setFeedback("", friendlyVLANError(err))
		return VLANStatusResp{}, mapError(err)
	}
	s.setFeedback("虚拟网卡已停止并卸载。", "")
	snap := s.snapshotStatus(sess)
	s.emitState(sess.id, snap)
	return snap, nil
}

func (s *VLANService) startTUNInternal(sess *activeSession, vcfg storage.VLANSettings) error {
	tcfg, err := s.buildClientTUNConfig(vcfg)
	if err != nil {
		return err
	}
	if sess.cli.VLANTUNStatus().Running {
		return nil
	}
	return sess.cli.StartVLANTUN(tcfg)
}

func (s *VLANService) resetRateStateLocked() {
	s.lastProbeAt = time.Time{}
	s.lastRateAt = time.Time{}
	s.lastTXBytes = 0
	s.lastRXBytes = 0
	s.lastDropped = 0
	s.lastTXBPS = 0
	s.lastRXBPS = 0
	s.lastDropRate = 0
	s.lastScreenTXBytes = 0
	s.lastScreenRXBytes = 0
	s.lastScreenTXBPS = 0
	s.lastScreenRXBPS = 0
}

func (s *VLANService) onDisconnected(sessionID string) {
	s.mu.Lock()
	s.tunAutoAttempted = false
	s.lastError = ""
	s.lastNotice = ""
	s.resetRateStateLocked()
	s.mu.Unlock()
	snap := s.snapshotStatus(nil)
	s.emitState(sessionID, snap)
}

func (s *VLANService) onChannelStateChanged(sessionID string, _ uint64) {
	if !isVLANPlatformSupported() {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	baseCtx := s.baseCtx
	s.mu.Unlock()

	s.app.wg.Add(1)
	go func() {
		defer s.app.wg.Done()
		ctx, cancel := context.WithTimeout(baseCtx, 10*time.Second)
		defer cancel()
		if err := s.lockOp(ctx); err != nil {
			return
		}
		defer s.unlockOp()

		sess, err := s.app.currentSession(sessionID)
		if err != nil || sess == nil {
			return
		}
		s.applyAutoPolicyLocked(ctx, sess, false)
	}()
}

// applyAutoPolicyLocked enforces: VLAN active <=> (local setting enabled && risk accepted) && channel ends with "_vlan".
func (s *VLANService) applyAutoPolicyLocked(ctx context.Context, sess *activeSession, emitIfUnchanged bool) {
	if !isVLANPlatformSupported() || sess == nil {
		return
	}
	vcfg, err := s.loadVLANSettings()
	if err != nil {
		return
	}
	chID, chName := currentChannel(sess)
	if chID == 0 {
		return
	}
	localEnabled := vcfg.AcceptedRisk && vcfg.AutoEnableOnVLANChannel
	isVLANCh := isVLANChannelName(chName)
	shouldBeActive := localEnabled && isVLANCh

	s.mu.Lock()
	tunAttempted := s.tunAutoAttempted
	s.mu.Unlock()

	curEnabled := sess.cli.VLANStatus().Enabled
	changed := false

	if shouldBeActive {
		if !curEnabled {
			if err := sess.cli.ConfigureVLAN(buildClientVLANConfig(vcfg)); err == nil {
				if err := sess.cli.EnableVLAN(ctx); err != nil {
					s.setFeedback("", friendlyVLANError(err))
					changed = true
				} else {
					s.mu.Lock()
					s.tunAutoAttempted = false
					s.lastError = ""
					s.lastNotice = fmt.Sprintf("已进入 _vlan 频道“%s”，虚拟局域网已启动（仅对本机生效）。", chName)
					s.mu.Unlock()
					curEnabled = true
					tunAttempted = false
					changed = true
				}
			}
		}
		if curEnabled && !tunAttempted && client.VLANTUNSupported() && !sess.cli.VLANTUNStatus().Running {
			s.mu.Lock()
			s.tunAutoAttempted = true
			s.mu.Unlock()
			if !client.VLANTUNIsElevated() {
				s.setFeedback(
					fmt.Sprintf("已进入 _vlan 频道“%s”，虚拟局域网已启动；但当前未以管理员身份运行，虚拟网卡未启动。", chName),
					"",
				)
				changed = true
			} else if err := s.startTUNInternal(sess, vcfg); err != nil {
				s.setFeedback(
					fmt.Sprintf("已进入 _vlan 频道“%s”，虚拟局域网已启动，但虚拟网卡未启动。", chName),
					friendlyVLANError(err),
				)
				changed = true
			} else {
				s.setFeedback(
					fmt.Sprintf("已进入 _vlan 频道“%s”，虚拟局域网与虚拟网卡已启动。", chName),
					"",
				)
				changed = true
			}
		}
	} else if curEnabled {
		_ = sess.cli.DisableVLAN(ctx)
		s.mu.Lock()
		s.tunAutoAttempted = false
		s.lastError = ""
		if !localEnabled {
			s.lastNotice = "已关闭本地虚拟局域网开关，已停止并清理会话密钥。"
		} else {
			s.lastNotice = fmt.Sprintf("已离开 _vlan 频道（当前“%s”），虚拟局域网已停止并清理会话密钥。", chName)
		}
		s.mu.Unlock()
		changed = true
	} else {
		s.mu.Lock()
		s.tunAutoAttempted = false
		s.mu.Unlock()
	}

	if changed || emitIfUnchanged {
		s.emitState(sess.id, s.snapshotStatus(sess))
	}
}

func currentChannel(sess *activeSession) (uint64, string) {
	if sess == nil {
		return 0, ""
	}
	b := sess.cli.Book()
	me, ok := b.OwnClient()
	if !ok || me.Channel == 0 {
		return 0, ""
	}
	return uint64(me.Channel), channelNameOrID(b, me.Channel)
}

func (s *VLANService) setFeedback(notice, lastErr string) {
	s.mu.Lock()
	if notice != "" {
		s.lastNotice = notice
	}
	s.lastError = lastErr
	s.mu.Unlock()
}

func (s *VLANService) emitState(sessionID string, status VLANStatusResp) {
	s.app.bus.publish(Event{
		Name:      EventVLANStateChanged,
		SessionID: sessionID,
		At:        time.Now().UTC(),
		Payload:   VLANStateChangedEvent{Status: status},
	})
}

func (s *VLANService) snapshotStatus(sess *activeSession) VLANStatusResp {
	supported := isVLANPlatformSupported()
	vcfg, _ := s.loadVLANSettings()

	s.mu.Lock()
	notice := s.lastNotice
	lastErr := s.lastError
	s.mu.Unlock()

	resp := VLANStatusResp{
		Supported:    supported,
		TUNSupported: supported && client.VLANTUNSupported(),
		TUNEmbedded:  supported && client.VLANTUNEmbedded(),
		TUNElevated:  supported && client.VLANTUNIsElevated(),
		AllowJumbo:   vcfg.AllowJumbo,
		Notice:       notice,
		LastError:    lastErr,
	}
	if sess == nil {
		return resp
	}

	chID, chName := currentChannel(sess)
	resp.Connected = true
	resp.CurrentChannelID = chID
	resp.CurrentChannelName = chName
	resp.CurrentChannelIsVLAN = isVLANChannelName(chName)

	st := sess.cli.VLANStatus()
	p2pSt := sess.cli.VLANP2PStatus()
	p2pByID := make(map[protocol.ClientId]client.VLANP2PPeerStatus, len(p2pSt.Peers))
	for _, pp := range p2pSt.Peers {
		p2pByID[pp.ClientID] = pp
	}
	peers := make([]VLANPeerDTO, len(st.Peers))
	var establishedCount int
	var rttSum, maxRTT, maxLoss float64
	var rttCount int
	for i, p := range st.Peers {
		if p.Established {
			establishedCount++
			if p.RTTMs > 0 {
				rttSum += p.RTTMs
				rttCount++
				if p.RTTMs > maxRTT {
					maxRTT = p.RTTMs
				}
			}
			if p.ProbeLossPct > maxLoss {
				maxLoss = p.ProbeLossPct
			}
		}
		pathMode := p.PathMode
		p2pState := p.P2PState
		p2pMTU := p.P2PMTU
		directRTT := p.DirectRTTMs
		var backoffLocked bool
		var fallbackReason string
		if pp, ok := p2pByID[p.ClientID]; ok {
			if pathMode == "" {
				pathMode = pp.PathMode
			}
			if p2pState == "" {
				p2pState = pp.State
			}
			if p2pMTU == 0 {
				p2pMTU = pp.MaxPayload
			}
			if directRTT == 0 {
				directRTT = pp.DirectRTTMs
			}
			backoffLocked = pp.BackoffLocked
			fallbackReason = pp.FallbackReason
		}
		peers[i] = VLANPeerDTO{
			ClientID:       uint16(p.ClientID),
			UID:            string(p.UID),
			VIP:            p.VIP,
			Established:    p.Established,
			Epoch:          p.Epoch,
			HasGroupKey:    p.HasGroupKey,
			MTU:            p.MTU,
			Frag:           p.Frag,
			Jumbo:          p.Jumbo,
			PathMode:       pathMode,
			P2PState:       p2pState,
			P2PMTU:         p2pMTU,
			DirectRTTMs:    directRTT,
			BackoffLocked:  backoffLocked,
			FallbackReason: fallbackReason,
			LastSeen:       p.LastSeen,
			RTTMs:          p.RTTMs,
			ProbeLossPct:   p.ProbeLossPct,
		}
	}
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].ClientID != peers[j].ClientID {
			return peers[i].ClientID < peers[j].ClientID
		}
		return peers[i].VIP < peers[j].VIP
	})

	droppedTotal := st.DecryptErrors + st.ReplayDrops + st.MalformedFrames +
		st.FragTimeouts + st.FragErrors + st.DroppedRateLimit + st.DroppedVoiceYield +
		st.DroppedInvalidCtrl + st.DroppedCrossChannel + st.DroppedNodeLimit + st.SigErrors + st.CtrlRateDrops

	screenSt := sess.cli.ScreenShareStatus()
	var txBPS, rxBPS, dropRate, screenTXBPS, screenRXBPS uint64
	now := time.Now()
	s.mu.Lock()
	if !st.Enabled {
		s.resetRateStateLocked()
	} else {
		if !s.lastRateAt.IsZero() && st.TXBytes >= s.lastTXBytes && st.RXBytes >= s.lastRXBytes && droppedTotal >= s.lastDropped {
			if dt := now.Sub(s.lastRateAt).Seconds(); dt >= 0.5 {
				s.lastTXBPS = uint64(float64(st.TXBytes-s.lastTXBytes) / dt)
				s.lastRXBPS = uint64(float64(st.RXBytes-s.lastRXBytes) / dt)
				s.lastDropRate = uint64(float64(droppedTotal-s.lastDropped) / dt)
				if screenSt.TXBytes >= s.lastScreenTXBytes {
					s.lastScreenTXBPS = uint64(float64(screenSt.TXBytes-s.lastScreenTXBytes) / dt)
				} else {
					s.lastScreenTXBPS = 0
				}
				if screenSt.RXBytes >= s.lastScreenRXBytes {
					s.lastScreenRXBPS = uint64(float64(screenSt.RXBytes-s.lastScreenRXBytes) / dt)
				} else {
					s.lastScreenRXBPS = 0
				}
				s.lastRateAt = now
				s.lastTXBytes = st.TXBytes
				s.lastRXBytes = st.RXBytes
				s.lastDropped = droppedTotal
				s.lastScreenTXBytes = screenSt.TXBytes
				s.lastScreenRXBytes = screenSt.RXBytes
			}
		} else {
			s.lastRateAt = now
			s.lastTXBytes = st.TXBytes
			s.lastRXBytes = st.RXBytes
			s.lastDropped = droppedTotal
			s.lastScreenTXBytes = screenSt.TXBytes
			s.lastScreenRXBytes = screenSt.RXBytes
		}
		txBPS = s.lastTXBPS
		rxBPS = s.lastRXBPS
		dropRate = s.lastDropRate
		screenTXBPS = s.lastScreenTXBPS
		screenRXBPS = s.lastScreenRXBPS
	}
	s.mu.Unlock()

	var avgRTT float64
	if rttCount > 0 {
		avgRTT = rttSum / float64(rttCount)
	}
	quality := classifyVLANQuality(st.Enabled, establishedCount, rttCount, maxRTT, maxLoss, dropRate)

	tun := sess.cli.VLANTUNStatus()
	resp.Enabled = st.Enabled
	resp.P2PEnabled = p2pSt.Enabled
	resp.InputMuteLocalOnly = sess.cli.VLANInputMuteKeptLocal()
	resp.OutputMuteLocalOnly = sess.cli.VLANOutputMuteKeptLocal()
	resp.OwnVIP = st.OwnVIP
	resp.OwnEpoch = st.OwnEpoch
	resp.MTU = st.MTU
	resp.Peers = peers
	resp.TXPackets = st.TXPackets
	resp.TXBytes = st.TXBytes
	resp.RXPackets = st.RXPackets
	resp.RXBytes = st.RXBytes
	resp.TXBytesPerSec = txBPS
	resp.RXBytesPerSec = rxBPS
	resp.ScreenTXPackets = screenSt.TXPackets
	resp.ScreenTXBytes = screenSt.TXBytes
	resp.ScreenRXPackets = screenSt.RXPackets
	resp.ScreenRXBytes = screenSt.RXBytes
	resp.ScreenTXBytesPerSec = screenTXBPS
	resp.ScreenRXBytesPerSec = screenRXBPS
	resp.DroppedTotal = droppedTotal
	resp.DroppedPerSec = dropRate
	resp.DecryptErrors = st.DecryptErrors
	resp.ReplayDrops = st.ReplayDrops
	resp.MalformedFrames = st.MalformedFrames
	resp.FragTimeouts = st.FragTimeouts
	resp.FragErrors = st.FragErrors
	resp.DroppedRateLimit = st.DroppedRateLimit
	resp.DroppedInvalidCtrl = st.DroppedInvalidCtrl
	resp.DroppedCrossChannel = st.DroppedCrossChannel
	resp.AvgRTTMs = avgRTT
	resp.MaxRTTMs = maxRTT
	resp.ProbeLossPct = maxLoss
	resp.Quality = quality
	resp.SigErrors = st.SigErrors
	resp.CtrlFlood524 = st.CtrlFlood524
	resp.KeepalivesSent = st.KeepalivesSent
	resp.ExpiredPeers = st.ExpiredPeers
	resp.RekeyCount = st.RekeyCount
	resp.Warnings = translateVLANWarnings(st.Warnings)
	resp.TUN = VLANTUNStatusDTO{
		Running:                tun.Running,
		AdapterName:            tun.AdapterName,
		VIP:                    tun.VIP,
		Subnet:                 tun.Subnet,
		MTU:                    tun.MTU,
		TCPMSS:                 tun.TCPMSS,
		BroadcastPorts:         append([]uint16(nil), tun.BroadcastPorts...),
		TXPackets:              tun.TXPackets,
		TXBytes:                tun.TXBytes,
		RXPackets:              tun.RXPackets,
		RXBytes:                tun.RXBytes,
		TXBroadcastPackets:     tun.TXBroadcastPackets,
		RXBroadcastPackets:     tun.RXBroadcastPackets,
		TXMSSClamped:           tun.TXMSSClamped,
		RXMSSClamped:           tun.RXMSSClamped,
		DroppedNonIPv4:         tun.DroppedNonIPv4,
		DroppedMalformed:       tun.DroppedMalformed,
		DroppedSpoofedTX:       tun.DroppedSpoofedTX,
		DroppedSpoofedRX:       tun.DroppedSpoofedRX,
		DroppedNoRoute:         tun.DroppedNoRoute,
		DroppedOversized:       tun.DroppedOversized,
		DroppedBroadcastDenied: tun.DroppedBroadcastDenied,
		DroppedBroadcastRate:   tun.DroppedBroadcastRate,
		TXErrors:               tun.TXErrors,
		RXErrors:               tun.RXErrors,
	}
	return resp
}

func classifyVLANQuality(enabled bool, established, rttCount int, maxRTTMs, lossPct float64, dropPerSec uint64) string {
	if !enabled {
		return ""
	}
	if established == 0 {
		return "waiting"
	}
	if maxRTTMs > 160 || lossPct >= 8 || dropPerSec > 15 {
		return "poor"
	}
	if maxRTTMs > 80 || lossPct >= 2 || dropPerSec > 2 {
		return "fair"
	}
	if rttCount == 0 {
		return "probing"
	}
	return "good"
}

func translateVLANWarnings(raw []string) []string {
	if len(raw) == 0 {
		return nil
	}
	out := make([]string, 0, len(raw))
	for _, w := range raw {
		switch {
		case strings.Contains(w, "jumbo mismatch"):
			out = append(out, "检测到对端高吞吐模式设置与本机不一致，请确保双方开关状态相同。")
		case strings.Contains(w, "NlMtu >= 576"):
			out = append(out, "系统网卡最小传输单元不能低于 576 字节，已自动调整。")
		case strings.Contains(w, "without Authenticode check or SHA-256 pin"):
			out = append(out, "当前虚拟网卡驱动跳过了签名与哈希校验，存在安全风险。")
		default:
			out = append(out, strings.TrimSpace(w))
		}
	}
	return out
}

func friendlyVLANError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, client.ErrVLANTUNRequiresAdmin):
		return "启动虚拟网卡需要管理员权限，请以管理员身份重新启动客户端。"
	case errors.Is(err, client.ErrVLANWintunVerification):
		return "虚拟网卡驱动校验未通过或未找到，请确认已准备官方签名的 wintun.dll。"
	case errors.Is(err, client.ErrVLANTUNUnsupported), errors.Is(err, client.ErrVLANUnsupported):
		return "当前构建未包含虚拟网卡支持，需使用实验构建标签编译。"
	case errors.Is(err, client.ErrVLANDisabled):
		return "请先开启虚拟局域网后再执行此操作。"
	default:
		return err.Error()
	}
}
