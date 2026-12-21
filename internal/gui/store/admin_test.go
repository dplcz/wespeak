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
		ConfigDir:     t.TempDir(),
		DeviceManager: ts3mock.NewAudioDeviceManager(),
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
		return !st.ChannelEditorModal.Open && ok && ch.Name == "Raid Alpha"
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
