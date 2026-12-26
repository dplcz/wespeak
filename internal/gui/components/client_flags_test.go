package components

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestProfileCommanderRoundTrip(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := t.Context()
	conn, err := app.Connection.Connect(ctx, service.ConnectReq{Address: srv.Addr(), Nickname: "Commander", NoAudio: true})
	if err != nil {
		t.Fatal(err)
	}
	st := store.NewAppStore(app)
	t.Cleanup(st.Shutdown)
	st.PhoneMode = true
	st.ActiveSessionID = conn.SessionID
	sess := st.SessionByID(conn.SessionID)
	sess.State = service.ConnectionStateConnected
	sess.OwnClientID = conn.OwnClientID
	get := service.GetClientReq{SessionID: conn.SessionID, ClientID: conn.OwnClientID}
	read := func() service.ClientDTO {
		t.Helper()
		res, err := app.Channel.GetClient(ctx, get)
		if err != nil {
			t.Fatal(err)
		}
		return res.Client
	}
	posted := make(chan func(), 4)
	st.Dispatch = func(fn func()) { posted <- fn }
	view := ui.NewTester(func() { c := ui.Current(); c.SetTheme(st.PaletteTokens().UI); profileModal(st) }, 360, 680)
	defer view.Close()
	for _, want := range []bool{true, false} {
		sess.ClientsByID[conn.OwnClientID] = read()
		st.OpenProfileModal()
		st.Bump()
		view.Frame()
		view.Frame()
		if st.ProfileModal.ChannelCommander == want {
			t.Fatal("switch not initialized from server")
		}
		if err := view.Click("频道指挥官"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		if st.ProfileModal.ChannelCommander != want {
			t.Fatal("switch failed")
		}
		if err := view.Click("保存"); err != nil {
			t.Fatal(err)
		}
		view.Frame()
		select {
		case fn := <-posted:
			fn()
		case <-time.After(3 * time.Second):
			t.Fatal("save not acknowledged")
		}
		end := time.Now().Add(time.Second)
		for read().IsChannelCommander != want && time.Now().Before(end) {
			time.Sleep(10 * time.Millisecond)
		}
		if cl := read(); cl.IsChannelCommander != want || cl.Name != "Commander" || cl.IsRecording || cl.IsAway {
			t.Fatalf("unexpected client state after saving commander=%t", want)
		}
	}
	if _, err := app.Connection.SetChannelCommander(ctx, service.SetChannelCommanderReq{SessionID: "stale"}); err == nil {
		t.Fatal("accepted stale session")
	}
}

func TestRecordingAndCommanderFlags(t *testing.T) {
	st, _ := newPopulatedTestStore(t)
	for _, details := range []bool{false, true} {
		clSig := ui.NewSignalFunc(service.ClientDTO{}, nil)
		view := ui.NewTester(func() {
			ui.Row().Children(func() {
				ui.Dynamic(func() {
					clientFlags(st.PaletteTokens(), clSig.Get(), details)
				})
			})
		}, 320, 180)
		defer view.Close()
		for _, state := range []int{0, 1, 2, 3, 0} {
			cl := service.ClientDTO{
				IsRecording:        state&1 != 0,
				IsChannelCommander: state&2 != 0,
			}
			clSig.Set(cl)
			view.Frame()
			for label, want := range map[string]bool{"正在录音": cl.IsRecording, "频道指挥官": cl.IsChannelCommander} {
				if _, ok := view.Find(label); ok != want {
					t.Fatalf("%s: got %v, want %v (details=%v)", label, ok, want, details)
				}
			}
		}
	}
}
