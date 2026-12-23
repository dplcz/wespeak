package store

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"ts3client/service"
)

// Numeric inputs keep their text while editing. A blank optional number is
// omitted, whereas a typed zero is an explicit reset.
type ChannelAdvancedForm struct {
	IconIDStr, NeededTalkPowerStr, NeededSubscribePowerStr string
	PhoneticName, MaxFamilyClientsStr, DeleteDelayStr      string
	IsDefault                                              bool
	Encryption                                             int // 0 unspecified, 1 encrypted, 2 unencrypted
}

type ServerAdvancedForm struct {
	HostBannerURL, HostBannerGfxURL, HostBannerIntervalStr                     string
	HostBannerMode                                                             int
	HostButtonTooltip, HostButtonURL, HostButtonGfxURL                         string
	IconIDStr                                                                  string
	VoiceEncryptionMode                                                        string
	DefaultServerGroupStr, DefaultChannelGroupStr, DefaultChannelAdminGroupStr string
	MinClientVersionStr, MinAndroidVersionStr, MinIOSVersionStr                string
	AntifloodTickStr, AntifloodCommandStr, AntifloodIPStr, AntifloodPluginStr  string
	ComplainCountStr, ComplainAutobanStr, ComplainRemoveStr                    string
}

func optionalNumber[T uint8 | uint32 | uint64](v *T) string {
	if v == nil {
		return ""
	}
	return strconv.FormatUint(uint64(*v), 10)
}

func positiveNumber(v uint64) string {
	if v == 0 {
		return ""
	}
	return strconv.FormatUint(v, 10)
}

func channelAdvancedForm(ch service.ChannelDTO) ChannelAdvancedForm {
	f := ChannelAdvancedForm{
		IconIDStr:          fmt.Sprint(ch.IconID),
		NeededTalkPowerStr: fmt.Sprint(ch.NeededTalkPower),
		// The channel list omits i_channel_needed_subscribe_power. Leave it
		// unknown so an unrelated edit never creates a permission override.
		PhoneticName:        ch.PhoneticName,
		MaxFamilyClientsStr: ch.MaxFamilyClients,
		DeleteDelayStr:      optionalNumber(ch.DeleteDelaySec),
		IsDefault:           ch.IsDefault,
	}
	switch strings.ToLower(ch.MaxFamilyClients) {
	case "inherited":
		f.MaxFamilyClientsStr = "-2"
	case "unlimited":
		f.MaxFamilyClientsStr = "-1"
	}
	if ch.IsUnencrypted != nil {
		f.Encryption = 1
		if *ch.IsUnencrypted {
			f.Encryption = 2
		}
	}
	return f
}

func serverEditorState(sessionID string, srv service.ServerSummaryDTO, seq uint64) ServerEditModalState {
	m := ServerEditModalState{
		Open:             true,
		SessionID:        sessionID,
		LoadSeq:          seq,
		Name:             srv.Name,
		WelcomeMessage:   srv.WelcomeMessage,
		HostMessage:      srv.HostMessage,
		HostMessageMode:  srv.HostMessageMode,
		MaxClientsStr:    positiveNumber(uint64(srv.MaxClients)),
		SecurityLevelStr: optionalNumber(srv.NeededSecurityLevel),
		HasPassword:      srv.HasPassword != nil && *srv.HasPassword,
		ServerAdvancedForm: ServerAdvancedForm{
			HostBannerURL:               srv.HostBannerURL,
			HostBannerGfxURL:            srv.HostBannerGfxURL,
			HostBannerIntervalStr:       fmt.Sprint(srv.HostBannerGfxIntervalSec),
			HostBannerMode:              int(srv.HostBannerMode),
			HostButtonTooltip:           srv.HostButtonTooltip,
			HostButtonURL:               srv.HostButtonURL,
			HostButtonGfxURL:            srv.HostButtonGfxURL,
			IconIDStr:                   fmt.Sprint(srv.IconID),
			VoiceEncryptionMode:         srv.VoiceEncryptionMode,
			DefaultServerGroupStr:       positiveNumber(srv.DefaultServerGroupID),
			DefaultChannelGroupStr:      positiveNumber(srv.DefaultChannelGroupID),
			DefaultChannelAdminGroupStr: optionalNumber(srv.DefaultChannelAdminGroupID),
			MinClientVersionStr:         optionalNumber(srv.MinClientVersion),
			MinAndroidVersionStr:        optionalNumber(srv.MinAndroidVersion),
			MinIOSVersionStr:            optionalNumber(srv.MinIOSVersion),
			AntifloodTickStr:            optionalNumber(srv.AntifloodPointsTickReduce),
			AntifloodCommandStr:         optionalNumber(srv.AntifloodPointsToCommandBlock),
			AntifloodIPStr:              optionalNumber(srv.AntifloodPointsToIPBlock),
			AntifloodPluginStr:          optionalNumber(srv.AntifloodPointsToPluginBlock),
			ComplainCountStr:            optionalNumber(srv.ComplainAutobanCount),
			ComplainAutobanStr:          optionalNumber(srv.ComplainAutobanTimeSec),
			ComplainRemoveStr:           optionalNumber(srv.ComplainRemoveTimeSec),
		},
	}
	if m.HostMessageMode == "" {
		m.HostMessageMode = "none"
	}
	m.initial = new(m)
	return m
}

func changedValue[T comparable](current, initial T) *T {
	if current == initial {
		return nil
	}
	return &current
}

func passwordEdit(password string, clear bool) *string {
	if clear {
		return new("")
	}
	return changedValue(password, "")
}

// Parse only changed inputs, retaining the first field-specific error. Never
// capture pointers to the live form in a request sent by a background worker.
type editParser struct{ err error }

func (p *editParser) number(label, raw, old string) *uint32 {
	return parseUnsigned[uint32](p, label, raw, old, 0, 1<<32-1)
}

func parseUnsigned[T uint8 | uint16 | uint32 | uint64](p *editParser, label, raw, old string, lo, hi uint64) *T {
	raw = strings.TrimSpace(raw)
	if p.err != nil || raw == "" || raw == old {
		return nil
	}
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || n < lo || n > hi {
		p.err = fmt.Errorf("%s需为 %d 到 %d 之间的整数", label, lo, hi)
		return nil
	}
	if strconv.FormatUint(n, 10) == old {
		return nil
	}
	return new(T(n))
}

func (p *editParser) signed(label, raw, old string, lo, hi int64) *int32 {
	raw = strings.TrimSpace(raw)
	if p.err != nil || raw == "" || raw == old {
		return nil
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	if err != nil || n < lo || n > hi {
		p.err = fmt.Errorf("%s需为 %d 到 %d 之间的整数", label, lo, hi)
		return nil
	}
	if strconv.FormatInt(n, 10) == old {
		return nil
	}
	return new(int32(n))
}

func (p *editParser) link(label, raw, old string) *string {
	raw = strings.TrimSpace(raw)
	if p.err != nil || raw == strings.TrimSpace(old) {
		return nil
	}
	if raw != "" {
		u, err := url.Parse(raw)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			p.err = fmt.Errorf("%s请填写不含账号密码的 HTTP 或 HTTPS 地址", label)
			return nil
		}
	}
	return &raw
}

var errNoAdminChanges = errors.New("没有需要保存的更改")

func (m ChannelEditorModalState) channelChanges() (service.EditChannelReq, error) {
	var old ChannelEditorModalState
	if m.initial != nil {
		old = *m.initial
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return service.EditChannelReq{}, errors.New("频道名称不能为空")
	}
	if m.IsDefault && (m.ChannelType != "permanent" || !m.ClearPassword && (m.Password != "" || m.HasPassword)) {
		return service.EditChannelReq{}, errors.New("默认频道必须为永久频道且不能设密码")
	}
	if old.IsDefault && !m.IsDefault {
		return service.EditChannelReq{}, errors.New("请在其他频道中设置新的默认频道")
	}
	capText := func(raw string) string {
		if strings.TrimSpace(raw) == "" {
			return "-1"
		}
		return raw
	}
	quality := func(v float64) uint8 { return uint8(min(max(int(v+0.5), 0), 10)) }
	p := editParser{}
	r := service.EditChannelReq{
		Name:                 changedValue(name, strings.TrimSpace(old.Name)),
		Topic:                changedValue(m.Topic, old.Topic),
		Description:          changedValue(m.Description, old.Description),
		Password:             passwordEdit(m.Password, m.ClearPassword),
		ChannelType:          changedValue(m.ChannelType, old.ChannelType),
		Codec:                changedValue(m.Codec, old.Codec),
		CodecQuality:         changedValue(quality(m.Quality), quality(old.Quality)),
		MaxClients:           p.signed("人数上限", capText(m.MaxClientsStr), capText(old.MaxClientsStr), -1, 65535),
		PhoneticName:         changedValue(m.PhoneticName, old.PhoneticName),
		IconID:               p.number("频道图标 ID", m.IconIDStr, old.IconIDStr),
		NeededTalkPower:      p.signed("发言权重", m.NeededTalkPowerStr, old.NeededTalkPowerStr, -1<<31, 1<<31-1),
		NeededSubscribePower: p.signed("订阅权重", m.NeededSubscribePowerStr, old.NeededSubscribePowerStr, -1<<31, 1<<31-1),
		IsDefault:            changedValue(m.IsDefault, old.IsDefault),
		MaxFamilyClients:     p.signed("含子频道人数上限", m.MaxFamilyClientsStr, old.MaxFamilyClientsStr, -2, 65535),
		DeleteDelaySec:       p.number("删除延迟", m.DeleteDelayStr, old.DeleteDelayStr),
	}
	if p.err != nil {
		return service.EditChannelReq{}, p.err
	}
	if m.Encryption != 0 && m.Encryption != old.Encryption {
		r.IsUnencrypted = new(m.Encryption == 2)
	}
	if !m.Editing {
		r.CodecQuality = new(quality(m.Quality))
		if r.MaxClients == nil {
			r.MaxClients = new(int32(-1))
		}
	} else if r == (service.EditChannelReq{}) {
		return r, errNoAdminChanges
	}
	r.SessionID, r.ChannelID = m.SessionID, m.ChannelID
	return r, nil
}

func (m ChannelEditorModalState) createRequest(r service.EditChannelReq) service.CreateChannelReq {
	return service.CreateChannelReq{
		SessionID:            m.SessionID,
		ParentID:             m.ParentID,
		Name:                 strings.TrimSpace(m.Name),
		Topic:                m.Topic,
		Description:          m.Description,
		Password:             m.Password,
		ChannelType:          m.ChannelType,
		Codec:                m.Codec,
		CodecQuality:         r.CodecQuality,
		MaxClients:           r.MaxClients,
		PhoneticName:         r.PhoneticName,
		IconID:               r.IconID,
		NeededTalkPower:      r.NeededTalkPower,
		NeededSubscribePower: r.NeededSubscribePower,
		IsDefault:            r.IsDefault,
		MaxFamilyClients:     r.MaxFamilyClients,
		DeleteDelaySec:       r.DeleteDelaySec,
		IsUnencrypted:        r.IsUnencrypted,
	}
}

func (m ServerEditModalState) serverChanges() (service.EditServerReq, error) {
	var old ServerEditModalState
	if m.initial != nil {
		old = *m.initial
	}
	name := strings.TrimSpace(m.Name)
	if name == "" {
		return service.EditServerReq{}, errors.New("服务器名称不能为空")
	}
	p := editParser{}
	r := service.EditServerReq{
		Name:                          changedValue(name, strings.TrimSpace(old.Name)),
		WelcomeMessage:                changedValue(m.WelcomeMessage, old.WelcomeMessage),
		HostMessage:                   changedValue(m.HostMessage, old.HostMessage),
		HostMessageMode:               changedValue(m.HostMessageMode, old.HostMessageMode),
		Password:                      passwordEdit(m.Password, m.ClearPassword),
		MaxClients:                    parseUnsigned[uint16](&p, "最大人数", m.MaxClientsStr, old.MaxClientsStr, 1, 65535),
		NeededIdentitySecurityLevel:   parseUnsigned[uint8](&p, "最低安全等级", m.SecurityLevelStr, old.SecurityLevelStr, 0, 64),
		HostBannerURL:                 p.link("横幅链接", m.HostBannerURL, old.HostBannerURL),
		HostBannerGfxURL:              p.link("横幅图片", m.HostBannerGfxURL, old.HostBannerGfxURL),
		HostBannerGfxIntervalSec:      p.number("横幅刷新间隔", m.HostBannerIntervalStr, old.HostBannerIntervalStr),
		HostBannerMode:                changedValue(uint8(m.HostBannerMode), uint8(old.HostBannerMode)),
		HostButtonTooltip:             changedValue(m.HostButtonTooltip, old.HostButtonTooltip),
		HostButtonURL:                 p.link("按钮链接", m.HostButtonURL, old.HostButtonURL),
		HostButtonGfxURL:              p.link("按钮图片", m.HostButtonGfxURL, old.HostButtonGfxURL),
		IconID:                        p.number("服务器图标 ID", m.IconIDStr, old.IconIDStr),
		VoiceEncryptionMode:           changedValue(m.VoiceEncryptionMode, old.VoiceEncryptionMode),
		DefaultServerGroupID:          parseUnsigned[uint64](&p, "默认服务器组", m.DefaultServerGroupStr, old.DefaultServerGroupStr, 1, 1<<64-1),
		DefaultChannelGroupID:         parseUnsigned[uint64](&p, "默认频道组", m.DefaultChannelGroupStr, old.DefaultChannelGroupStr, 1, 1<<64-1),
		DefaultChannelAdminGroupID:    parseUnsigned[uint64](&p, "默认频道管理员组", m.DefaultChannelAdminGroupStr, old.DefaultChannelAdminGroupStr, 1, 1<<64-1),
		MinClientVersion:              p.number("桌面最低版本", m.MinClientVersionStr, old.MinClientVersionStr),
		MinAndroidVersion:             p.number("Android 最低版本", m.MinAndroidVersionStr, old.MinAndroidVersionStr),
		MinIOSVersion:                 p.number("iOS 最低版本", m.MinIOSVersionStr, old.MinIOSVersionStr),
		AntifloodPointsTickReduce:     p.number("每次扣减积分", m.AntifloodTickStr, old.AntifloodTickStr),
		AntifloodPointsToCommandBlock: p.number("命令限制阈值", m.AntifloodCommandStr, old.AntifloodCommandStr),
		AntifloodPointsToIPBlock:      p.number("IP 限制阈值", m.AntifloodIPStr, old.AntifloodIPStr),
		AntifloodPointsToPluginBlock:  p.number("插件限制阈值", m.AntifloodPluginStr, old.AntifloodPluginStr),
		ComplainAutobanCount:          p.number("自动封禁投诉数", m.ComplainCountStr, old.ComplainCountStr),
		ComplainAutobanTimeSec:        p.number("自动封禁时长", m.ComplainAutobanStr, old.ComplainAutobanStr),
		ComplainRemoveTimeSec:         p.number("投诉保留时长", m.ComplainRemoveStr, old.ComplainRemoveStr),
	}
	if p.err != nil {
		return service.EditServerReq{}, p.err
	}
	if r == (service.EditServerReq{}) {
		return r, errNoAdminChanges
	}
	r.SessionID = m.SessionID
	return r, nil
}
