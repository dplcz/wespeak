package store

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"weak"

	"ts3client/service"
)

// Form keys for shared unsaved-change and saved-confirmation UI feedback.
const (
	FormKeyServerEdit    = "server-edit"
	FormKeyChannelEditor = "channel-editor"
	FormKeyClientDBDesc  = "clientdb-desc"
	FormKeyBookmark      = "bookmark"
	FormKeyProfile       = "profile"
	FormKeyUpdateMirror  = "update-mirror"
)

// IdentityFormKey returns the scoped feedback key for a specific identity record.
func IdentityFormKey(id string) string {
	return "identity:" + id
}

// BookmarkFormSnapshot captures the persisted baseline fields of BookmarkModalState.
type BookmarkFormSnapshot struct {
	EditingID        string
	Name             string
	Address          string
	Nickname         string
	IdentityID       string
	DefaultChannel   string
	AutoSubscribeAll bool
	Notes            string
}

// Snapshot extracts the comparable baseline fields from m.
func (m BookmarkModalState) Snapshot() BookmarkFormSnapshot {
	return BookmarkFormSnapshot{
		EditingID:        m.EditingID,
		Name:             strings.TrimSpace(m.Name),
		Address:          strings.TrimSpace(m.Address),
		Nickname:         strings.TrimSpace(m.Nickname),
		IdentityID:       m.IdentityID,
		DefaultChannel:   strings.TrimSpace(m.DefaultChannel),
		AutoSubscribeAll: m.AutoSubscribeAll,
		Notes:            strings.TrimSpace(m.Notes),
	}
}

// DirtyComparedTo reports whether m has edits relative to base (including newly typed secrets).
func (m BookmarkModalState) DirtyComparedTo(base BookmarkFormSnapshot) bool {
	if m.ServerPassword != "" || m.ChannelPassword != "" || m.DefaultToken != "" {
		return true
	}
	cur := m.Snapshot()
	cur.EditingID = base.EditingID
	return cur != base
}

// ProfileFormSnapshot captures the persisted baseline fields of ProfileModalState.
type ProfileFormSnapshot struct {
	Nickname         string
	Description      string
	ChannelCommander bool
	Away             bool
	AwayMessage      string
}

// Snapshot extracts the comparable baseline fields from m.
func (m ProfileModalState) Snapshot() ProfileFormSnapshot {
	return ProfileFormSnapshot{
		Nickname:         strings.TrimSpace(m.Nickname),
		Description:      m.Description,
		ChannelCommander: m.ChannelCommander,
		Away:             m.Away,
		AwayMessage:      m.AwayMessage,
	}
}

// DirtyComparedTo reports whether m has edits relative to base.
func (m ProfileModalState) DirtyComparedTo(base ProfileFormSnapshot) bool {
	return m.Snapshot() != base
}

type formFeedbackEntry struct {
	seq        uint64
	active     bool
	resetGen   uint64
	submitting bool
	submitGen  uint64
	snapshot   any
}

var (
	formFeedbackMu  sync.Mutex
	formFeedbackMap = make(map[weak.Pointer[AppStore]]map[string]formFeedbackEntry)
)

func pruneDeadFormFeedbackLocked() {
	for k := range formFeedbackMap {
		if k.Value() == nil {
			delete(formFeedbackMap, k)
		}
	}
}

func (s *AppStore) formFeedbackEntryLocked(form string, create bool) (map[string]formFeedbackEntry, formFeedbackEntry) {
	key := weak.Make(s)
	m := formFeedbackMap[key]
	if m == nil && create {
		pruneDeadFormFeedbackLocked()
		m = make(map[string]formFeedbackEntry)
		formFeedbackMap[key] = m
	}
	if m == nil {
		return nil, formFeedbackEntry{}
	}
	return m, m[form]
}

// MarkFormSaved records a successful save event so editors can clear dirty state and show brief confirmation.
func (s *AppStore) MarkFormSaved(form string) {
	s.MarkFormSavedWithSnapshot(form, nil)
}

// MarkFormSavedWithSnapshot records a successful save along with the persisted baseline snapshot.
func (s *AppStore) MarkFormSavedWithSnapshot(form string, snapshot any) {
	if s == nil || form == "" {
		return
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	m, entry := s.formFeedbackEntryLocked(form, true)
	entry.seq++
	entry.active = true
	entry.snapshot = snapshot
	m[form] = entry
}

// ClearFormSaved hides any active saved confirmation and advances the reset generation.
func (s *AppStore) ClearFormSaved(form string) {
	if s == nil || form == "" {
		return
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	m, entry := s.formFeedbackEntryLocked(form, true)
	entry.active = false
	entry.snapshot = nil
	entry.resetGen++
	entry.submitting = false
	entry.submitGen++
	m[form] = entry
}

// FormSavedState returns the monotonic save sequence, active flag, reset generation, and optional saved snapshot.
func (s *AppStore) FormSavedState(form string) (seq uint64, active bool, resetGen uint64, snapshot any) {
	if s == nil || form == "" {
		return 0, false, 0, nil
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	_, entry := s.formFeedbackEntryLocked(form, false)
	if !entry.active {
		return entry.seq, false, entry.resetGen, nil
	}
	return entry.seq, true, entry.resetGen, entry.snapshot
}

// BeginFormSubmit marks form as submitting and returns a generation token if not already submitting.
func (s *AppStore) BeginFormSubmit(form string) (uint64, bool) {
	if s == nil || form == "" {
		return 0, false
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	m, entry := s.formFeedbackEntryLocked(form, true)
	if entry.submitting {
		return 0, false
	}
	entry.submitting = true
	entry.submitGen++
	m[form] = entry
	return entry.submitGen, true
}

// FinishFormSubmit clears the submitting flag if token still matches; returns whether it matched.
func (s *AppStore) FinishFormSubmit(form string, token uint64) bool {
	if s == nil || form == "" {
		return false
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	m, entry := s.formFeedbackEntryLocked(form, false)
	if m == nil || entry.submitGen != token {
		return false
	}
	entry.submitting = false
	m[form] = entry
	return true
}

// IsFormSubmitting reports whether form currently has a save request in flight.
func (s *AppStore) IsFormSubmitting(form string) bool {
	if s == nil || form == "" {
		return false
	}
	formFeedbackMu.Lock()
	defer formFeedbackMu.Unlock()
	_, entry := s.formFeedbackEntryLocked(form, false)
	return entry.submitting
}

// HasUnsavedChanges reports whether the channel editor differs from its loaded/saved snapshot.
func (m ChannelEditorModalState) HasUnsavedChanges() bool {
	if m.initial == nil {
		return false
	}
	old := *m.initial
	capText := func(raw string) string {
		s := strings.TrimSpace(raw)
		if s == "" {
			return "-1"
		}
		return s
	}
	quality := func(v float64) uint8 { return uint8(min(max(int(v+0.5), 0), 10)) }
	return strings.TrimSpace(m.Name) != strings.TrimSpace(old.Name) ||
		m.Topic != old.Topic ||
		m.Description != old.Description ||
		m.Password != "" ||
		m.ClearPassword != old.ClearPassword ||
		m.ChannelType != old.ChannelType ||
		m.Codec != old.Codec ||
		quality(m.Quality) != quality(old.Quality) ||
		capText(m.MaxClientsStr) != capText(old.MaxClientsStr) ||
		m.PhoneticName != old.PhoneticName ||
		strings.TrimSpace(m.IconIDStr) != strings.TrimSpace(old.IconIDStr) ||
		strings.TrimSpace(m.NeededTalkPowerStr) != strings.TrimSpace(old.NeededTalkPowerStr) ||
		strings.TrimSpace(m.NeededSubscribePowerStr) != strings.TrimSpace(old.NeededSubscribePowerStr) ||
		m.IsDefault != old.IsDefault ||
		strings.TrimSpace(m.MaxFamilyClientsStr) != strings.TrimSpace(old.MaxFamilyClientsStr) ||
		strings.TrimSpace(m.DeleteDelayStr) != strings.TrimSpace(old.DeleteDelayStr) ||
		m.Encryption != old.Encryption
}

// HasUnsavedChanges reports whether the server editor differs from its loaded/saved snapshot.
// When constructed without an initial snapshot, it falls back to the explicit Dirty flag.
func (m ServerEditModalState) HasUnsavedChanges() bool {
	if m.initial == nil {
		return m.Dirty
	}
	old := *m.initial
	return strings.TrimSpace(m.Name) != strings.TrimSpace(old.Name) ||
		m.WelcomeMessage != old.WelcomeMessage ||
		m.HostMessage != old.HostMessage ||
		m.HostMessageMode != old.HostMessageMode ||
		m.Password != "" ||
		m.ClearPassword != old.ClearPassword ||
		strings.TrimSpace(m.MaxClientsStr) != strings.TrimSpace(old.MaxClientsStr) ||
		strings.TrimSpace(m.SecurityLevelStr) != strings.TrimSpace(old.SecurityLevelStr) ||
		strings.TrimSpace(m.HostBannerURL) != strings.TrimSpace(old.HostBannerURL) ||
		strings.TrimSpace(m.HostBannerGfxURL) != strings.TrimSpace(old.HostBannerGfxURL) ||
		strings.TrimSpace(m.HostBannerIntervalStr) != strings.TrimSpace(old.HostBannerIntervalStr) ||
		m.HostBannerMode != old.HostBannerMode ||
		m.HostButtonTooltip != old.HostButtonTooltip ||
		strings.TrimSpace(m.HostButtonURL) != strings.TrimSpace(old.HostButtonURL) ||
		strings.TrimSpace(m.HostButtonGfxURL) != strings.TrimSpace(old.HostButtonGfxURL) ||
		strings.TrimSpace(m.IconIDStr) != strings.TrimSpace(old.IconIDStr) ||
		m.VoiceEncryptionMode != old.VoiceEncryptionMode ||
		strings.TrimSpace(m.DefaultServerGroupStr) != strings.TrimSpace(old.DefaultServerGroupStr) ||
		strings.TrimSpace(m.DefaultChannelGroupStr) != strings.TrimSpace(old.DefaultChannelGroupStr) ||
		strings.TrimSpace(m.DefaultChannelAdminGroupStr) != strings.TrimSpace(old.DefaultChannelAdminGroupStr) ||
		strings.TrimSpace(m.MinClientVersionStr) != strings.TrimSpace(old.MinClientVersionStr) ||
		strings.TrimSpace(m.MinAndroidVersionStr) != strings.TrimSpace(old.MinAndroidVersionStr) ||
		strings.TrimSpace(m.MinIOSVersionStr) != strings.TrimSpace(old.MinIOSVersionStr) ||
		strings.TrimSpace(m.AntifloodTickStr) != strings.TrimSpace(old.AntifloodTickStr) ||
		strings.TrimSpace(m.AntifloodCommandStr) != strings.TrimSpace(old.AntifloodCommandStr) ||
		strings.TrimSpace(m.AntifloodIPStr) != strings.TrimSpace(old.AntifloodIPStr) ||
		strings.TrimSpace(m.AntifloodPluginStr) != strings.TrimSpace(old.AntifloodPluginStr) ||
		strings.TrimSpace(m.ComplainCountStr) != strings.TrimSpace(old.ComplainCountStr) ||
		strings.TrimSpace(m.ComplainAutobanStr) != strings.TrimSpace(old.ComplainAutobanStr) ||
		strings.TrimSpace(m.ComplainRemoveStr) != strings.TrimSpace(old.ComplainRemoveStr)
}

// SyncDirty updates and returns m.Dirty when an initial snapshot exists; otherwise it returns m.Dirty unchanged.
func (m *ServerEditModalState) SyncDirty() bool {
	if m.initial != nil {
		m.Dirty = m.HasUnsavedChanges()
	}
	return m.Dirty
}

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
