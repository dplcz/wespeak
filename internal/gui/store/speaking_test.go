package store

import (
	"testing"

	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestTalkingSnapshotReconciliation(t *testing.T) {
	const id = uint16(8)
	app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager()})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	st := NewAppStore(app)
	st.ActiveSessionID = "speaking"
	sess := st.SessionByID(st.ActiveSessionID)
	sess.State = service.ConnectionStateConnected
	peer := service.ClientDTO{ID: id, Name: "Peer", UID: "first", ChannelID: 1, IsTalking: true, IsWhispering: true}
	snap := func(rev uint64, people ...service.ClientDTO) service.ChannelTreeSnapshotDTO {
		return service.ChannelTreeSnapshotDTO{
			Revision: rev, SessionID: sess.SessionID, OwnClientID: 1,
			Tree: []service.ChannelTreeNodeDTO{{Channel: service.ChannelDTO{ID: 1}, Clients: people}},
		}
	}
	talk := func(rev uint64, on bool) {
		st.ApplyEvent(service.Event{
			Name: service.EventClientTalkingChanged, SessionID: sess.SessionID, Revision: rev,
			Payload: service.ClientTalkingChangedEvent{SessionID: sess.SessionID, ClientID: id, Talking: on},
		})
	}
	silent := func(step string) {
		t.Helper()
		cl := sess.ClientsByID[id]
		if _, ok := sess.Talkers[id]; ok || cl.IsTalking || cl.IsWhispering {
			t.Errorf("%s: stale speaking state in map=%v, member flags=%v/%v", step, ok, cl.IsTalking, cl.IsWhispering)
		}
	}
	initial := snap(1, peer)
	sess.ApplySnapshot(initial)
	talk(2, false)
	silent("stop")
	sess.ApplySnapshot(initial)
	silent("earlier refresh delivered after stop")
	talk(3, true)
	if !sess.Talkers[id].Talking {
		t.Fatal("new speech after stop not shown")
	}
	quiet := peer
	quiet.IsTalking, quiet.IsWhispering = false, false
	sess.ApplySnapshot(snap(4, quiet))
	silent("silent refresh replaces lost stop")
	talk(5, true)
	muted := peer
	muted.InputMuted = true
	st.ApplyEvent(service.Event{
		Name: service.EventClientUpdated, SessionID: sess.SessionID, Revision: 6,
		Payload: service.ClientUpdatedEvent{SessionID: sess.SessionID, Client: muted},
	})
	silent("muted")
	talk(6, true)
	silent("late voice after mute")
	sess.ApplySnapshot(snap(7, muted))
	silent("refresh while muted")
	quiet.UID = "replacement"
	sess.ApplySnapshot(snap(8, quiet))
	silent("ID reuse")
	talk(9, true)
	if !sess.Talkers[id].Talking {
		t.Fatal("replacement did not light up")
	}
	sess.ApplySnapshot(snap(10))
	silent("left")
	talk(9, true)
	silent("late start after leaving")

	trayDirty := false
	st.OnTrayDirty = func() { trayDirty = true }
	st.Voice.Talking = true
	st.applySessionSnapshot(sess, snap(11, service.ClientDTO{ID: 1, ChannelID: 1}))
	if st.Voice.Talking || !trayDirty {
		t.Error("silent refresh did not repair local voice and tray")
	}
}
