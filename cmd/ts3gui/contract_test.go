package main

import (
	"context"
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/internal/gui/views"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

// TestGUIConsumesOnlyServicePackage enforces the M5/M6 architectural boundary via AST:
// production files anywhere under cmd/ts3gui, cmd/ts3android, and internal/gui may ONLY
// import ts3client/service and ts3client/internal/gui/... from this module — never client/,
// book/, protocol/, storage/, transport/, voice/, or other internal/ packages.
func TestGUIConsumesOnlyServicePackage(t *testing.T) {
	fset := token.NewFileSet()
	fileCount := 0

	for _, root := range []string{".", "../ts3android", "../../internal/gui"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			fileCount++
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if !strings.HasPrefix(impPath, "ts3client/") {
					continue
				}
				if impPath == "ts3client/service" || strings.HasPrefix(impPath, "ts3client/internal/gui/") {
					continue
				}
				// Android entrypoint may import its native Kotlin plugin bridge (internal/androidvoice);
				// desktop entrypoint and shared internal/gui remain strictly isolated to service/.
				if root == "../ts3android" && impPath == "ts3client/internal/androidvoice" {
					continue
				}
				t.Errorf("%s directly imports forbidden internal layer %q (must consume ts3client/service)", path, impPath)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if fileCount < 10 {
		t.Fatalf("expected >= 10 production Go files across GUI entrypoints and internal/gui, got %d", fileCount)
	}
}

// TestAndroidDoesNotImportDesktopPackage ensures Android-matched production files under
// cmd/ts3android and shared internal/gui never import internal/gui/desktop.
func TestAndroidDoesNotImportDesktopPackage(t *testing.T) {
	ctx := build.Default
	ctx.GOOS = "android"
	ctx.GOARCH = "arm64"
	ctx.CgoEnabled = false

	fset := token.NewFileSet()
	for _, root := range []string{"../ts3android", "../../internal/gui"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			match, err := ctx.MatchFile(filepath.Dir(path), d.Name())
			if err != nil {
				return err
			}
			if !match {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			for _, imp := range f.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if impPath == "ts3client/internal/gui/desktop" || strings.HasPrefix(impPath, "ts3client/internal/gui/desktop/") {
					t.Errorf("%s matches android/arm64 build but imports desktop package %q", path, impPath)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestMobileDoesNotImportVLANPackage ensures Android and iOS matched production files
// never import experimental internal/vlan.
func TestMobileDoesNotImportVLANPackage(t *testing.T) {
	fset := token.NewFileSet()
	roots := []string{"../ts3android", "../../internal/gui", "../../service", "../../client", "../../transport"}
	for _, targetOS := range []string{"android", "ios"} {
		ctx := build.Default
		ctx.GOOS = targetOS
		ctx.GOARCH = "arm64"
		ctx.CgoEnabled = false

		for _, root := range roots {
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				match, err := ctx.MatchFile(filepath.Dir(path), d.Name())
				if err != nil {
					return err
				}
				if !match {
					return nil
				}
				f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
				if err != nil {
					t.Fatalf("parse %s: %v", path, err)
				}
				for _, imp := range f.Imports {
					impPath := strings.Trim(imp.Path.Value, `"`)
					if impPath == "ts3client/internal/vlan" || strings.HasPrefix(impPath, "ts3client/internal/vlan/") {
						t.Errorf("%s matches %s/arm64 build but imports %q", path, targetOS, impPath)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestMobileDoesNotImportScreenSharePackage ensures Android and iOS matched production files
// never import internal/screenshare or github.com/egoist/mygo/plugins/screencapture.
func TestMobileDoesNotImportScreenSharePackage(t *testing.T) {
	fset := token.NewFileSet()
	roots := []string{"../ts3android", "../../internal/gui", "../../service", "../../client", "../../transport"}
	for _, targetOS := range []string{"android", "ios"} {
		ctx := build.Default
		ctx.GOOS = targetOS
		ctx.GOARCH = "arm64"
		ctx.CgoEnabled = false

		for _, root := range roots {
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
					return nil
				}
				match, err := ctx.MatchFile(filepath.Dir(path), d.Name())
				if err != nil {
					return err
				}
				if !match {
					return nil
				}
				f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
				if err != nil {
					t.Fatalf("parse %s: %v", path, err)
				}
				for _, imp := range f.Imports {
					impPath := strings.Trim(imp.Path.Value, `"`)
					if impPath == "ts3client/internal/screenshare" || strings.HasPrefix(impPath, "ts3client/internal/screenshare/") ||
						impPath == "github.com/egoist/mygo/plugins/screencapture" || strings.HasPrefix(impPath, "github.com/egoist/mygo/plugins/screencapture/") {
						t.Errorf("%s matches %s/arm64 build but imports %q", path, targetOS, impPath)
					}
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestNoTechnicalJargonInUserFacingUI scans string literals in components/ and views/ to prevent
// internal protocol/DSP jargon or redundant implementation copy from leaking into user-facing widgets.
func TestNoTechnicalJargonInUserFacingUI(t *testing.T) {
	forbidden := []string{
		"RNNoise",
		"WASAPI",
		"gopus",
		"AES-EAX",
		"Hashcash",
		"KeyOffset",
		"dBFS",
		"FEC/PLC",
		"TS3_FLOODING",
		"OpusVoice",
		"NP=0",
		"NP=1",
		"STUN",
		"WVP1",
		"WVS1",
		"WVL1",
		"H.264",
		"Annex-B",
		"MFT",
		"NV12",
		"I420",
		"D3D11",
		"DXVA2",
		"GOP",
		"IDR",
		"MTU",
		"Symmetric NAT",
		"NAT-PMP",
		"UPnP",
		"在线实时生效",
		"修改自动落盘",
		"支持在线热切换",
	}

	fset := token.NewFileSet()
	for _, root := range []string{"../../internal/gui/components", "../../internal/gui/views"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				lit, ok := n.(*ast.BasicLit)
				if !ok || lit.Kind != token.STRING {
					return true
				}
				val, err := strconv.Unquote(lit.Value)
				if err != nil {
					return true
				}
				for _, bad := range forbidden {
					if strings.Contains(val, bad) {
						t.Errorf("%s:%d contains forbidden jargon/redundant copy %q in literal %q",
							path, fset.Position(lit.Pos()).Line, bad, val)
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestHeadlessRenderAllPages exercises mygo's headless ui.NewTester across every major page,
// modal, compact breakpoint, and connected workspace state with zero GPU requirement.
func TestHeadlessRenderAllPages(t *testing.T) {
	mockAudio := ts3mock.NewAudioDeviceManager()
	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          mockAudio,
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	ctx := context.Background()
	_, _ = app.Identity.Create(ctx, service.CreateIdentityReq{
		Name:             "默认账号",
		DefaultNickname:  "TestUser",
		MinSecurityLevel: 8,
		SetDefault:       true,
	})
	_, _ = app.Bookmark.Create(ctx, service.CreateBookmarkReq{
		Name:     "示例语音服",
		Host:     "voice.example.invalid",
		Port:     9987,
		Nickname: "TestUser",
	})

	st := store.NewAppStore(app)
	var dispatchMu sync.Mutex
	var pendingDispatch []func()
	st.Dispatch = func(fn func()) {
		dispatchMu.Lock()
		pendingDispatch = append(pendingDispatch, fn)
		dispatchMu.Unlock()
	}
	drainDispatch := func() {
		for {
			dispatchMu.Lock()
			if len(pendingDispatch) == 0 {
				dispatchMu.Unlock()
				return
			}
			batch := pendingDispatch
			pendingDispatch = nil
			dispatchMu.Unlock()
			for _, fn := range batch {
				fn()
			}
		}
	}
	defer st.Shutdown()
	st.Bootstrap()

	// Helper to build one full frame cleanly without panics, duplicate keys, or reactive mistakes.
	renderAt := func(w, h int) {
		t.Helper()
		drainDispatch()
		tt := ui.NewTester(func() {
			views.AppView(st)
		}, float32(w), float32(h))
		defer tt.Close()
		tt.Frame()
		if u := tt.Untracked(); len(u) > 0 {
			t.Errorf("(%dx%d) untracked reads: %v", w, h, u)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Errorf("(%dx%d) static effects: %v", w, h, se)
		}
		if ow := tt.OwnedWrites(); len(ow) > 0 {
			t.Errorf("(%dx%d) owned writes: %v", w, h, ow)
		}
	}

	// 1. Disconnected Welcome Hub, Bookmarks, Identities, Audio, Settings
	for _, pg := range []store.Page{
		store.PageWorkspace,
		store.PageBookmarks,
		store.PageIdentities,
		store.PageAudio,
		store.PageSettings,
	} {
		st.ActivePage = pg
		st.Bump()
		renderAt(1200, 760)
	}

	// 2. Connected 3-column Workspace + Compact breakpoint + Modals + Command Palette
	srv := ts3mock.Start(t)
	defer srv.Close()
	autoRec := false
	resp, err := app.Connection.Connect(ctx, service.ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "TestUser",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("connect mock server: %v", err)
	}
	snap, err := app.Channel.GetTree(ctx, service.GetChannelTreeReq{SessionID: resp.SessionID})
	if err != nil {
		t.Fatalf("get tree: %v", err)
	}
	st.ActiveSessionID = resp.SessionID
	sess := st.SessionByID(resp.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.ApplySnapshot(snap)
	st.ActivePage = store.PageWorkspace
	st.Bump()

	// Wide 3-column layout (Server, Channel, and Client inspector modes)
	sess.InspectorKind = store.InspectServer
	st.Bump()
	renderAt(1200, 760)
	sess.InspectorKind = store.InspectChannel
	sess.InspectChannelID = 1
	st.Bump()
	renderAt(1200, 760)
	for cid := range sess.ClientsByID {
		sess.InspectorKind = store.InspectClient
		sess.InspectClientID = cid
		st.Bump()
		renderAt(1200, 760)
		break
	}

	// Activity feed toggle & Compact width (< 1120px)
	sess.ShowActivityFeed = true
	st.Bump()
	renderAt(960, 640)
	sess.ShowActivityFeed = false
	st.Bump()

	// Command Palette & Popovers & Modals
	st.Palette.Open.Set(true)
	renderAt(1200, 760)
	st.Palette.Open.Set(false)

	st.NetPopoverOpen = true
	st.Bump()
	renderAt(1200, 760)
	st.NetPopoverOpen = false

	st.QuickConnectModalOpen = true
	st.Bump()
	renderAt(1200, 760)
	st.QuickConnectModalOpen = false

	st.WhisperModal.Open = true
	st.Bump()
	renderAt(1200, 760)
	st.WhisperModal.Open = false

	st.PrivilegeKeyModal.Open = true
	st.PrivilegeKeyModal.FromServerHint = true
	st.Bump()
	renderAt(1200, 760)
	st.PrivilegeKeyModal.Open = false
	st.PrivilegeKeyModal.FromServerHint = false

	st.ClientModerationModal = store.ClientModerationModalState{Open: true, Mode: "ban", ClientID: 20, ClientName: "Alice", BanDurationSec: 3600}
	st.Bump()
	renderAt(1200, 760)
	st.ClientModerationModal = store.ClientModerationModalState{}

	st.MoveClientModal = store.MoveClientModalState{Open: true, ClientID: 20, ClientName: "Alice", TargetChannelID: 1}
	st.Bump()
	renderAt(1200, 760)
	st.MoveClientModal = store.MoveClientModalState{}

	st.ChannelEditorModal = store.ChannelEditorModalState{Open: true, Name: "Test", ChannelType: "permanent", Codec: "opus_voice", Quality: 6}
	st.Bump()
	renderAt(1200, 760)
	st.ChannelEditorModal.Editing = true
	st.ChannelEditorModal.HasPassword = true
	st.Bump()
	renderAt(1200, 760)
	st.ChannelEditorModal = store.ChannelEditorModalState{}

	st.ChannelDeleteModal = store.ChannelDeleteModalState{Open: true, ChannelID: 2, ChannelName: "Lobby"}
	st.Bump()
	renderAt(1200, 760)
	st.ChannelDeleteModal = store.ChannelDeleteModalState{}

	st.ClientGroupsModal = store.ClientGroupsModalState{Open: true, ClientID: 20, ClientName: "Alice", ClientDatabaseID: 200, ChannelID: 2, ChannelName: "Lobby"}
	st.Bump()
	renderAt(1200, 760)
	st.ClientGroupsModal = store.ClientGroupsModalState{}

	st.PrivilegeKeysModal = store.PrivilegeKeysModalState{
		Open:               true,
		TokenType:          "channel_group",
		GroupID:            5,
		ChannelID:          1,
		LastGeneratedToken: "TEST-GENERATED-KEY",
		Keys: []service.PrivilegeKeyDTO{
			{Token: "KEY-1", Type: "server_group", GroupID: 6, GroupName: "Server Admin", CreatedUnix: 1700000000, Description: "Invite"},
			{Token: "KEY-2", Type: "channel_group", GroupID: 5, GroupName: "Channel Admin", ChannelID: 1, ChannelName: "Lobby", CreatedUnix: 1700000100},
		},
	}
	st.Bump()
	renderAt(1200, 760)
	st.PrivilegeKeysModal.TokenType = "server_group"
	st.Bump()
	renderAt(390, 844)
	st.PrivilegeKeysModal = store.PrivilegeKeysModalState{}

	st.ServerEditModal = store.ServerEditModalState{Open: true, Name: "WeSpeak", WelcomeMessage: "Hi", HostMessage: "Notice", HostMessageMode: "modal", HasPassword: true, MaxClientsStr: "32", SecurityLevelStr: "8"}
	st.Bump()
	renderAt(1200, 760)
	st.ServerEditModal = store.ServerEditModalState{}

	st.BansModal = store.BansModalState{
		Open:        true,
		DurationSec: 3600,
		Bans: []service.BanEntryDTO{
			{BanID: 1, IP: "198.51.100.10", Name: "Spammer", UID: "badUID123=", DurationSec: 0, InvokerName: "Admin", Reason: "Spam", Enforcements: 3, CreatedUnix: 1700000000},
		},
	}
	st.Bump()
	renderAt(1200, 760)
	st.BansModal = store.BansModalState{}

	// Channel tree filtering
	sess.ChannelFilter = "lobby"
	st.Bump()
	renderAt(1200, 760)
	sess.ChannelFilter = ""
	st.Bump()
	renderAt(1200, 760)

	// Optional visual QA screenshot export when TS3GUI_SNAPSHOT_DIR is set.
	if outDir := os.Getenv("TS3GUI_SNAPSHOT_DIR"); outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("mkdir snapshot dir: %v", err)
		}
		saveShot := func(name string, w, h int) {
			t.Helper()
			img := ui.Render(func() { views.AppView(st) }, w, h, 1.5)
			f, err := os.Create(filepath.Join(outDir, name+".png"))
			if err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatalf("encode %s: %v", name, err)
			}
		}

		// Populate realistic chat messages, poke card, talking state, ping history, and mic level.
		tab := sess.ActiveChatTab()
		st.AppendMessage(sess, tab, store.ChatMessage{
			At: time.Now().Add(-2 * time.Minute), SenderID: 2, SenderName: "Alice", SenderUID: "aliceUID123=",
			Text: "大家晚上好，等会开一把吗？",
		})
		st.AppendMessage(sess, tab, store.ChatMessage{
			At: time.Now().Add(-1 * time.Minute), SenderID: sess.OwnClientID, SenderName: "TestUser",
			Text: "来啦，刚调好麦克风，声音清晰吗？", IsSelf: true,
		})
		st.AppendMessage(sess, tab, store.ChatMessage{
			At: time.Now(), SenderID: 2, SenderName: "Alice", SenderUID: "aliceUID123=",
			Text: "非常清楚，快进大厅开黑！", IsPoke: true,
		})
		sess.Talkers[2] = store.TalkerState{Talking: true}
		for _, ms := range []float64{24, 26, 25, 29, 27, 24, 23, 28, 31, 26, 25, 24, 26} {
			sess.RecordPing(ms)
		}
		sess.Server.PingMs = 26
		st.SetAudioLevel(service.AudioLevelDTO{
			RMSDB: -28, PeakDB: -18, NoiseFloorDB: -62, DynamicThresholdDB: -46, SpeechProb: 0.91, Active: true,
		})
		st.BumpAudioLevel()

		// 1. Connected Workspace (Dark)
		st.Prefs.ThemeMode = theme.ModeDark
		st.ActivePage = store.PageWorkspace
		sess.InspectorKind = store.InspectClient
		for cid, cl := range sess.ClientsByID {
			if cid != sess.OwnClientID {
				sess.InspectClientID = cl.ID
				sess.Talkers[cl.ID] = store.TalkerState{Talking: true}
				break
			}
		}
		st.Bump()
		saveShot("01_workspace_dark", 1200, 760)
		if sess.InspectClientID != 0 {
			sess.ClientContextMenuID = sess.InspectClientID
			st.Bump()
			saveShot("07_client_context_menu", 1200, 760)
			sess.ClientContextMenuID = 0
		}

		// 2. Connected Workspace (Light)
		st.Prefs.ThemeMode = theme.ModeLight
		st.Bump()
		saveShot("02_workspace_light", 1200, 760)

		// 3. Audio Settings (Dark + Live Mic Meter)
		st.Prefs.ThemeMode = theme.ModeDark
		st.ActivePage = store.PageAudio
		st.MicTest.Running = true
		st.Bump()
		saveShot("03_audio_settings", 1200, 760)
		st.MicTest.Running = false

		// 4. Identities & Security Level Upgrade
		st.ActivePage = store.PageIdentities
		st.Bump()
		saveShot("04_identities", 1200, 760)

		// 5. General Settings
		st.ActivePage = store.PageSettings
		st.Bump()
		saveShot("05_settings", 1200, 760)

		// 6. Disconnected Welcome Hub
		st.ActiveSessionID = ""
		st.ActivePage = store.PageWorkspace
		st.Bump()
		saveShot("06_welcome_hub", 1200, 760)
	}
}

// TestNoUnorderedMapIterationInUIViews enforces via AST that UI rendering code under
// internal/components and internal/views never ranges directly over unordered session maps
// (which would cause lists to reshuffle on every 20Hz audio-level repaint).
func TestNoUnorderedMapIterationInUIViews(t *testing.T) {
	forbiddenMaps := map[string]bool{
		"ChannelsByID":    true,
		"ClientsByID":     true,
		"ServerGroups":    true,
		"ChannelGroups":   true,
		"SelectedClients": true,
		"SelectedChans":   true,
		"Talkers":         true,
		"Composing":       true,
		"Sessions":        true,
	}

	fset := token.NewFileSet()
	for _, root := range []string{"../../internal/gui/components", "../../internal/gui/views"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return nil
			}
			f, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				t.Fatalf("parse %s: %v", path, err)
			}
			ast.Inspect(f, func(n ast.Node) bool {
				rs, ok := n.(*ast.RangeStmt)
				if !ok {
					return true
				}
				sel, ok := rs.X.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				if forbiddenMaps[sel.Sel.Name] {
					t.Errorf("%s:%d ranges directly over unordered map field %q; use a deterministically ordered accessor instead",
						path, fset.Position(rs.Pos()).Line, sel.Sel.Name)
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
