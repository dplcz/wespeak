package store

import (
	"sync"
	"testing"
	"time"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestAdminModalsAndChannelCRUD(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.Bootstrap()

	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "AdminGui"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected with Alice visible", func() bool {
		if !st.IsConnected() {
			return false
		}
		_, ok := st.Session().ClientsByID[20]
		return ok
	})

	// 1. Create channel validation and execution.
	uiMu.Lock()
	st.OpenCreateChannelModal(nil)
	st.ChannelEditorModal.Name = "   "
	st.SubmitChannelEditorModal()
	if st.ChannelEditorModal.Error != "频道名称不能为空" {
		uiMu.Unlock()
		t.Fatalf("unexpected empty name error: %q", st.ChannelEditorModal.Error)
	}
	st.ChannelEditorModal.Name = "Raid Room"
	st.ChannelEditorModal.MaxClientsStr = "abc"
	st.SubmitChannelEditorModal()
	if st.ChannelEditorModal.Error == "" {
		uiMu.Unlock()
		t.Fatal("expected max clients validation error")
	}
	st.ChannelEditorModal.MaxClientsStr = "8"
	st.ChannelEditorModal.Codec = "opus_music"
	st.SubmitChannelEditorModal()
	uiMu.Unlock()

	var createdCh service.ChannelDTO
	waitUntil("created channel synced into store", func() bool {
		if st.ChannelEditorModal.Open {
			return false
		}
		for _, ch := range st.Session().OrderedChannels() {
			if ch.Name == "Raid Room" {
				createdCh = ch
				return true
			}
		}
		return false
	})

	// 2. Edit channel.
	uiMu.Lock()
	st.OpenEditChannelModal(createdCh)
	st.ChannelEditorModal.Name = "Raid Alpha"
	st.SubmitChannelEditorModal()
	uiMu.Unlock()

	waitUntil("edited channel name synced", func() bool {
		ch, ok := st.Session().ChannelsByID[createdCh.ID]
		return st.ChannelEditorModal.Open && !st.ChannelEditorModal.Submitting &&
			!st.ChannelEditorModal.HasUnsavedChanges() && ok && ch.Name == "Raid Alpha"
	})

	// 3. Move, grant talk power, kick channel, ban.
	uiMu.Lock()
	alice := st.Session().ClientsByID[20]
	st.MoveClientToOwnChannel(alice)
	st.ToggleClientTalkPower(alice)
	st.OpenKickModal(alice, "channel")
	st.ClientModerationModal.Reason = "calm"
	st.SubmitModerationModal()
	uiMu.Unlock()

	waitUntil("moderation kick modal completed", func() bool {
		return !st.ClientModerationModal.Open
	})
	if clid, granted := srv.LastTalker(); clid != 20 || !granted {
		t.Fatalf("expected talker granted for Alice, got clid=%d granted=%v", clid, granted)
	}
	if clid, _, msg := srv.LastKick(); clid != 20 || msg != "calm" {
		t.Fatalf("expected kick Alice calm, got clid=%d msg=%q", clid, msg)
	}

	// 4. Delete channel.
	uiMu.Lock()
	ch := st.Session().ChannelsByID[createdCh.ID]
	st.OpenDeleteChannelModal(ch)
	st.ChannelDeleteModal.Force = true
	st.SubmitDeleteChannelModal()
	uiMu.Unlock()

	waitUntil("deleted channel removed from store", func() bool {
		_, exists := st.Session().ChannelsByID[createdCh.ID]
		return !st.ChannelDeleteModal.Open && !exists
	})
}

func TestAdminBatch2Modals(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	app, err := service.NewApp(service.AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	var uiMu sync.Mutex
	st := NewAppStore(app)
	defer st.Shutdown()
	st.Dispatch = func(fn func()) {
		uiMu.Lock()
		defer uiMu.Unlock()
		fn()
	}
	st.Bootstrap()

	bridge := NewEventBridge(st)
	bridge.Start()
	defer bridge.Stop()

	waitUntil := func(desc string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			uiMu.Lock()
			ok := cond()
			uiMu.Unlock()
			if ok {
				return
			}
			time.Sleep(15 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for: %s", desc)
	}

	uiMu.Lock()
	st.QuickConnect.Address = srv.Addr()
	st.QuickConnect.Nickname = "Batch2Admin"
	st.QuickConnect.AutoReconnect = false
	st.ConnectQuick()
	uiMu.Unlock()

	waitUntil("connected with Alice and groups loaded", func() bool {
		if !st.IsConnected() {
			return false
		}
		_, hasAlice := st.Session().ClientsByID[20]
		return hasAlice && len(st.Session().OrderedAssignableServerGroups()) >= 2
	})

	// 1. ClientGroupsModal: assignable groups exclude template groups, add/remove SG and set CG.
	uiMu.Lock()
	for _, g := range st.Session().OrderedAssignableServerGroups() {
		if g.GroupType == "template" {
			uiMu.Unlock()
			t.Fatalf("template group leaked into assignable list: %+v", g)
		}
	}
	alice := st.Session().ClientsByID[20]
	st.OpenClientGroupsModal(alice)
	st.SetClientServerGroup(6, true)
	uiMu.Unlock()

	waitUntil("Alice granted server group 6", func() bool {
		if st.ClientGroupsModal.Busy {
			return false
		}
		cl, ok := st.Session().ClientsByID[20]
		if !ok {
			return false
		}
		for _, gid := range cl.ServerGroups {
			if gid == 6 {
				return true
			}
		}
		return false
	})

	uiMu.Lock()
	st.SetClientChannelGroup(5)
	uiMu.Unlock()

	waitUntil("Alice channel group updated to 5", func() bool {
		cl, ok := st.Session().ClientsByID[20]
		return !st.ClientGroupsModal.Busy && ok && cl.ChannelGroupID == 5
	})

	// 2. PrivilegeKeysModal: generate -> listed -> delete.
	uiMu.Lock()
	st.OpenPrivilegeKeysModal()
	st.PrivilegeKeysModal.TokenType = "server_group"
	st.PrivilegeKeysModal.GroupID = 6
	st.PrivilegeKeysModal.Description = "VIP"
	st.CreatePrivilegeKey()
	uiMu.Unlock()

	var genTok string
	waitUntil("privilege key created and listed", func() bool {
		if st.PrivilegeKeysModal.LastGeneratedToken == "" || len(st.PrivilegeKeysModal.Keys) != 1 || st.PrivilegeKeysModal.Loading {
			return false
		}
		genTok = st.PrivilegeKeysModal.LastGeneratedToken
		return true
	})

	uiMu.Lock()
	st.DeletePrivilegeKey(genTok)
	uiMu.Unlock()

	waitUntil("privilege key deleted and list emptied", func() bool {
		return st.PrivilegeKeysModal.DeletingToken == "" && !st.PrivilegeKeysModal.Loading && len(st.PrivilegeKeysModal.Keys) == 0
	})

	// 3. ServerEditModal: validation + submit + updated summary in store.
	uiMu.Lock()
	st.OpenServerEditModal()
	st.ServerEditModal.Dirty = true
	st.ServerEditModal.Name = "   "
	st.SubmitServerEditModal()
	if st.ServerEditModal.Error == "" {
		uiMu.Unlock()
		t.Fatal("expected empty server name validation error")
	}
	st.ServerEditModal.Name = "Guild Voice"
	st.ServerEditModal.WelcomeMessage = "Welcome aboard"
	st.ServerEditModal.HostMessage = "Be nice"
	st.ServerEditModal.HostMessageMode = "modal"
	st.ServerEditModal.Password = "guildpw"
	st.ServerEditModal.MaxClientsStr = "50"
	st.ServerEditModal.SecurityLevelStr = "12"
	st.SubmitServerEditModal()
	uiMu.Unlock()

	waitUntil("server edit applied in store", func() bool {
		srvDTO := st.Session().Server
		return st.ServerEditModal.Open && !st.ServerEditModal.Submitting && !st.ServerEditModal.SyncDirty() &&
			st.ServerEditModal.Password == "" && srvDTO.Name == "Guild Voice" && srvDTO.WelcomeMessage == "Welcome aboard" &&
			srvDTO.HostMessage == "Be nice" && srvDTO.HostMessageMode == "modal" && srvDTO.MaxClients == 50 &&
			srvDTO.HasPassword != nil && *srvDTO.HasPassword && srvDTO.NeededSecurityLevel != nil && *srvDTO.NeededSecurityLevel == 12
	})

	// 4. BansModal: validation + add + list + delete.
	uiMu.Lock()
	st.OpenBansModal()
	st.AddBanFromModal()
	if st.BansModal.Error == "" {
		uiMu.Unlock()
		t.Fatal("expected ban target validation error")
	}
	st.BansModal.IP = "198.51.100.42"
	st.BansModal.Reason = "Raid"
	st.AddBanFromModal()
	uiMu.Unlock()

	var banID uint32
	waitUntil("ban added and listed", func() bool {
		if st.BansModal.Loading || len(st.BansModal.Bans) != 1 {
			return false
		}
		banID = st.BansModal.Bans[0].BanID
		return true
	})

	uiMu.Lock()
	st.DeleteBan(banID)
	uiMu.Unlock()

	waitUntil("ban removed from list", func() bool {
		return st.BansModal.DeletingBanID == 0 && !st.BansModal.Loading && len(st.BansModal.Bans) == 0
	})
}
