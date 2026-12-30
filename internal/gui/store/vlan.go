package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"ts3client/service"
)

// ErrElevationCancelled is returned by RelaunchElevated when the user cancels the OS elevation prompt (e.g. Windows UAC).
var ErrElevationCancelled = errors.New("elevation cancelled")

const (
	vlanPollInterval  = 1 * time.Second
	vlanRTTHistoryCap = 60
)

// VLANUIState holds desktop-only experimental channel VLAN settings and runtime snapshot.
// All mutations happen on the UI thread via DispatchUI.
type VLANUIState struct {
	Expanded            bool
	PopoverOpen         bool
	DetailsOpen         bool
	Loaded              bool
	Busy                bool
	Inspecting          bool
	Status              service.VLANStatusResp
	Config              service.VLANConfigResp
	RTTHistory          []float64
	BroadcastPortsInput string
	WintunPathInput     string
	WintunSHA256Input   string
	AllowUnsignedWintun bool
	WintunInfo          service.VLANInspectWintunResp
	WintunInspected     bool
	RiskDialogOpen      bool
	P2PAdvancedOpen     bool
	P2PRiskDialogOpen   bool
	P2PCustomSTUNInput  string
	Notice              string
	LastError           string
}

func (s *AppStore) initVLANSync() {
	if s == nil || s.App == nil || s.App.VLAN == nil {
		return
	}
	st, err := s.App.VLAN.GetStatus(context.Background(), service.VLANGetStatusReq{})
	if err != nil {
		return
	}
	cfg, err := s.App.VLAN.GetConfig(context.Background(), service.VLANGetConfigReq{})
	if err != nil {
		return
	}
	s.VLAN.Loaded = true
	s.VLAN.Status = st
	s.applyVLANConfig(cfg)
}

func (s *AppStore) applyVLANConfig(cfg service.VLANConfigResp) {
	s.VLAN.Config = cfg
	s.VLAN.BroadcastPortsInput = cfg.BroadcastPorts
	s.VLAN.WintunPathInput = cfg.WintunPath
	s.VLAN.WintunSHA256Input = cfg.WintunSHA256
	s.VLAN.AllowUnsignedWintun = cfg.AllowUnsignedWintun
	s.VLAN.P2PCustomSTUNInput = cfg.P2PCustomSTUNServers
}

func (s *AppStore) activeSessionID() string {
	return s.ActiveSessionID
}

// ApplyVLANEvent applies a pushed EventVLANStateChanged event on the UI thread.
func (s *AppStore) ApplyVLANEvent(ev service.VLANStateChangedEvent) {
	prevEnabled := s.VLAN.Status.Enabled
	prevNotice := s.VLAN.Status.Notice
	prevErr := s.VLAN.Status.LastError
	s.VLAN.Status = ev.Status
	s.VLAN.Loaded = true
	s.recordVLANRTTSample(ev.Status)
	if ev.Status.Notice != "" {
		s.VLAN.Notice = ev.Status.Notice
	}
	if ev.Status.LastError != "" {
		s.VLAN.LastError = ev.Status.LastError
	} else if ev.Status.Enabled != prevEnabled {
		s.VLAN.LastError = ""
	}

	if ev.Status.Enabled || s.VLAN.Expanded || s.VLAN.PopoverOpen {
		s.startVLANPolling()
	} else {
		s.stopVLANPolling()
	}

	if ev.Status.LastError != "" && ev.Status.LastError != prevErr {
		s.PushToast(ToastNotice{
			Title:       "虚拟局域网提示",
			Description: ev.Status.LastError,
			Type:        "warning",
		})
	} else if ev.Status.Notice != "" && ev.Status.Notice != prevNotice && ev.Status.Enabled != prevEnabled {
		s.PushToast(ToastNotice{
			Title:       "虚拟局域网",
			Description: ev.Status.Notice,
			Type:        "info",
		})
	}
}

// OpenVLANSettings navigates directly to Settings and expands the VLAN configuration card.
func (s *AppStore) OpenVLANSettings() {
	s.VLAN.PopoverOpen = false
	s.VLAN.Expanded = true
	s.RefreshVLANStatus()
	s.startVLANPolling()
	s.Navigate(PageSettings)
}

func (s *AppStore) recordVLANRTTSample(st service.VLANStatusResp) {
	if !st.Enabled {
		s.VLAN.RTTHistory = nil
		return
	}
	if st.AvgRTTMs <= 0 {
		return
	}
	s.VLAN.RTTHistory = append(s.VLAN.RTTHistory, st.AvgRTTMs)
	if len(s.VLAN.RTTHistory) > vlanRTTHistoryCap {
		s.VLAN.RTTHistory = append([]float64(nil), s.VLAN.RTTHistory[len(s.VLAN.RTTHistory)-vlanRTTHistoryCap:]...)
	}
}

// ToggleVLANExpanded expands or collapses the experimental VLAN card in Settings.
func (s *AppStore) ToggleVLANExpanded() {
	s.VLAN.Expanded = !s.VLAN.Expanded
	if s.VLAN.Expanded {
		s.RefreshVLANStatus()
		s.startVLANPolling()
	} else if !s.VLAN.Status.Enabled && !s.VLAN.PopoverOpen {
		s.stopVLANPolling()
	}
}

// RefreshVLANStatus asynchronously fetches the latest VLAN status and config snapshots.
func (s *AppStore) RefreshVLANStatus() {
	if s == nil || s.App == nil || s.App.VLAN == nil {
		return
	}
	sessID := s.activeSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		st, stErr := s.App.VLAN.GetStatus(ctx, service.VLANGetStatusReq{SessionID: sessID})
		cfg, cfgErr := s.App.VLAN.GetConfig(ctx, service.VLANGetConfigReq{})
		s.DispatchUI(func() {
			if stErr == nil {
				s.VLAN.Status = st
				s.VLAN.Loaded = true
				s.recordVLANRTTSample(st)
			}
			if cfgErr == nil {
				if !s.VLAN.Busy {
					s.applyVLANConfig(cfg)
				} else {
					s.VLAN.Config = cfg
				}
			}
		})
	}()
}

// SetVLANEnabled toggles the local VLAN switch. VLAN actually runs only when
// both this local setting is on AND the current channel name ends with _vlan.
func (s *AppStore) SetVLANEnabled(on bool) {
	if on && !s.VLAN.Config.AcceptedRisk {
		s.VLAN.RiskDialogOpen = true
		return
	}
	note := "已关闭本地虚拟局域网开关。"
	if on {
		if s.VLAN.Status.Connected && s.VLAN.Status.CurrentChannelIsVLAN {
			note = "已开启虚拟局域网，当前频道以 _vlan 结尾，正在启动。"
		} else {
			note = "已开启虚拟局域网开关，进入以 _vlan 结尾的频道后将自动启动。"
		}
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.AutoEnableOnVLANChannel = on
	}, note)
}

// ConfirmVLANRisk records acceptance of the risk notice and turns on the local VLAN switch.
func (s *AppStore) ConfirmVLANRisk() {
	s.VLAN.RiskDialogOpen = false
	note := "已开启虚拟局域网开关，进入以 _vlan 结尾的频道后将自动启动。"
	if s.VLAN.Status.Connected && s.VLAN.Status.CurrentChannelIsVLAN {
		note = "已开启虚拟局域网，当前频道以 _vlan 结尾，正在启动。"
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.AcceptedRisk = true
		req.AutoEnableOnVLANChannel = true
	}, note)
}

// CancelVLANRisk closes the risk confirmation modal without enabling VLAN.
func (s *AppStore) CancelVLANRisk() {
	s.VLAN.RiskDialogOpen = false
}

// SetVLANP2PEnabled toggles the opt-in direct connection switch.
// First enable requires explicit acknowledgement of the privacy risk modal.
func (s *AppStore) SetVLANP2PEnabled(on bool) {
	if on && !s.VLAN.Config.P2PAcceptedPrivacyRisk {
		s.VLAN.P2PRiskDialogOpen = true
		return
	}
	note := "已关闭点对点直连，将始终使用兼容转发。"
	if on {
		note = "已开启点对点直连（仅限信任的好友频道）。"
	}
	if s.VLAN.Status.Enabled {
		if on {
			note = "已开启点对点直连，将在下次进入 _vlan 频道或重开开关后生效。"
		} else {
			note = "已关闭点对点直连，将在下次进入 _vlan 频道或重开开关后生效。"
		}
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.P2PEnabled = on
	}, note)
}

// ConfirmVLANP2PRisk persists privacy-risk acceptance and turns on P2P direct connection.
func (s *AppStore) ConfirmVLANP2PRisk() {
	s.VLAN.P2PRiskDialogOpen = false
	note := "已开启点对点直连（仅限信任的好友频道）。"
	if s.VLAN.Status.Enabled {
		note = "已开启点对点直连，将在下次进入 _vlan 频道或重开开关后生效。"
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.P2PAcceptedPrivacyRisk = true
		req.P2PEnabled = true
	}, note)
}

// CancelVLANP2PRisk closes the P2P privacy risk modal without enabling direct connection.
func (s *AppStore) CancelVLANP2PRisk() {
	s.VLAN.P2PRiskDialogOpen = false
}

// SetVLANP2PEnableSTUN toggles whether external public-address discovery servers may be queried.
func (s *AppStore) SetVLANP2PEnableSTUN(on bool) {
	note := "已关闭公网地址探测服务，将仅尝试局域网与 IPv6 直连。"
	if on {
		note = "已允许使用公网地址探测服务。"
	}
	if s.VLAN.Status.Enabled {
		note += "下次进入 _vlan 频道或重开开关后生效。"
	}
	val := on
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.P2PEnableSTUN = &val
	}, note)
}

// SetVLANP2PEnableUPnP toggles automatic router port mapping for direct connections.
func (s *AppStore) SetVLANP2PEnableUPnP(on bool) {
	note := "已关闭路由器自动端口映射。"
	if on {
		note = "已允许路由器自动端口映射。"
	}
	if s.VLAN.Status.Enabled {
		note += "下次进入 _vlan 频道或重开开关后生效。"
	}
	val := on
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.P2PEnableUPnP = &val
	}, note)
}

// SaveVLANP2PCustomSTUN persists optional comma-separated host:port discovery server overrides.
func (s *AppStore) SaveVLANP2PCustomSTUN(raw string) {
	s.VLAN.P2PCustomSTUNInput = strings.TrimSpace(raw)
	note := "已清空自定义探测服务器地址，恢复内置默认。"
	if s.VLAN.P2PCustomSTUNInput != "" {
		note = "已保存自定义探测服务器地址。"
	}
	if s.VLAN.Status.Enabled {
		note += "下次进入 _vlan 频道或重开开关后生效。"
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.P2PCustomSTUNServers = s.VLAN.P2PCustomSTUNInput
	}, note)
}

// RetryVLANP2P clears direct-connection backoff and retries clientID (or all peers if 0).
func (s *AppStore) RetryVLANP2P(clientID uint16) {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Busy {
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	sessID := s.activeSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := s.App.VLAN.RetryP2P(ctx, service.VLANRetryP2PReq{
			SessionID: sessID,
			ClientID:  clientID,
		})
		s.DispatchUI(func() {
			s.VLAN.Busy = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.VLAN.Status = st
			s.VLAN.Notice = st.Notice
		})
	}()
}

// RekeyVLAN rotates the active VLAN session keys.
func (s *AppStore) RekeyVLAN() {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Busy {
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	sessID := s.activeSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		st, err := s.App.VLAN.Rekey(ctx, service.VLANRekeyReq{SessionID: sessID})
		s.DispatchUI(func() {
			s.VLAN.Busy = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.VLAN.Status = st
			s.VLAN.Notice = st.Notice
		})
	}()
}

// StartVLANTUN starts the Windows virtual network adapter using current settings.
// When the client is not elevated and an elevated relaunch hook is available, it triggers
// an OS-elevated relaunch instead of failing with an admin-privilege error.
func (s *AppStore) StartVLANTUN() {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Busy {
		return
	}
	if !s.VLAN.Status.TUNElevated && s.RelaunchElevated != nil {
		s.RelaunchElevatedForVLAN()
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	sessID := s.activeSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		st, err := s.App.VLAN.StartTUN(ctx, service.VLANStartTUNReq{SessionID: sessID})
		s.DispatchUI(func() {
			s.VLAN.Busy = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.VLAN.Status = st
			s.VLAN.Notice = st.Notice
		})
	}()
}

// RelaunchElevatedForVLAN restarts the desktop client with Administrator privileges so the
// Windows virtual network adapter can be started.
func (s *AppStore) RelaunchElevatedForVLAN() {
	if s == nil || s.VLAN.Busy {
		return
	}
	relaunch := s.RelaunchElevated
	if relaunch == nil {
		s.VLAN.LastError = "当前平台不支持自动提权重启，请以管理员身份手动启动客户端。"
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	s.VLAN.Notice = "正在请求管理员权限并重新启动客户端…"
	go func() {
		err := relaunch()
		s.DispatchUI(func() {
			if err == nil {
				s.VLAN.Notice = "已获管理员授权，正在重新启动客户端…"
				return
			}
			s.VLAN.Busy = false
			if errors.Is(err, ErrElevationCancelled) {
				s.VLAN.LastError = ""
				s.VLAN.Notice = "已取消管理员授权，当前客户端保持运行。"
				return
			}
			s.VLAN.Notice = ""
			s.VLAN.LastError = "无法以管理员权限重启客户端：" + err.Error()
		})
	}()
}

// StopVLANTUN stops and tears down the Windows virtual network adapter.
func (s *AppStore) StopVLANTUN() {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Busy {
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	sessID := s.activeSessionID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		st, err := s.App.VLAN.StopTUN(ctx, service.VLANStopTUNReq{SessionID: sessID})
		s.DispatchUI(func() {
			s.VLAN.Busy = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.VLAN.Status = st
			s.VLAN.Notice = st.Notice
		})
	}()
}

// InspectVLANWintun runs a pre-flight check (extraction if embedded, SHA-256, Authenticode, admin).
func (s *AppStore) InspectVLANWintun() {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Inspecting {
		return
	}
	s.VLAN.Inspecting = true
	s.VLAN.LastError = ""
	req := service.VLANInspectWintunReq{
		WintunPath:          strings.TrimSpace(s.VLAN.WintunPathInput),
		WintunSHA256:        strings.TrimSpace(s.VLAN.WintunSHA256Input),
		AllowUnsignedWintun: s.VLAN.AllowUnsignedWintun,
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		info, err := s.App.VLAN.InspectWintun(ctx, req)
		s.DispatchUI(func() {
			s.VLAN.Inspecting = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.VLAN.WintunInfo = info
			s.VLAN.WintunInspected = true
			s.VLAN.Status.TUNSupported = info.Supported
			s.VLAN.Status.TUNEmbedded = info.Embedded
			s.VLAN.Status.TUNElevated = info.Elevated
		})
	}()
}

// SetVLANAllowJumbo saves the opt-in high-throughput jumbo mode flag (default false).
func (s *AppStore) SetVLANAllowJumbo(on bool) {
	note := "已关闭高吞吐模式，将在下次进入 _vlan 频道或重开开关后生效。"
	if on {
		note = "已开启高吞吐模式（仅限自建服对比测试、两端需一致），下次进入 _vlan 频道或重开开关后生效。"
	}
	if !s.VLAN.Status.Enabled {
		if on {
			note = "已开启高吞吐模式（仅限自建服对比测试、两端需一致）。"
		} else {
			note = "已恢复标准兼容模式。"
		}
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.AllowJumbo = on
	}, note)
}

// SaveVLANBroadcastPorts persists the optional UDP LAN-discovery port allowlist.
func (s *AppStore) SaveVLANBroadcastPorts(raw string) {
	s.VLAN.BroadcastPortsInput = strings.TrimSpace(raw)
	note := "已清空局域网发现端口（默认拒绝全部广播）。"
	if s.VLAN.BroadcastPortsInput != "" {
		note = "已保存局域网发现端口，重启虚拟网卡后生效。"
	}
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.BroadcastPorts = s.VLAN.BroadcastPortsInput
	}, note)
}

// SaveVLANWintunOptions saves custom external wintun.dll path / SHA-256 / unsigned override.
func (s *AppStore) SaveVLANWintunOptions() {
	s.VLAN.WintunInspected = false
	s.updateVLANConfig(func(req *service.VLANUpdateConfigReq) {
		req.WintunPath = strings.TrimSpace(s.VLAN.WintunPathInput)
		req.WintunSHA256 = strings.TrimSpace(s.VLAN.WintunSHA256Input)
		req.AllowUnsignedWintun = s.VLAN.AllowUnsignedWintun
	}, "已保存驱动路径与校验设置。")
}

func (s *AppStore) updateVLANConfig(mutate func(*service.VLANUpdateConfigReq), notice string) {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.VLAN.Busy {
		return
	}
	s.VLAN.Busy = true
	s.VLAN.LastError = ""
	req := service.VLANUpdateConfigReq{
		SessionID:               s.activeSessionID(),
		AcceptedRisk:            s.VLAN.Config.AcceptedRisk,
		AutoEnableOnVLANChannel: s.VLAN.Config.AutoEnableOnVLANChannel,
		AllowJumbo:              s.VLAN.Config.AllowJumbo,
		BroadcastPorts:          s.VLAN.Config.BroadcastPorts,
		WintunPath:              s.VLAN.Config.WintunPath,
		WintunSHA256:            s.VLAN.Config.WintunSHA256,
		AllowUnsignedWintun:     s.VLAN.Config.AllowUnsignedWintun,
		P2PAcceptedPrivacyRisk:  s.VLAN.Config.P2PAcceptedPrivacyRisk,
		P2PEnabled:              s.VLAN.Config.P2PEnabled,
		P2PCustomSTUNServers:    s.VLAN.Config.P2PCustomSTUNServers,
	}
	if s.VLAN.Config.FixedMTU != 0 {
		enableSTUN := s.VLAN.Config.P2PEnableSTUN
		enableUPnP := s.VLAN.Config.P2PEnableUPnP
		req.P2PEnableSTUN = &enableSTUN
		req.P2PEnableUPnP = &enableUPnP
	}
	mutate(&req)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		cfg, err := s.App.VLAN.UpdateConfig(ctx, req)
		var st service.VLANStatusResp
		var stErr error
		if err == nil {
			st, stErr = s.App.VLAN.GetStatus(ctx, service.VLANGetStatusReq{SessionID: req.SessionID})
		}
		s.DispatchUI(func() {
			s.VLAN.Busy = false
			if err != nil {
				s.VLAN.LastError = formatVLANUIError(err)
				return
			}
			s.applyVLANConfig(cfg)
			if stErr == nil {
				s.VLAN.Status = st
			}
			if notice != "" {
				s.VLAN.Notice = notice
			}
		})
	}()
}

func (s *AppStore) startVLANPolling() {
	if s == nil || s.App == nil || s.App.VLAN == nil || s.vlanPollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.vlanPollCancel = cancel
	go func() {
		ticker := time.NewTicker(vlanPollInterval)
		defer ticker.Stop()
		tick := 0
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.IsWindowVisible() {
					continue
				}
				tick++
				probe := tick%2 == 0
				callCtx, callCancel := context.WithTimeout(ctx, 2*time.Second)
				st, err := s.App.VLAN.GetStatus(callCtx, service.VLANGetStatusReq{Probe: probe})
				callCancel()
				if err != nil {
					continue
				}
				s.DispatchUI(func() {
					s.VLAN.Status = st
					s.VLAN.Loaded = true
					s.recordVLANRTTSample(st)
					if !s.VLAN.Expanded && !s.VLAN.PopoverOpen && !st.Enabled {
						s.stopVLANPolling()
					}
				})
			}
		}
	}()
}

func (s *AppStore) stopVLANPolling() {
	if s.vlanPollCancel != nil {
		s.vlanPollCancel()
		s.vlanPollCancel = nil
	}
}

func formatVLANUIError(err error) string {
	if err == nil {
		return ""
	}
	switch service.CodeOf(err) {
	case service.ErrCodeVLANRequiresAdmin:
		return "启动虚拟网卡需要管理员权限，请以管理员身份重新启动客户端。"
	case service.ErrCodeVLANWintunVerify:
		return "虚拟网卡驱动校验未通过或未找到，请检查驱动文件与哈希值。"
	case service.ErrCodeVLANUnsupported:
		return "当前版本未包含虚拟网卡支持，需使用实验构建标签编译。"
	case service.ErrCodeVLANDisabled:
		return "请先开启虚拟局域网后再执行此操作。"
	case service.ErrCodeNotConnected:
		return "请先连接到自建服务器后再开启虚拟局域网。"
	default:
		msg := err.Error()
		if idx := strings.Index(msg, "] "); idx >= 0 && strings.HasPrefix(msg, "[") {
			msg = msg[idx+2:]
		}
		return msg
	}
}
