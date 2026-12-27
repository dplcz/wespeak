package components

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestOfflineInboxInteraction(t *testing.T) {
	for _, width := range []int{360, 1000} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			srv := ts3mock.Start(t)
			defer srv.Close()
			app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), AllowCustomLicenseRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			connected, err := app.Connection.Connect(t.Context(), service.ConnectReq{Address: srv.Addr(), Nickname: "Inbox", NoAudio: true})
			if err != nil {
				t.Fatal(err)
			}
			st := store.NewAppStore(app)
			defer st.Shutdown()
			st.ActiveSessionID = connected.SessionID
			st.ActivePage = store.PageWorkspace
			st.PhoneMode = width == 360
			sess := st.SessionByID(st.ActiveSessionID)
			sess.State = service.ConnectionStateConnected
			sess.OwnClientID = connected.OwnClientID
			sess.Server.Name = strings.Repeat("长服务器名", 10)
			sess.ClientsByID[sess.OwnClientID] = service.ClientDTO{ID: sess.OwnClientID, UID: connected.Identity.UID, UnreadMessages: 5}
			posted := make(chan func(), 4)
			st.Dispatch = func(f func()) { posted <- f }
			st.Bump()
			view := ui.NewTester(func() {
				if st.PhoneMode {
					MobileTopBar(st)
				} else {
					TitleBar(st)
				}
				offlineModal(st)
			}, float32(width), 680)
			defer view.Close()
			view.Frame()
			check := func(label string) {
				t.Helper()
				box, ok := view.Find(label)
				if !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width)+1 || box.Y < 0 || box.Y+box.H > 681 {
					t.Fatalf("outside viewport %q: %+v in %v", label, box, view.Texts())
				}
			}
			click := func(label string) {
				t.Helper()
				if err := view.Click(label); err != nil {
					t.Fatalf("click %q: %v; %v", label, err, view.Texts())
				}
				view.Frame()
			}
			finish := func() {
				t.Helper()
				select {
				case f := <-posted:
					f()
				case <-time.After(3 * time.Second):
					t.Fatalf("missing action: %v", view.Texts())
				}
				view.Frame()
			}
			check("5")
			me := sess.ClientsByID[sess.OwnClientID]
			me.UnreadMessages = 123
			st.ApplyEvent(service.Event{Name: service.EventClientUpdated, SessionID: sess.SessionID,
				Payload: service.ClientUpdatedEvent{SessionID: sess.SessionID, Client: me}})
			st.Bump()
			view.Frame()
			check("99+")
			click("离线消息")
			finish()
			check("暂无离线消息")
			click("写消息")
			check("收件人 UID")
			check("发送")
			click("发送")
			check("请填写收件人 UID、主题和正文")
			d := &sess.Inbox.Draft
			click("收件人身份")
			view.Type(connected.Identity.UID)
			click("消息主题")
			view.Type("Hello")
			click("消息正文")
			view.Type("Offline | 消息")
			view.Frame()
			srv.InjectPermissionDenied("messageadd")
			click("发送")
			finish()
			check("没有执行此操作的权限")
			if !sess.Inbox.Compose || d.TargetUID != connected.Identity.UID || d.Message != "Offline | 消息" || d.Subject != "Hello" {
				t.Fatal("failed send dropped the draft")
			}
			srv.InjectPermissionDenied("")
			click("发送")
			finish()
			click("刷新")
			finish()
			check("1 条未读")
			click("Hello")
			finish()
			check("Offline | 消息")
			check("返回")
			check("回复")
			click("标为已读")
			finish()
			check("标为未读")
			click("回复")
			if sess.Inbox.Draft.TargetUID != connected.Identity.UID || sess.Inbox.Draft.Subject != "Re: Hello" {
				t.Fatal("incorrect reply recipient")
			}
			click("取消")
			click("删除")
			click("取消")
			check("Offline | 消息")
			srv.InjectPermissionDenied("messagedel")
			click("删除")
			click("确认删除")
			finish()
			check("没有执行此操作的权限")
			check("确认删除")
			srv.InjectPermissionDenied("")
			click("确认删除")
			finish()
			check("暂无离线消息")
			click("刷新")
			st.BackOfflineInbox()
			st.ComposeOfflineMessage(connected.Identity.UID)
			finish()
			if m := sess.Inbox; m == nil || !m.Compose || m.Messages != nil || m.Draft.TargetUID != connected.Identity.UID {
				t.Fatal("late response overwrote compose state")
			}
			click("取消")
			if sess.Inbox != nil {
				t.Fatal("closed inbox retained private draft")
			}
			assertCleanReactiveTest(t, view)
		})
	}
}
