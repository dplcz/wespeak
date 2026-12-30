package store

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"

	"ts3client/internal/gui/sounds"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// Page identifies an L1 primary navigation destination.
type Page string

const (
	PageWorkspace  Page = "workspace"
	PageBookmarks  Page = "bookmarks"
	PageIdentities Page = "identities"
	PageAudio      Page = "audio"
	PageSettings   Page = "settings"
)

// InspectorKind determines which contextual view the right inspector renders.
type InspectorKind int

const (
	InspectNone InspectorKind = iota
	InspectClient
	InspectChannel
	InspectServer
)

// MobileWorkspaceTab selects the active full-screen pane inside the connected
// workspace on narrow phone viewports.
type MobileWorkspaceTab int

const (
	MobileTabChannels MobileWorkspaceTab = iota
	MobileTabChat
)

const (
	MaxChatMessagesPerTab = 500
	MaxActivityEntries    = 300
	MaxPingSamples        = 60
	MaxClientDetailsCache = 32
)

// ChatMessage represents one message or poke card in a chat tab.
type ChatMessage struct {
	ID         uint64
	At         time.Time
	SenderID   uint16
	SenderName string
	SenderUID  string
	Text       string
	IsSelf     bool
	IsPoke     bool
	IsSystem   bool
	TargetMode string
}

// ListScrollState holds v1.0 scroll-follow intent for a virtualized ui.List.
// In mygo v1.0, row keys, selection, AtEnd(), and ScrollToEnd() live on the retained
// *ui.ListElement returned by ui.List; callers bind FollowEnd via list.FollowEnd()
// and watch ScrollToEndSeq to trigger list.ScrollToEnd().
type ListScrollState struct {
	FollowEnd      bool
	ScrollToEndSeq uint64
}

// RequestScrollToEnd sets FollowEnd and increments ScrollToEndSeq so a bound ui.List scrolls to its end.
func (l *ListScrollState) RequestScrollToEnd() {
	if l == nil {
		return
	}
	l.FollowEnd = true
	l.ScrollToEndSeq++
}

// ChatTab represents one tab (channel, server, or private message conversation).
type ChatTab struct {
	ID           string // "channel" | "server" | "pm:<uid-or-id>"
	Title        string
	Kind         string // service.ChatTargetChannel | ChatTargetServer | ChatTargetClient
	PeerClientID uint16
	PeerUID      string
	PeerName     string
	Closable     bool
	Unread       int
	Messages     []ChatMessage
	Draft        string
	SentHistory  []string
	SentRevision uint64
	ListState    ListScrollState
}

// RecordSentMessage appends msg to this tab's sent history, skipping consecutive
// duplicates and trimming oldest entries to keep at most limit items.
func (t *ChatTab) RecordSentMessage(msg string, limit int) {
	if t == nil || msg == "" {
		return
	}
	t.SentRevision++
	if limit <= 0 {
		t.SentHistory = nil
		return
	}
	if n := len(t.SentHistory); n == 0 || t.SentHistory[n-1] != msg {
		t.SentHistory = append(t.SentHistory, msg)
	}
	if len(t.SentHistory) > limit {
		excess := len(t.SentHistory) - limit
		t.SentHistory = append([]string(nil), t.SentHistory[excess:]...)
	}
}

// RecentSentMessages returns up to limit most recent sent messages (oldest to newest).
func (t *ChatTab) RecentSentMessages(limit int) []string {
	if t == nil || limit <= 0 || len(t.SentHistory) == 0 {
		return nil
	}
	if len(t.SentHistory) <= limit {
		return t.SentHistory
	}
	return t.SentHistory[len(t.SentHistory)-limit:]
}

// ActivityEntry represents a channel/server system event separated from chat text.
type ActivityEntry struct {
	ID      uint64
	At      time.Time
	Summary string
	Kind    string // "join" | "leave" | "move" | "channel" | "server" | "warn"
}

// TalkerState tracks live speaking/whispering state for one visible client.
type TalkerState struct {
	Talking    bool
	Whispering bool
}

// SessionState holds all live state for one TS3 server session (bucketed by sessionId for M7 multi-server tabs).
type SessionState struct {
	SessionID        string
	State            string // disconnected | connecting | connected | reconnecting
	Connecting       bool
	ReconnectAttempt int
	ReconnectDelayMs int64
	StatusBanner     string

	Address              string
	BookmarkID           string
	BookmarkName         string
	ConnectReq           *service.ConnectReq
	OwnClientID          uint16
	OwnChannelID         uint64
	ChannelPasswords     map[uint64]string // in-memory only for manual reconnect; never persisted
	JoiningChannelID     uint64
	PrivilegeKeyPrompted bool
	LastHostMessageMode  string
	LastHostMessage      string
	BannerCollapsed      bool
	Revision             uint64
	ReadyAt              time.Time

	Server        service.ServerSummaryDTO
	Tree          []service.ChannelTreeNodeDTO
	TreeGen       uint64
	ChannelsByID  map[uint64]service.ChannelDTO
	ClientsByID   map[uint16]service.ClientDTO
	ClientsByCh   map[uint64][]service.ClientDTO
	ServerGroups  map[uint64]service.ServerGroupDTO
	ChannelGroups map[uint64]service.ChannelGroupDTO
	Talkers       map[uint16]TalkerState
	avatars       *avatarCache
	icons         *iconCache
	remoteImages  *remoteImageCache
	hostMedia     *hostMediaState

	// Channel tree UI state
	ChannelFilter     string
	TreeOutline       *ui.Set[string]
	TreeSelectedRow   int
	FilterOutline     *ui.Set[string]
	FilterSelectedRow int
	FilterGen         uint64
	LastFilterQuery   string
	LastFilterTreeGen uint64
	TreeCollapsed     map[uint64]bool
	TreeInitialized   bool

	// Cached outline index keyed by (TreeGen, filter) to prevent per-frame map/string allocations.
	outlineCachedGen    uint64
	outlineCachedFilter string
	outlineCachedValid  bool
	outlineRoots        []string
	outlineChildren     map[string][]string
	outlineChLookup     map[string]service.ChannelDTO
	outlineClLookup     map[string]service.ClientDTO

	// Multi-tab chat + separate activity feed
	ChatTabs         []*ChatTab
	ActiveChatTabID  string
	ShowActivityFeed bool
	ActivityFeed     []ActivityEntry
	ActivityList     ListScrollState
	Composing        map[uint16]time.Time

	// Right contextual inspector & context menu state
	InspectorKind       InspectorKind
	InspectClientID     uint16
	InspectChannelID    uint64
	ClientDetail        *service.ClientDetailDTO
	ClientDetailsCache  map[uint16]service.ClientDetailDTO
	ChannelDetail       *service.ChannelDetailDTO
	ClientContextMenuID uint16

	// Mobile channel tree long-press move-target state (UI-004).
	MobileMoveClientID uint16

	// Desktop channel drag hover zone cache (FEAT-013, -1=before, 0=inside, 1=after).
	ChannelDragTargetID uint64
	ChannelDragZone     int

	// Telemetry
	LatestStats    *service.ConnectionStatsDTO
	BytesSentTotal uint64
	BytesRecvTotal uint64
	PingHistory    []float64
	NetMoreOpen    bool

	Inbox        *OfflineInbox
	offlineCount offlineCount
}

// NewSessionState initializes an empty session container with default Channel and Server chat tabs.
func NewSessionState() *SessionState {
	chTab := &ChatTab{
		ID:       "channel",
		Title:    "当前频道",
		Kind:     service.ChatTargetChannel,
		Closable: false,
	}
	chTab.ListState.FollowEnd = true
	srvTab := &ChatTab{
		ID:       "server",
		Title:    "服务器",
		Kind:     service.ChatTargetServer,
		Closable: false,
	}
	srvTab.ListState.FollowEnd = true

	s := &SessionState{
		State:              service.ConnectionStateDisconnected,
		ChannelsByID:       make(map[uint64]service.ChannelDTO),
		ClientsByID:        make(map[uint16]service.ClientDTO),
		ClientsByCh:        make(map[uint64][]service.ClientDTO),
		ServerGroups:       make(map[uint64]service.ServerGroupDTO),
		ChannelGroups:      make(map[uint64]service.ChannelGroupDTO),
		Talkers:            make(map[uint16]TalkerState),
		TreeOutline:        ui.NewSet[string](),
		FilterOutline:      ui.NewSet[string](),
		TreeCollapsed:      make(map[uint64]bool),
		TreeSelectedRow:    -1,
		FilterSelectedRow:  -1,
		ChatTabs:           []*ChatTab{chTab, srvTab},
		ActiveChatTabID:    "channel",
		Composing:          make(map[uint16]time.Time),
		InspectorKind:      InspectServer,
		ClientDetailsCache: make(map[uint16]service.ClientDetailDTO),
	}
	s.ActivityList.FollowEnd = true
	return s
}

// QuickConnectForm holds Welcome page & Quick Connect modal inputs.
type QuickConnectForm struct {
	Address          string
	Nickname         string
	IdentityID       string
	ServerPassword   string
	DefaultChannel   string
	ChannelPassword  string
	DefaultToken     string
	AutoSubscribeAll bool
	AutoReconnect    bool
	AdvancedOpen     bool
	Error            string
}

// BookmarkModalState drives Create/Edit Bookmark modal.
type BookmarkModalState struct {
	Open               bool
	EditingID          string
	Name               string
	Address            string
	Nickname           string
	IdentityID         string
	ServerPassword     string
	HasServerPassword  bool
	DefaultChannel     string
	ChannelPassword    string
	HasChannelPassword bool
	DefaultToken       string
	HasDefaultToken    bool
	AutoSubscribeAll   bool
	Notes              string
	Error              string
}

// ChannelPasswordModalState drives password entry when joining a locked channel.
type ChannelPasswordModalState struct {
	Open        bool
	ChannelID   uint64
	ChannelName string
	Password    string
	Error       string
	Submitting  bool
}

// PrivilegeKeyModalState redeems a privilege key (token) on an active server session.
type PrivilegeKeyModalState struct {
	Open           bool
	SessionID      string
	Token          string
	Error          string
	Submitting     bool
	FromServerHint bool
}

// A submitted key may already have been consumed when the user closes the
// dialog. Keep its request separate from the next dialog, without retaining the key.
type privilegeKeyRedemption struct {
	sessionID string
	cancel    context.CancelFunc
}

// ClientModerationModalState drives kick-from-channel, kick-from-server, and ban confirmations.
type ClientModerationModalState struct {
	Open           bool
	Mode           string // "kick_channel" | "kick_server" | "ban"
	ClientID       uint16
	ClientName     string
	Reason         string
	BanDurationSec int64 // 0 = permanent
	Error          string
	Submitting     bool
}

// MoveClientModalState moves a target client to a selected channel.
type MoveClientModalState struct {
	Open            bool
	ClientID        uint16
	ClientName      string
	TargetChannelID uint64
	Password        string
	Error           string
	Submitting      bool
}

// ChannelEditorModalState creates or edits a channel.
type ChannelEditorModalState struct {
	Open          bool
	Editing       bool
	ChannelID     uint64
	ParentID      uint64
	ParentName    string
	Name          string
	Topic         string
	Description   string
	Password      string
	ClearPassword bool
	HasPassword   bool
	ChannelType   string  // "permanent" | "semipermanent" | "temporary"
	Codec         string  // "opus_voice" | "opus_music"
	Quality       float64 // 0..10
	MaxClientsStr string  // "" or "-1" = unlimited
	Error         string
	Submitting    bool
	SessionID     string
	Page          int
	ChannelAdvancedForm
	initial *ChannelEditorModalState
}

// ChannelDeleteModalState confirms channel deletion with an optional force flag.
type ChannelDeleteModalState struct {
	Open        bool
	ChannelID   uint64
	ChannelName string
	Force       bool
	Error       string
	Submitting  bool
}

// MoveChannelModalState reparents and/or reorders a channel via channelmove.
type MoveChannelModalState struct {
	Open        bool
	ChannelID   uint64
	ChannelName string
	ParentID    uint64
	OrderID     uint64
	Error       string
	Submitting  bool
}

// ClientGroupsModalState manages a member's server groups and channel group in their current channel.
type ClientGroupsModalState struct {
	Open             bool
	ClientID         uint16
	ClientName       string
	ClientDatabaseID uint64
	ChannelID        uint64
	ChannelName      string
	SelectedCGID     uint64
	Busy             bool
	Error            string
}

// PrivilegeKeysModalState generates, lists, copies, and deletes unused privilege keys.
type PrivilegeKeysModalState struct {
	Open               bool
	TokenType          string // "server_group" | "channel_group"
	GroupID            uint64
	ChannelID          uint64
	Description        string
	LastGeneratedToken string
	Keys               []service.PrivilegeKeyDTO
	Loading            bool
	Submitting         bool
	DeletingToken      string
	Error              string
}

// ServerEditModalState tracks the current server edit and its read-only baseline.
type ServerEditModalState struct {
	Open             bool
	Name             string
	WelcomeMessage   string
	HostMessage      string
	HostMessageMode  string // "none" | "log" | "modal" | "modalquit"
	Password         string
	ClearPassword    bool
	HasPassword      bool
	MaxClientsStr    string
	SecurityLevelStr string
	Loading          bool
	Submitting       bool
	Dirty            bool
	LoadSeq          uint64
	Error            string
	SessionID        string
	Page             int
	ServerAdvancedForm
	initial *ServerEditModalState
}

// BansModalState lists, adds, and removes server ban rules.
type BansModalState struct {
	Open          bool
	Bans          []service.BanEntryDTO
	IP            string
	Name          string
	UID           string
	DurationSec   int64
	Reason        string
	Loading       bool
	Submitting    bool
	DeletingBanID uint32
	Error         string
}

// ProfileModalState edits own nickname, description, and away status.
type ProfileModalState struct {
	ChannelCommander  bool
	originalCommander bool
	Avatar            *AvatarDraft
	Open              bool
	Nickname          string
	Description       string
	Away              bool
	AwayMessage       string
	Error             string
}

// PokeModalState sends a poke message to a specific client.
type PokeModalState struct {
	Open       bool
	ClientID   uint16
	ClientName string
	Message    string
	Error      string
}

// WhisperModalState configures direct or group whisper targets.
type WhisperModalState struct {
	Open            bool
	GroupMode       bool
	SelectedClients map[uint16]bool
	SelectedChans   map[uint64]bool
	GroupType       string // server_group | channel_group | channel_commander | all_clients
	GroupTarget     string // all_channels | current_channel | parent_channel | subchannels | channel_family
	TargetGroupID   uint64
	Error           string
}

// IdentityCreateModalState creates a new local identity.
type IdentityCreateModalState struct {
	Open            bool
	Name            string
	DefaultNickname string
	MinLevel        float64
	SetDefault      bool
	Creating        bool
	Error           string
}

// DeleteConfirmState handles destructive confirmation alerts.
type DeleteConfirmState struct {
	Open    bool
	Title   string
	Message string
	Confirm string
	OnOK    func()
}

// MiningState tracks async cancelable identity security level upgrade.
type MiningState struct {
	Active       bool
	IdentityID   string
	IdentityName string
	CurrentLevel int
	TargetLevel  int
	Attempts     uint64
	ElapsedMs    int64
	Cancel       context.CancelFunc
}

// ToastNotice queues a user-facing notification for the UI frame.
type ToastNotice struct {
	Title       string
	Description string
	Type        string // "info" | "success" | "warning" | "error"
	ActionLabel string
	OnAction    func()
}

// AppStore is the centralized state container for cmd/ts3gui.
// All UI rendering reads/writes on the main UI thread (serialized via Window.Update);
// high-frequency 20Hz audio levels live in an isolated atomic slot.
type AppStore struct {
	App *service.App

	// Active UI navigation & window awareness
	ActivePage             Page
	SystemDark             bool
	WindowActive           bool
	WindowVisible          bool
	windowVisible          atomic.Bool
	CompactMode            bool
	PhoneMode              bool
	MobileWorkspaceTab     MobileWorkspaceTab
	MobileAudioReturnPage  Page
	MobileIdentityEditing  bool
	MobileSessionSheetOpen bool
	MobileInspectorOpen    bool

	// Persisted GUI preferences
	Prefs GUIPrefs

	// Session state bucketed by sessionId (ordered multi-server tabs)
	Sessions                   map[string]*SessionState
	SessionOrder               []string
	ClosedSessions             map[string]bool
	ActiveSessionID            string
	PendingReplaceTabID        string
	retainActiveOnDisconnectID string
	DefaultSession             *SessionState

	// Voice, audio settings, and device state
	Voice             service.VoiceStatusDTO
	Settings          service.SettingsDTO
	CaptureDevices    []service.AudioDeviceDTO
	PlaybackDevices   []service.AudioDeviceDTO
	MicTest           service.MicTestStatusDTO
	MicTestLoopback   bool
	PTTPressed        bool
	WhisperPressed    bool
	Typing            bool
	WaitForKeyRelease bool
	FocusedPTT        bool
	FocusedWhisper    bool
	holdDone          <-chan struct{}

	EchoCancellationSaving bool

	// Phone Bluetooth audio receiver (A2DP Sink) UI state
	BluetoothAudio BluetoothAudioUIState

	// Mobile call audio output route state (populated via Android bridge hooks)
	AudioRoutes AudioRouteUIState

	// Desktop-only experimental channel VLAN UI state
	VLAN           VLANUIState
	vlanPollCancel context.CancelFunc

	// Desktop-only FEAT-030 screen sharing UI state & triple-buffered YUV frame pool
	Screen ScreenShareUIState

	// Isolated 20Hz audio level slot (written lock-free by EventBridge).
	// AudioLevelSeq notifies only audio meter repaint effects without bumping Revision.
	audioLevel    atomic.Pointer[service.AudioLevelDTO]
	AudioLevelSeq *ui.Signal[uint64]

	// Revision notifies retained UI bindings of main-thread AppStore state mutations.
	// Never bump from background goroutines, owned scopes, or 20Hz audio level updates.
	Revision *ui.Signal[uint64]

	// Bookmarks & Identities
	Bookmarks          []service.BookmarkDTO
	BookmarkFilter     string
	bookmarkRefreshID  uint64
	bookmarkSaving     bool
	Identities         []service.IdentityDTO
	SelectedIdentityID string
	IdentityEditName   string
	IdentityEditNick   string
	IdentityTargetLvl  float64
	Mining             MiningState

	// Overlays, modals, popovers, command palette
	Palette               *command.State
	QuickConnect          QuickConnectForm
	QuickConnectModalOpen bool
	BookmarkModal         BookmarkModalState
	ChannelPasswordModal  ChannelPasswordModalState
	PrivilegeKeyModal     PrivilegeKeyModalState
	HostMessageModal      HostMessageModalState
	privilegeRedemption   *privilegeKeyRedemption
	ClientModerationModal ClientModerationModalState
	MoveClientModal       MoveClientModalState
	ChannelEditorModal    ChannelEditorModalState
	ChannelDeleteModal    ChannelDeleteModalState
	MoveChannelModal      MoveChannelModalState
	ClientGroupsModal     ClientGroupsModalState
	PrivilegeKeysModal    PrivilegeKeysModalState
	ServerEditModal       ServerEditModalState
	BansModal             BansModalState
	ClientDBModal         *ClientDBModalState
	ProfileModal          ProfileModalState
	PokeModal             PokeModalState
	WhisperModal          WhisperModalState
	IdentityCreateModal   IdentityCreateModalState
	IdentityQR            *IdentityQRState
	DeleteConfirm         DeleteConfirmState
	NetPopoverOpen        bool
	QuickAudioPopoverOpen bool
	RecordingHotkey       string // "" | "ptt" | "whisper" | "mute" | "deafen" | "away" | "show"

	// Transient toast queue drained inside root view
	PendingToasts []ToastNotice

	// Launch configuration state (persisted in default AppData launcher.json)
	ConfiguredLaunchDir string

	// Manual in-app update UI state & mirror input
	Update            UpdateUIState
	UpdateMirrorInput string

	// Runtime hooks supplied by main / desktop integration
	Dispatch                 func(fn func())
	NotifyDesktop            func(title, body string)
	OnTrayDirty              func()
	OnHotkeysDirty           func()
	BindGlobalHotkey         func(kind, key string) bool
	GlobalHoldKey            func(action, key string) (description string, available bool)
	OnRecordingHotkeyChanged func(kind string)
	OnThemeDirty             func(mode theme.Mode)
	OpenFileDialog           func(title string, exts []string) (string, error)
	OpenDirDialog            func(title string) (string, error)
	SaveFileDialog           func(title, defaultName string, exts []string) (string, error)
	SaveDataDialog           func(title, defaultName string, data []byte, exts []string) (string, error)
	ScanIdentityQR           func(context.Context) (string, error)
	ListAudioRoutes          func(context.Context) ([]AudioRouteItem, error)
	SetAudioRoute            func(context.Context, string) error
	LogStatus                func() string
	ExportLogs               func()
	ClearLogs                func()
	OpenFolder               func(path string)
	OpenExternalURL          func(rawURL string)
	RelaunchWithConfigDir    func(dir string) error
	RelaunchElevated         func() error
	RelaunchAfterUpdate      func(exePath string) error
	QuitAfterUpdate          func()
	OnScreenActiveChanged    func(active bool)
	OpenScreenPopout         func()
	CloseScreenPopout        func()

	msgSeq               atomic.Uint64
	actSeq               atomic.Uint64
	audioRouteRefreshSeq atomic.Uint64
	audioRouteSwitchSeq  atomic.Uint64

	// Debounce timers for continuous sliders (per-user volume, gain, vad)
	debounceMu sync.Mutex
	debouncers map[string]*time.Timer

	// Stats & inspector polling lifecycle
	statsMu       sync.Mutex
	statsCancel   context.CancelFunc
	inspectMu     sync.Mutex
	inspectCancel context.CancelFunc

	// Optional HTTP client override used by store unit tests (loopback-allowed only when non-nil).
	bbcodeImageClient *http.Client

	// Async preference persistence tracking (prevents concurrent .tmp races and stale overwrites)
	savePrefsDone  chan struct{}
	savePrefsSeq   atomic.Uint64
	pendingHotkeys map[string]*pendingHotkey
}

// NewAppStore initializes an AppStore backed by a live service.App.
func NewAppStore(app *service.App) *AppStore {
	prefs := LoadGUIPrefs(app.ConfigDir())
	defSess := NewSessionState()

	s := &AppStore{
		App:               app,
		ActivePage:        PageWorkspace,
		WindowActive:      true,
		WindowVisible:     true,
		Prefs:             prefs,
		Sessions:          make(map[string]*SessionState),
		ClosedSessions:    make(map[string]bool),
		DefaultSession:    defSess,
		AudioLevelSeq:     ui.NewSignal[uint64](0),
		Revision:          ui.NewSignal[uint64](0),
		IdentityTargetLvl: 18,
		UpdateMirrorInput: prefs.UpdateMirrorPrefix,
		debouncers:        make(map[string]*time.Timer),
		QuickConnect: QuickConnectForm{
			Address:          prefs.LastQuickAddress,
			Nickname:         prefs.LastQuickNickname,
			IdentityID:       prefs.LastQuickIdentityID,
			AutoSubscribeAll: prefs.AutoSubscribeOnQuick,
			AutoReconnect:    prefs.AutoReconnectOnQuick,
		},
		WhisperModal: WhisperModalState{
			SelectedClients: make(map[uint16]bool),
			SelectedChans:   make(map[uint64]bool),
			GroupType:       service.WhisperGroupServerGroup,
			GroupTarget:     service.WhisperTargetAllChannels,
		},
		BluetoothAudio: BluetoothAudioUIState{
			State: BTAudioStateDisconnected,
		},
	}
	s.windowVisible.Store(true)
	zero := service.AudioLevelDTO{RMSDB: -120, PeakDB: -120, NoiseFloorDB: -65, DynamicThresholdDB: -45}
	s.audioLevel.Store(&zero)
	s.ConfiguredLaunchDir = LoadLaunchConfig().ConfigDir
	s.Palette = command.NewState()
	s.Palette.Label = "快捷命令"
	s.Palette.Placeholder = "搜索频道、成员、书签或快捷操作…"
	s.Palette.EmptyText = "没有找到匹配项"
	s.initBluetoothAudioSync()
	s.initVLANSync()
	s.initScreenShareSync()
	return s
}

// SetWindowVisible updates both the UI-thread visibility flag and the atomic mirror read by background loops.
func (s *AppStore) SetWindowVisible(visible bool) {
	if !visible && s.WindowVisible {
		s.DismissIdentityQR()
		// The hidden window may never receive a key-up or another UI frame.
		if s.FocusedPTT {
			s.SetPTT(false)
		}
		if s.FocusedWhisper {
			s.SetWhisperActive(false)
		}
	}
	changed := s.WindowVisible != visible
	s.WindowVisible = visible
	s.windowVisible.Store(visible)
	if changed {
		s.Bump()
	}
}

func (s *AppStore) HoldKeyStatus(action, raw string) (string, bool) {
	if raw == "" || s.GlobalHoldKey == nil {
		return "", false
	}
	return s.GlobalHoldKey(action, raw)
}

func (s *AppStore) HoldKeysBlocked() bool {
	return s.RecordingHotkey != "" || (s.WindowVisible && s.WindowActive && s.Typing)
}

// IsWindowVisible reports whether the main window is currently visible (safe to call from any goroutine).
func (s *AppStore) IsWindowVisible() bool {
	return s.windowVisible.Load()
}

// Bump notifies retained UI bindings that AppStore state changed.
// Must run on the UI thread (outside view bodies, memos, effects, and 20Hz audio level paths).
func (s *AppStore) Bump() {
	if s == nil || s.Revision == nil {
		return
	}
	s.Revision.Set(s.Revision.Peek() + 1)
}

// BumpAudioLevel notifies audio meter repaint effects that the lock-free AudioLevel snapshot changed,
// without bumping Revision or waking unrelated UI bindings. Must run on the UI thread.
func (s *AppStore) BumpAudioLevel() {
	if s == nil || s.AudioLevelSeq == nil {
		return
	}
	s.AudioLevelSeq.Set(s.AudioLevelSeq.Peek() + 1)
}

// DispatchAudioLevel schedules BumpAudioLevel on the UI thread without bumping Revision.
// Safe to call from background goroutines; no-op when Dispatch is unset.
func (s *AppStore) DispatchAudioLevel() {
	if s == nil || s.Dispatch == nil {
		return
	}
	s.Dispatch(s.BumpAudioLevel)
}

// DispatchUI executes fn on the UI thread (or immediately if Dispatch is unset, e.g. in unit tests),
// then bumps Revision once if fn did not already bump it.
// Never call DispatchUI for 20Hz audio level updates; use DispatchAudioLevel instead.
func (s *AppStore) DispatchUI(fn func()) {
	if fn == nil {
		return
	}
	run := func() {
		var before uint64
		if s.Revision != nil {
			before = s.Revision.Peek()
		}
		fn()
		if s.Revision != nil && s.Revision.Peek() == before {
			s.Bump()
		}
	}
	if s.Dispatch != nil {
		s.Dispatch(run)
		return
	}
	run()
}

// IsSessionClosed reports whether sessionID has already been closed by the user or replaced,
// so late async events or polling callbacks never resurrect it as an empty ghost tab.
func (s *AppStore) IsSessionClosed(sessionID string) bool {
	return sessionID != "" && s.ClosedSessions != nil && s.ClosedSessions[sessionID]
}

// Stop operations tied to one connection, including before reusing a retained tab.
// When preserveVisualCache is true (disconnect or tab-ID adoption), loaded avatars and
// custom icons remain visible while in-flight transfers are canceled.
func (s *AppStore) resetSessionOperations(sessionID string, preserveVisualCache bool) {
	if m := s.ClientDBModal; m != nil && m.SessionID == sessionID {
		s.CloseClientDBModal()
	}
	s.resetPrivilegeKeySession(sessionID)
	if sess := s.Sessions[sessionID]; sess != nil {
		if preserveVisualCache {
			sess.cancelAvatarDownloads()
			sess.cancelIconDownloads()
		} else {
			sess.clearAvatars()
			sess.clearIcons()
			sess.ChannelPasswords = nil
		}
		sess.Inbox = nil
		sess.offlineCount = offlineCount{}
		sess.clearRemoteImages()
		sess.clearHostMedia()
	}
	if d := s.ProfileModal.Avatar; d != nil && d.sessionID == sessionID {
		s.ProfileModal = ProfileModalState{}
	}
}

func (s *AppStore) markSessionClosed(sessionID string) {
	if sessionID == "" {
		return
	}
	s.resetSessionOperations(sessionID, false)
	if s.ClosedSessions == nil {
		s.ClosedSessions = make(map[string]bool)
	}
	s.ClosedSessions[sessionID] = true
}

func (s *AppStore) markSessionClosedPreservingCache(sessionID string) {
	if sessionID == "" {
		return
	}
	s.resetSessionOperations(sessionID, true)
	if s.ClosedSessions == nil {
		s.ClosedSessions = make(map[string]bool)
	}
	s.ClosedSessions[sessionID] = true
}

// Session returns the active session state (or the default disconnected placeholder).
func (s *AppStore) Session() *SessionState {
	if s.ActiveSessionID != "" {
		if sess, ok := s.Sessions[s.ActiveSessionID]; ok && sess != nil {
			return sess
		}
	}
	return s.DefaultSession
}

// DisplayTitle returns a user-friendly server label for tabs and banners.
func (s *SessionState) DisplayTitle() string {
	if s == nil {
		return "语音服务器"
	}
	if s.Server.Name != "" {
		return s.Server.Name
	}
	if s.BookmarkName != "" {
		return s.BookmarkName
	}
	if s.Address != "" {
		return s.Address
	}
	return "连接中…"
}

// SessionByID returns or creates a session bucket for sessionID.
// When PendingReplaceTabID is set (reconnecting a retained tab), the first
// newly created backend sessionID adopts that tab in-place without spawning a duplicate tab.
func (s *AppStore) SessionByID(sessionID string) *SessionState {
	if sessionID == "" {
		return s.Session()
	}
	if sess, ok := s.Sessions[sessionID]; ok && sess != nil {
		if !slices.Contains(s.SessionOrder, sessionID) {
			s.SessionOrder = append(s.SessionOrder, sessionID)
		}
		return sess
	}
	if s.PendingReplaceTabID != "" && s.PendingReplaceTabID != sessionID {
		if old, ok := s.Sessions[s.PendingReplaceTabID]; ok && old != nil {
			oldID := s.PendingReplaceTabID
			s.PendingReplaceTabID = ""
			old.SessionID = sessionID
			old.Revision = 0 // A replacement backend session starts its own revision sequence.
			old.LatestStats = nil
			old.BytesSentTotal = 0
			old.BytesRecvTotal = 0
			old.PingHistory = nil
			s.Sessions[sessionID] = old
			s.replaceSessionTabID(oldID, sessionID)
			if s.ActiveSessionID == oldID {
				s.ActiveSessionID = sessionID
			}
			return old
		}
		s.PendingReplaceTabID = ""
	}
	sess := NewSessionState()
	sess.SessionID = sessionID
	s.Sessions[sessionID] = sess
	s.SessionOrder = append(s.SessionOrder, sessionID)
	return sess
}

// SessionTabs returns all retained server tabs in display order.
func (s *AppStore) SessionTabs() []*SessionState {
	tabs := make([]*SessionState, 0, len(s.SessionOrder))
	seen := make(map[string]bool, len(s.SessionOrder))
	for _, id := range s.SessionOrder {
		if sess, ok := s.Sessions[id]; ok && sess != nil {
			tabs = append(tabs, sess)
			seen[id] = true
		}
	}
	if len(seen) < len(s.Sessions) {
		extra := make([]string, 0, len(s.Sessions)-len(seen))
		for id, sess := range s.Sessions {
			if sess != nil && !seen[id] {
				extra = append(extra, id)
			}
		}
		slices.Sort(extra)
		for _, id := range extra {
			tabs = append(tabs, s.Sessions[id])
		}
	}
	return tabs
}

// HasSelectedSession reports whether a retained server tab is currently selected.
func (s *AppStore) HasSelectedSession() bool {
	if s.ActiveSessionID == "" {
		return false
	}
	sess, ok := s.Sessions[s.ActiveSessionID]
	return ok && sess != nil
}

// LiveSession returns the currently connected or reconnecting session across all tabs, if any.
func (s *AppStore) LiveSession() *SessionState {
	if cur := s.Session(); cur != nil &&
		(cur.State == service.ConnectionStateConnected || cur.State == service.ConnectionStateReconnecting) {
		return cur
	}
	for _, id := range s.SessionOrder {
		if sess, ok := s.Sessions[id]; ok && sess != nil &&
			(sess.State == service.ConnectionStateConnected || sess.State == service.ConnectionStateReconnecting) {
			return sess
		}
	}
	for _, sess := range s.Sessions {
		if sess != nil && (sess.State == service.ConnectionStateConnected || sess.State == service.ConnectionStateReconnecting) {
			return sess
		}
	}
	return nil
}

func (s *AppStore) markSessionDisconnected(sessionID string) {
	if sessionID == "" {
		return
	}
	s.resetSessionOperations(sessionID, true)
	sess, ok := s.Sessions[sessionID]
	if !ok || sess == nil {
		return
	}
	sess.State = service.ConnectionStateDisconnected
	sess.Connecting = false
	sess.StatusBanner = ""
	sess.ReadyAt = time.Time{}
	sess.Talkers = make(map[uint16]TalkerState)
	sess.outlineCachedValid = false
	sess.outlineRoots = nil
	sess.outlineChildren = nil
	sess.outlineChLookup = nil
	sess.outlineClLookup = nil
	clear(sess.ClientDetailsCache)
}

func (s *AppStore) removeSessionTab(sessionID string) {
	if sessionID == "" {
		return
	}
	if sess := s.Sessions[sessionID]; sess != nil {
		sess.clearAvatars()
		sess.clearIcons()
		sess.clearRemoteImages()
		sess.clearHostMedia()
		sess.ChannelPasswords = nil
	}
	delete(s.Sessions, sessionID)
	s.SessionOrder = slices.DeleteFunc(s.SessionOrder, func(id string) bool {
		return id == sessionID
	})
}

func (s *AppStore) replaceSessionTabID(oldID, newID string) {
	if oldID == "" || newID == "" || oldID == newID {
		return
	}
	s.markSessionClosedPreservingCache(oldID)
	oldIdx := slices.Index(s.SessionOrder, oldID)
	if oldIdx < 0 {
		delete(s.Sessions, oldID)
		return
	}
	// Remove any duplicate newID already appended by event callbacks, then put newID into oldID's slot.
	s.SessionOrder = slices.DeleteFunc(s.SessionOrder, func(id string) bool {
		return id == newID
	})
	oldIdx = slices.Index(s.SessionOrder, oldID)
	if oldIdx >= 0 {
		s.SessionOrder[oldIdx] = newID
	} else {
		s.SessionOrder = append(s.SessionOrder, newID)
	}
	delete(s.Sessions, oldID)
}

// IsConnected reports whether the active session is currently connected.
func (s *AppStore) IsConnected() bool {
	return s.Session().State == service.ConnectionStateConnected
}

// IsReconnecting reports whether the active session is trying to reconnect.
func (s *AppStore) IsReconnecting() bool {
	return s.Session().State == service.ConnectionStateReconnecting
}

// IsSessionActive reports whether a session is connected or reconnecting (showing workspace).
func (s *AppStore) IsSessionActive() bool {
	st := s.Session().State
	return st == service.ConnectionStateConnected || st == service.ConnectionStateReconnecting
}

// PaletteTokens returns the currently active Calm Studio visual palette.
func (s *AppStore) PaletteTokens() *theme.Palette {
	return theme.ForDark(theme.ResolveDark(s.Prefs.ThemeMode, s.SystemDark))
}

// SetAudioLevel updates the isolated 20Hz audio level slot without locking UI state.
func (s *AppStore) SetAudioLevel(lvl service.AudioLevelDTO) {
	cp := lvl
	s.audioLevel.Store(&cp)
}

// AudioLevel reads the latest 20Hz microphone level snapshot lock-free.
func (s *AppStore) AudioLevel() service.AudioLevelDTO {
	if p := s.audioLevel.Load(); p != nil {
		return *p
	}
	return service.AudioLevelDTO{RMSDB: -120, PeakDB: -120, NoiseFloorDB: -65, DynamicThresholdDB: -45}
}

// PushToast enqueues a user-facing toast message to be drained by the root view.
func (s *AppStore) PushToast(n ToastNotice) {
	s.PendingToasts = append(s.PendingToasts, n)
	s.Bump()
}

// PushErrorToast converts an error via theme.FriendlyError and shows a toast.
func (s *AppStore) PushErrorToast(err error) {
	if err == nil {
		return
	}
	s.PlayCue(sounds.CueError)
	s.PushToast(ToastNotice{
		Title: theme.FriendlyError(err),
		Type:  "error",
	})
}

// PlayCue plays an embedded TS3 sound effect asynchronously if sound effects are enabled.
func (s *AppStore) PlayCue(cue sounds.Cue) {
	s.playCueInternal(cue, false)
}

// PlayCueAlways plays a sound cue even while output is muted (for mute/unmute confirmation cues).
func (s *AppStore) PlayCueAlways(cue sounds.Cue) {
	s.playCueInternal(cue, true)
}

func (s *AppStore) playCueInternal(cue sounds.Cue, ignoreOutputMute bool) {
	if s == nil || s.App == nil || !s.Prefs.EnableSoundEffects || s.Prefs.SoundEffectsVolume <= 0 {
		return
	}
	vol := s.Prefs.SoundEffectsVolume
	device := s.App.AudioDevice
	go func() {
		_, _ = device.PlaySound(context.Background(), service.PlaySoundReq{
			CueName:          string(cue),
			Volume:           vol,
			IgnoreOutputMute: ignoreOutputMute,
		})
	}()
}

// SavePrefs persists GUI preferences asynchronously.
// Writes are serialized and coalesced so older snapshots never overwrite newer ones,
// and tests or shutdown paths can call WaitPrefs before removing config directories.
func (s *AppStore) SavePrefs() {
	s.savePrefs(nil)
}

func (s *AppStore) savePrefs(complete func(error)) {
	if s == nil || s.App == nil {
		return
	}
	prefs := s.Prefs
	dir := s.App.ConfigDir()
	if dir == "" {
		return
	}
	seq := s.savePrefsSeq.Add(1)
	s.queuePrefsWrite(func() error {
		if complete == nil && seq < s.savePrefsSeq.Load() {
			return nil
		}
		return SaveGUIPrefs(dir, prefs)
	}, complete)
}

// Queue writes on the UI thread in edit order. A quick clear must always
// reach disk after the binding it replaced, even for core hotkey settings.
func (s *AppStore) queuePrefsWrite(write func() error, complete func(error)) {
	previous, dispatch := s.savePrefsDone, s.Dispatch
	done := make(chan struct{})
	s.savePrefsDone = done
	run := func() {
		defer close(done)
		if previous != nil {
			<-previous
		}
		err := write()
		if complete != nil {
			if dispatch == nil {
				complete(err)
			} else {
				dispatch(func() { complete(err) })
			}
		}
	}
	if complete != nil && dispatch == nil {
		// Headless callers have no UI thread to post completion back to.
		run()
		return
	}
	go run()
}

// WaitPrefs blocks until all in-flight asynchronous preference writes finish.
func (s *AppStore) WaitPrefs() {
	if s != nil && s.savePrefsDone != nil {
		<-s.savePrefsDone
	}
}

// Navigate switches the L1 page and auto-stops offline mic test when leaving Audio.
func (s *AppStore) Navigate(p Page) {
	if s.ActivePage == PageAudio && p != PageAudio && s.MicTest.Running {
		s.StopMicTest()
	}
	if p == PageAudio && s.ActivePage != PageAudio {
		if s.ActivePage != "" {
			s.MobileAudioReturnPage = s.ActivePage
		} else {
			s.MobileAudioReturnPage = PageSettings
		}
	}
	if p != PageIdentities {
		s.DismissIdentityQR()
		s.MobileIdentityEditing = false
	}
	s.ActivePage = p
	if p == PageAudio {
		s.RefreshDevices()
		s.RefreshBluetoothAudio()
	} else if p == PageBookmarks {
		s.RefreshBookmarks()
	} else if p == PageIdentities {
		s.RefreshIdentities()
	}
	s.Bump()
}

// TotalUnreadMessages returns unread chat messages across all tabs of the active session.
func (s *AppStore) TotalUnreadMessages() int {
	sess := s.Session()
	total := 0
	for _, tab := range sess.ChatTabs {
		total += tab.Unread
	}
	return total
}

// OwnClient returns the local user's ClientDTO if currently visible in the tree.
func (s *AppStore) OwnClient() (service.ClientDTO, bool) {
	sess := s.Session()
	if sess.OwnClientID == 0 {
		return service.ClientDTO{}, false
	}
	cl, ok := sess.ClientsByID[sess.OwnClientID]
	return cl, ok
}

// OwnChannel returns the channel the local user currently occupies.
func (s *AppStore) OwnChannel() (service.ChannelDTO, bool) {
	sess := s.Session()
	chID := sess.OwnChannelID
	if me, ok := s.OwnClient(); ok && me.ChannelID != 0 {
		chID = me.ChannelID
	}
	ch, ok := sess.ChannelsByID[chID]
	return ch, ok
}

// PutClientDetail stores a fetched client detail snapshot with a bounded cache cap.
func (sess *SessionState) PutClientDetail(clientID uint16, detail service.ClientDetailDTO) {
	if sess == nil {
		return
	}
	if sess.ClientDetailsCache == nil {
		sess.ClientDetailsCache = make(map[uint16]service.ClientDetailDTO, 8)
	}
	if _, exists := sess.ClientDetailsCache[clientID]; !exists && len(sess.ClientDetailsCache) >= MaxClientDetailsCache {
		clear(sess.ClientDetailsCache)
	}
	sess.ClientDetailsCache[clientID] = detail
}

// OutlineIndex returns cached channel/member outline lookup tables for filter, rebuilding only
// when TreeGen or filter changes so 20Hz audio repaints allocate zero maps or string keys.
func (sess *SessionState) OutlineIndex(filter string) (
	roots []string,
	children map[string][]string,
	chLookup map[string]service.ChannelDTO,
	clLookup map[string]service.ClientDTO,
) {
	if sess == nil {
		return nil, nil, nil, nil
	}
	if sess.outlineCachedValid && sess.outlineCachedGen == sess.TreeGen && sess.outlineCachedFilter == filter {
		return sess.outlineRoots, sess.outlineChildren, sess.outlineChLookup, sess.outlineClLookup
	}

	children = make(map[string][]string, len(sess.ChannelsByID))
	chLookup = make(map[string]service.ChannelDTO, len(sess.ChannelsByID))
	clLookup = make(map[string]service.ClientDTO, len(sess.ClientsByID))

	var walk func(nodes []service.ChannelTreeNodeDTO) []string
	walk = func(nodes []service.ChannelTreeNodeDTO) []string {
		var keys []string
		for _, n := range nodes {
			chKey := "ch:" + strconv.FormatUint(n.Channel.ID, 10)
			chLookup[chKey] = n.Channel

			chMatch := filter == "" || strings.Contains(strings.ToLower(n.Channel.Name), filter)
			var kids []string

			for _, cl := range n.Clients {
				clKey := "cl:" + strconv.FormatUint(uint64(cl.ID), 10)
				clLookup[clKey] = cl
				if chMatch || strings.Contains(strings.ToLower(cl.Name), filter) {
					kids = append(kids, clKey)
				}
			}

			subKeys := walk(n.Children)
			kids = append(kids, subKeys...)

			if chMatch || len(kids) > 0 {
				keys = append(keys, chKey)
				if len(kids) > 0 {
					children[chKey] = kids
				}
			}
		}
		return keys
	}

	roots = walk(sess.Tree)
	sess.outlineCachedGen = sess.TreeGen
	sess.outlineCachedFilter = filter
	sess.outlineCachedValid = true
	sess.outlineRoots = roots
	sess.outlineChildren = children
	sess.outlineChLookup = chLookup
	sess.outlineClLookup = clLookup
	return roots, children, chLookup, clLookup
}

// ActiveChatTab returns the currently selected chat tab.
func (sess *SessionState) ActiveChatTab() *ChatTab {
	for _, t := range sess.ChatTabs {
		if t.ID == sess.ActiveChatTabID {
			return t
		}
	}
	if len(sess.ChatTabs) > 0 {
		sess.ActiveChatTabID = sess.ChatTabs[0].ID
		return sess.ChatTabs[0]
	}
	return nil
}

// EnsurePMTab returns an existing private-message tab or creates one for the given client.
func (sess *SessionState) EnsurePMTab(clientID uint16, uid, name string) *ChatTab {
	key := pmTabID(clientID, uid)
	for _, t := range sess.ChatTabs {
		if t.ID == key || (uid != "" && t.PeerUID == uid) || (clientID != 0 && t.PeerClientID == clientID) {
			if name != "" {
				t.PeerName = name
				t.Title = name
			}
			if clientID != 0 {
				t.PeerClientID = clientID
			}
			if uid != "" {
				t.PeerUID = uid
			}
			return t
		}
	}
	if name == "" {
		name = fmt.Sprintf("成员 %d", clientID)
	}
	tab := &ChatTab{
		ID:           key,
		Title:        name,
		Kind:         service.ChatTargetClient,
		PeerClientID: clientID,
		PeerUID:      uid,
		PeerName:     name,
		Closable:     true,
	}
	tab.ListState.FollowEnd = true
	sess.ChatTabs = append(sess.ChatTabs, tab)
	return tab
}

// CloseChatTab closes a closable PM tab and moves focus back to Channel tab if needed.
func (sess *SessionState) CloseChatTab(tabID string) {
	for i, t := range sess.ChatTabs {
		if t.ID == tabID && t.Closable {
			sess.ChatTabs = append(sess.ChatTabs[:i], sess.ChatTabs[i+1:]...)
			if sess.ActiveChatTabID == tabID {
				sess.ActiveChatTabID = "channel"
			}
			return
		}
	}
}

// SelectChatTab activates tabID and clears its unread badge.
func (sess *SessionState) SelectChatTab(tabID string) {
	sess.ShowActivityFeed = false
	sess.ActiveChatTabID = tabID
	if tab := sess.ActiveChatTab(); tab != nil {
		tab.Unread = 0
	}
}

// AppendMessage appends a message to a tab using a bounded 500-message ring buffer.
func (s *AppStore) AppendMessage(sess *SessionState, tab *ChatTab, msg ChatMessage) {
	if tab == nil {
		return
	}
	if msg.ID == 0 {
		msg.ID = s.msgSeq.Add(1)
	}
	if msg.At.IsZero() {
		msg.At = time.Now()
	}
	tab.Messages = append(tab.Messages, msg)
	if len(tab.Messages) > MaxChatMessagesPerTab {
		tab.Messages = append([]ChatMessage(nil), tab.Messages[len(tab.Messages)-MaxChatMessagesPerTab:]...)
	}
	if !msg.IsSelf && (sess.ShowActivityFeed || sess.ActiveChatTabID != tab.ID || s.ActivePage != PageWorkspace) {
		tab.Unread++
	}
}

// AppendActivity appends a system/channel event to the separate activity log.
func (s *AppStore) AppendActivity(sess *SessionState, kind, summary string) {
	if sess == nil || strings.TrimSpace(summary) == "" {
		return
	}
	entry := ActivityEntry{
		ID:      s.actSeq.Add(1),
		At:      time.Now(),
		Kind:    kind,
		Summary: summary,
	}
	sess.ActivityFeed = append(sess.ActivityFeed, entry)
	if len(sess.ActivityFeed) > MaxActivityEntries {
		sess.ActivityFeed = append([]ActivityEntry(nil), sess.ActivityFeed[len(sess.ActivityFeed)-MaxActivityEntries:]...)
	}
}

// updateClient keeps the live flags and the sparse set of speaking members in sync.
// A mute update may carry the previous frame's speaking flags.
func (sess *SessionState) updateClient(cl service.ClientDTO) {
	if cl.InputMuted || (cl.OutputMuted && !cl.OutputOnlyMuted) {
		cl.IsTalking, cl.IsWhispering = false, false
	}
	sess.ClientsByID[cl.ID] = cl
	sess.setTalker(cl.ID, cl.IsTalking, cl.IsWhispering)
}

func (sess *SessionState) setTalker(id uint16, talking, whispering bool) {
	if talking || whispering {
		sess.Talkers[id] = TalkerState{Talking: talking, Whispering: whispering}
	} else {
		delete(sess.Talkers, id)
	}
}

// A full refresh also repairs an own-client stop missed by the tray.
func (s *AppStore) applySessionSnapshot(sess *SessionState, snap service.ChannelTreeSnapshotDTO) {
	sess.ApplySnapshot(snap)
	if sess.SessionID == s.ActiveSessionID {
		talk := sess.Talkers[sess.OwnClientID]
		s.Voice.Talking, s.Voice.Whispering = talk.Talking, talk.Whispering
		s.notifyTrayDirty()
	}
}

func (sess *SessionState) ensureOutlineSets() {
	if sess.TreeOutline == nil {
		sess.TreeOutline = ui.NewSet[string]()
	}
	if sess.FilterOutline == nil {
		sess.FilterOutline = ui.NewSet[string]()
	}
}

// ApplySnapshot replaces the session's channel/client/group snapshot atomically.
func (sess *SessionState) ApplySnapshot(snap service.ChannelTreeSnapshotDTO) {
	// A manual refresh can complete after the stop event for the same member.
	if snap.Revision != 0 && snap.Revision < sess.Revision {
		return
	}
	sess.ensureOutlineSets()
	sess.SessionID = snap.SessionID
	sess.Revision = snap.Revision
	sess.Talkers = make(map[uint16]TalkerState)
	sess.OwnClientID = snap.OwnClientID
	sess.Server = snap.Server
	sess.Tree = snap.Tree
	sess.TreeGen++
	sess.outlineCachedValid = false

	sess.ChannelsByID = make(map[uint64]service.ChannelDTO)
	sess.ClientsByID = make(map[uint16]service.ClientDTO)
	sess.ClientsByCh = make(map[uint64][]service.ClientDTO)

	var walk func(nodes []service.ChannelTreeNodeDTO)
	walk = func(nodes []service.ChannelTreeNodeDTO) {
		for _, n := range nodes {
			sess.ChannelsByID[n.Channel.ID] = n.Channel
			if !sess.TreeInitialized {
				sess.TreeOutline.Add(fmt.Sprintf("ch:%d", n.Channel.ID))
			}
			if len(n.Clients) > 0 {
				cls := make([]service.ClientDTO, len(n.Clients))
				copy(cls, n.Clients)
				sess.ClientsByCh[n.Channel.ID] = cls
				for _, cl := range cls {
					sess.updateClient(cl)
					if cl.ID == sess.OwnClientID {
						sess.OwnChannelID = cl.ChannelID
					}
				}
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(snap.Tree)
	sess.TreeInitialized = true

	if len(snap.ServerGroups) > 0 {
		sess.ServerGroups = make(map[uint64]service.ServerGroupDTO, len(snap.ServerGroups))
		for _, g := range snap.ServerGroups {
			sess.ServerGroups[g.ID] = g
		}
	}
	if len(snap.ChannelGroups) > 0 {
		sess.ChannelGroups = make(map[uint64]service.ChannelGroupDTO, len(snap.ChannelGroups))
		for _, g := range snap.ChannelGroups {
			sess.ChannelGroups[g.ID] = g
		}
	}
}

// OrderedChannels returns all known channels in deterministic TS3 tree order,
// appending any delta-only channels sorted by ID so UI lists never jitter across frames.
func (sess *SessionState) OrderedChannels() []service.ChannelDTO {
	if sess == nil || len(sess.ChannelsByID) == 0 {
		return nil
	}
	out := make([]service.ChannelDTO, 0, len(sess.ChannelsByID))
	seen := make(map[uint64]bool, len(sess.ChannelsByID))
	var walk func(nodes []service.ChannelTreeNodeDTO)
	walk = func(nodes []service.ChannelTreeNodeDTO) {
		for _, n := range nodes {
			if ch, ok := sess.ChannelsByID[n.Channel.ID]; ok {
				if !seen[ch.ID] {
					seen[ch.ID] = true
					out = append(out, ch)
				}
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(sess.Tree)
	if len(out) < len(sess.ChannelsByID) {
		var extra []service.ChannelDTO
		for id, ch := range sess.ChannelsByID {
			if !seen[id] {
				extra = append(extra, ch)
			}
		}
		slices.SortFunc(extra, func(a, b service.ChannelDTO) int {
			return cmp.Compare(a.ID, b.ID)
		})
		out = append(out, extra...)
	}
	return out
}

// OrderedClients returns all visible clients in deterministic TS3 tree display order,
// appending any delta-only clients sorted by TalkPower desc, Name asc, ID asc.
func (sess *SessionState) OrderedClients() []service.ClientDTO {
	if sess == nil || len(sess.ClientsByID) == 0 {
		return nil
	}
	out := make([]service.ClientDTO, 0, len(sess.ClientsByID))
	seen := make(map[uint16]bool, len(sess.ClientsByID))
	var walk func(nodes []service.ChannelTreeNodeDTO)
	walk = func(nodes []service.ChannelTreeNodeDTO) {
		for _, n := range nodes {
			for _, cl := range n.Clients {
				if cur, ok := sess.ClientsByID[cl.ID]; ok {
					if !seen[cur.ID] {
						seen[cur.ID] = true
						out = append(out, cur)
					}
				}
			}
			if len(n.Children) > 0 {
				walk(n.Children)
			}
		}
	}
	walk(sess.Tree)
	if len(out) < len(sess.ClientsByID) {
		var extra []service.ClientDTO
		for id, cl := range sess.ClientsByID {
			if !seen[id] {
				extra = append(extra, cl)
			}
		}
		slices.SortFunc(extra, func(a, b service.ClientDTO) int {
			if a.TalkPower != b.TalkPower {
				return cmp.Compare(b.TalkPower, a.TalkPower)
			}
			if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
				return c
			}
			if c := cmp.Compare(a.Name, b.Name); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
		out = append(out, extra...)
	}
	return out
}

// OrderedServerGroups returns server groups sorted deterministically by SortID then ID.
func (sess *SessionState) OrderedServerGroups() []service.ServerGroupDTO {
	if sess == nil || len(sess.ServerGroups) == 0 {
		return nil
	}
	out := make([]service.ServerGroupDTO, 0, len(sess.ServerGroups))
	for _, g := range sess.ServerGroups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b service.ServerGroupDTO) int {
		if a.SortID != b.SortID {
			return cmp.Compare(a.SortID, b.SortID)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// OrderedChannelGroups returns channel groups sorted deterministically by SortID then ID.
func (sess *SessionState) OrderedChannelGroups() []service.ChannelGroupDTO {
	if sess == nil || len(sess.ChannelGroups) == 0 {
		return nil
	}
	out := make([]service.ChannelGroupDTO, 0, len(sess.ChannelGroups))
	for _, g := range sess.ChannelGroups {
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b service.ChannelGroupDTO) int {
		if a.SortID != b.SortID {
			return cmp.Compare(a.SortID, b.SortID)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// OrderedAssignableServerGroups returns regular (assignable) server groups sorted by SortID then ID.
// Falls back to including groups with empty GroupType for minimal test fixtures.
func (sess *SessionState) OrderedAssignableServerGroups() []service.ServerGroupDTO {
	all := sess.OrderedServerGroups()
	if len(all) == 0 {
		return nil
	}
	out := make([]service.ServerGroupDTO, 0, len(all))
	for _, g := range all {
		if g.GroupType == "" || g.GroupType == "regular" {
			out = append(out, g)
		}
	}
	return out
}

// OrderedAssignableChannelGroups returns regular (assignable) channel groups sorted by SortID then ID.
// Falls back to including groups with empty GroupType for minimal test fixtures.
func (sess *SessionState) OrderedAssignableChannelGroups() []service.ChannelGroupDTO {
	all := sess.OrderedChannelGroups()
	if len(all) == 0 {
		return nil
	}
	out := make([]service.ChannelGroupDTO, 0, len(all))
	for _, g := range all {
		if g.GroupType == "" || g.GroupType == "regular" {
			out = append(out, g)
		}
	}
	return out
}

// ClientServerGroups resolves server group DTOs assigned to a client.
func (sess *SessionState) ClientServerGroups(cl service.ClientDTO) []service.ServerGroupDTO {
	out := make([]service.ServerGroupDTO, 0, len(cl.ServerGroups))
	for _, gid := range cl.ServerGroups {
		if g, ok := sess.ServerGroups[gid]; ok && g.Name != "" {
			out = append(out, g)
		}
	}
	return out
}

// ClientServerGroupNames resolves human-readable server group labels for a client.
func (sess *SessionState) ClientServerGroupNames(cl service.ClientDTO) []string {
	out := make([]string, 0, len(cl.ServerGroups))
	for _, gid := range cl.ServerGroups {
		if g, ok := sess.ServerGroups[gid]; ok && g.Name != "" {
			out = append(out, g.Name)
		}
	}
	return out
}

// ClientChannelGroup resolves the channel group DTO for a client.
func (sess *SessionState) ClientChannelGroup(cl service.ClientDTO) (service.ChannelGroupDTO, bool) {
	g, ok := sess.ChannelGroups[cl.ChannelGroupID]
	if !ok || g.Name == "" {
		return service.ChannelGroupDTO{}, false
	}
	return g, true
}

// ClientChannelGroupName resolves the channel group label for a client.
func (sess *SessionState) ClientChannelGroupName(cl service.ClientDTO) string {
	if g, ok := sess.ChannelGroups[cl.ChannelGroupID]; ok {
		return g.Name
	}
	return ""
}

// ChannelSiblings returns the ordered child channels under parentID (0 for top-level roots).
func (sess *SessionState) ChannelSiblings(parentID uint64) []service.ChannelDTO {
	if sess == nil {
		return nil
	}
	var nodes []service.ChannelTreeNodeDTO
	if parentID == 0 {
		nodes = sess.Tree
	} else {
		var find func(list []service.ChannelTreeNodeDTO) []service.ChannelTreeNodeDTO
		find = func(list []service.ChannelTreeNodeDTO) []service.ChannelTreeNodeDTO {
			for _, n := range list {
				if n.Channel.ID == parentID {
					return n.Children
				}
				if sub := find(n.Children); sub != nil {
					return sub
				}
			}
			return nil
		}
		nodes = find(sess.Tree)
	}
	if len(nodes) > 0 {
		out := make([]service.ChannelDTO, 0, len(nodes))
		for _, n := range nodes {
			if cur, ok := sess.ChannelsByID[n.Channel.ID]; ok {
				out = append(out, cur)
			} else {
				out = append(out, n.Channel)
			}
		}
		return out
	}
	// Fallback for fixtures where Tree has not been populated yet.
	var out []service.ChannelDTO
	for _, ch := range sess.ChannelsByID {
		if ch.ParentID == parentID {
			out = append(out, ch)
		}
	}
	slices.SortFunc(out, func(a, b service.ChannelDTO) int {
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// IsChannelDescendant reports whether candidateID is ancestorID itself or lies beneath it.
func (sess *SessionState) IsChannelDescendant(candidateID, ancestorID uint64) bool {
	if sess == nil || candidateID == 0 || ancestorID == 0 {
		return false
	}
	seen := make(map[uint64]bool)
	cur := candidateID
	for cur != 0 {
		if cur == ancestorID {
			return true
		}
		if seen[cur] {
			return false
		}
		seen[cur] = true
		ch, ok := sess.ChannelsByID[cur]
		if !ok {
			return false
		}
		cur = ch.ParentID
	}
	return false
}

// ChannelMoveNeighbors returns the orderIDs for moving channelID up or down one slot within its parent.
func (sess *SessionState) ChannelMoveNeighbors(channelID uint64) (parentID, upOrderID, downOrderID uint64, canUp, canDown bool) {
	if sess == nil || channelID == 0 {
		return 0, 0, 0, false, false
	}
	ch, ok := sess.ChannelsByID[channelID]
	if !ok {
		return 0, 0, 0, false, false
	}
	parentID = ch.ParentID
	siblings := sess.ChannelSiblings(parentID)
	idx := -1
	for i, s := range siblings {
		if s.ID == channelID {
			idx = i
			break
		}
	}
	if idx > 0 {
		canUp = true
		if idx >= 2 {
			upOrderID = siblings[idx-2].ID
		}
	}
	if idx >= 0 && idx+1 < len(siblings) {
		canDown = true
		downOrderID = siblings[idx+1].ID
	}
	return parentID, upOrderID, downOrderID, canUp, canDown
}

// ChannelParentChoice describes a valid parent target for MoveChannelModal.
type ChannelParentChoice struct {
	ID    uint64
	Label string
}

// ChannelParentChoices lists valid parent targets (top-level plus all channels outside excludeID's subtree).
func (sess *SessionState) ChannelParentChoices(excludeID uint64) []ChannelParentChoice {
	out := []ChannelParentChoice{{ID: 0, Label: "顶层（无上级频道）"}}
	if sess == nil {
		return out
	}
	seen := make(map[uint64]bool)
	var walk func(nodes []service.ChannelTreeNodeDTO, depth int)
	walk = func(nodes []service.ChannelTreeNodeDTO, depth int) {
		for _, n := range nodes {
			id := n.Channel.ID
			if seen[id] || id == excludeID || sess.IsChannelDescendant(id, excludeID) {
				continue
			}
			seen[id] = true
			name := n.Channel.Name
			if cur, ok := sess.ChannelsByID[id]; ok {
				name = cur.Name
			}
			prefix := strings.Repeat("  ", depth)
			out = append(out, ChannelParentChoice{ID: id, Label: prefix + name})
			if len(n.Children) > 0 {
				walk(n.Children, depth+1)
			}
		}
	}
	walk(sess.Tree, 1)
	if len(seen) < len(sess.ChannelsByID) {
		var extra []service.ChannelDTO
		for id, ch := range sess.ChannelsByID {
			if !seen[id] && id != excludeID && !sess.IsChannelDescendant(id, excludeID) {
				extra = append(extra, ch)
			}
		}
		slices.SortFunc(extra, func(a, b service.ChannelDTO) int {
			return cmp.Compare(a.ID, b.ID)
		})
		for _, ch := range extra {
			out = append(out, ChannelParentChoice{ID: ch.ID, Label: "  " + ch.Name})
		}
	}
	return out
}

// ClearClientDrag resets any in-progress mobile move-target state.
func (sess *SessionState) ClearClientDrag() {
	if sess == nil {
		return
	}
	sess.MobileMoveClientID = 0
}

// ClearChannelDrag resets the last hovered desktop channel drop zone.
func (sess *SessionState) ClearChannelDrag() {
	if sess == nil {
		return
	}
	sess.ChannelDragTargetID = 0
	sess.ChannelDragZone = 0
}

// CanMoveClient reports whether the local user may attempt to drag-move cl to another channel.
// When the server provides notifyclientpermhints (CanMove != nil), honor it directly;
// otherwise allow the attempt so the server remains authoritative and returns permission errors.
func (sess *SessionState) CanMoveClient(cl service.ClientDTO) bool {
	if sess == nil || sess.State != service.ConnectionStateConnected || cl.ID == 0 || cl.ID == sess.OwnClientID {
		return false
	}
	if cl.CanMove != nil {
		return *cl.CanMove
	}
	return true
}

// RecordStats stores the latest connection telemetry snapshot and synchronizes
// cumulative sent/received byte counts for this connection tab.
func (sess *SessionState) RecordStats(stats service.ConnectionStatsDTO) {
	if sess == nil {
		return
	}
	cp := stats
	sess.LatestStats = &cp
	sess.BytesSentTotal = stats.Local.BytesSentSpeech + stats.Local.BytesSentCtrl + stats.Local.BytesSentKeep
	sess.BytesRecvTotal = stats.Local.BytesRecvSpeech + stats.Local.BytesRecvCtrl + stats.Local.BytesRecvKeep
	ping := stats.Local.PingMs
	if ping <= 0 && stats.ServerClientStats != nil && stats.ServerClientStats.PingMs != nil {
		ping = *stats.ServerClientStats.PingMs
	}
	if ping > 0 {
		sess.Server.PingMs = ping
		sess.RecordPing(ping)
	}
}

// RecordPing appends one RTT sample to the 60-second sparkline buffer.
func (sess *SessionState) RecordPing(ms float64) {
	if ms <= 0 {
		return
	}
	sess.PingHistory = append(sess.PingHistory, ms)
	if len(sess.PingHistory) > MaxPingSamples {
		sess.PingHistory = append([]float64(nil), sess.PingHistory[len(sess.PingHistory)-MaxPingSamples:]...)
	}
}

// UserVolumeFor returns the saved or default [0.0, 4.0] playback volume for uid.
func (s *AppStore) UserVolumeFor(uid string) float64 {
	if uid != "" && s.Settings.Audio.UserVolumes != nil {
		if v, ok := s.Settings.Audio.UserVolumes[uid]; ok {
			return v
		}
	}
	return 1.0
}

// HasCustomUserVolume reports whether uid has a non-default volume override.
func (s *AppStore) HasCustomUserVolume(uid string) bool {
	if uid == "" || s.Settings.Audio.UserVolumes == nil {
		return false
	}
	v, ok := s.Settings.Audio.UserVolumes[uid]
	return ok && (v < 0.99 || v > 1.01)
}

func pmTabID(clientID uint16, uid string) string {
	if strings.TrimSpace(uid) != "" {
		return "pm:" + strings.TrimSpace(uid)
	}
	return fmt.Sprintf("pm:%d", clientID)
}

// debounce runs fn after delay, resetting if key is triggered again before firing.
func (s *AppStore) debounce(key string, delay time.Duration, fn func()) {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()
	if t, ok := s.debouncers[key]; ok {
		t.Stop()
	}
	s.debouncers[key] = time.AfterFunc(delay, fn)
}

// CancelDebouncers cancels all pending slider debounce timers during shutdown.
func (s *AppStore) CancelDebouncers() {
	s.debounceMu.Lock()
	defer s.debounceMu.Unlock()
	for k, t := range s.debouncers {
		t.Stop()
		delete(s.debouncers, k)
	}
}
