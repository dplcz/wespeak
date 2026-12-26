package components

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/service"
)

// A structural refresh can land while a member is speaking. Subsequent
// talking events do not rebuild the tree, so check the rendered frames
// themselves, including the cached row's avatar border.
func TestSpeakingIndicatorAfterTreeRefresh(t *testing.T) {
	st, sess := newPopulatedTestStore(t)
	st.Prefs.EnableSoundEffects = false
	st.Prefs.ThemeMode = theme.ModeLight
	peer := sess.ClientsByID[2]
	sess.InspectorKind, sess.InspectClientID = store.InspectClient, peer.ID
	p := st.PaletteTokens()
	st.Bump()
	tree := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(p.UI)
		ChannelTreePane(st)
	}, 320, 640)
	defer tree.Close()
	details := ui.NewTester(func() {
		c := ui.Current()
		c.SetTheme(p.UI)
		InspectorPane(st)
	}, 320, 640)
	defer details.Close()

	check := func(step, status string) {
		t.Helper()
		checkRing := func(name string, view *ui.Tester, radius int) {
			t.Helper()
			view.Frame()
			r, ok := view.Find("A")
			if !ok || !view.HasText(peer.Name) {
				t.Fatalf("%s/%s: missing Alice avatar: %v", step, name, view.Texts())
			}
			cx, cy := int(r.X+r.W/2), int(r.Y+r.H/2)
			img := view.Image()
			for _, flag := range []struct {
				label string
				color s.Color
			}{{"正在说话", p.Talking}, {"正在发送悄悄话", p.Whisper}} {
				count := 0
				for y := cy - radius; y <= cy+radius; y++ {
					for x := cx - radius; x <= cx+radius; x++ {
						pix := img.RGBAAt(x, y)
						if pix.R == flag.color.R && pix.G == flag.color.G && pix.B == flag.color.B {
							count++
						}
					}
				}
				// Count only solid pixels in the ring. Leave room for
				// antialiasing and subpixel differences across platforms.
				if (count >= 8) != (status == flag.label) {
					t.Errorf("%s/%s: expected %s, saw %d pixels for %s", step, name, status, count, flag.label)
				}
			}
		}
		checkRing("tree", tree, 12)
		checkRing("inspector", details, 30)
		if _, ok := details.Find(status); !ok {
			t.Errorf("%s: missing status %s, texts: %v", step, status, details.Texts())
		}
	}
	snapshot := func(rev uint64, talking bool) {
		cl := peer
		cl.IsTalking = talking
		sess.ApplySnapshot(service.ChannelTreeSnapshotDTO{
			SessionID: sess.SessionID, Revision: rev, OwnClientID: sess.OwnClientID,
			Tree: []service.ChannelTreeNodeDTO{{
				Channel: sess.ChannelsByID[1],
				Clients: []service.ClientDTO{sess.ClientsByID[1], cl},
			}},
		})
		st.Bump()
	}
	talk := func(rev uint64, on, whisper bool) {
		st.ApplyEvent(service.Event{
			Name: service.EventClientTalkingChanged, SessionID: sess.SessionID, Revision: rev,
			Payload: service.ClientTalkingChangedEvent{
				SessionID: sess.SessionID, ClientID: peer.ID, Talking: on, Whispering: whisper,
			},
		})
		st.Bump()
	}
	mute := func(rev uint64, on bool) {
		cl := sess.ClientsByID[peer.ID]
		cl.InputMuted = on
		st.ApplyEvent(service.Event{
			Name: service.EventClientUpdated, SessionID: sess.SessionID, Revision: rev,
			Payload: service.ClientUpdatedEvent{SessionID: sess.SessionID, Client: cl},
		})
		st.Bump()
	}

	check("quiet", "在线")
	talk(2, true, false)
	check("start", "正在说话")
	snapshot(3, true)
	check("refresh during speech", "正在说话")
	talk(4, false, false)
	check("stop after refresh", "在线")
	sess.ChannelFilter = peer.Name
	st.Bump()
	check("filtered after stop", "在线")
	talk(5, true, true)
	check("whisper", "正在发送悄悄话")
	snapshot(6, false)
	check("silent snapshot without stop event", "在线")
	talk(7, true, false)
	check("resume", "正在说话")
	mute(8, true)
	check("mute while speaking", "已闭麦")
	mute(9, false)
	check("unmute", "在线")
	talk(10, true, false)
	check("start again", "正在说话")
	talk(11, false, false)
	check("end", "在线")
}
