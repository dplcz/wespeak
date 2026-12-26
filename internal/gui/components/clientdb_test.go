package components

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/internal/ts3mock"
	"ts3client/service"
)

func TestClientDBModalInteraction(t *testing.T) {
	for _, width := range []int{320, 1000} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			srv := ts3mock.Start(t)
			defer srv.Close()
			app, err := service.NewApp(service.AppOptions{ConfigDir: t.TempDir(), DeviceManager: ts3mock.NewAudioDeviceManager(), DisableCapture: true, DisablePlayback: true, AllowCustomLicenseRoot: true})
			if err != nil {
				t.Fatal(err)
			}
			defer app.Close()
			conn, err := app.Connection.Connect(t.Context(), service.ConnectReq{Address: srv.Addr(), Nickname: "Directory", Ephemeral: true, NoAudio: true})
			if err != nil {
				t.Fatal(err)
			}
			st := store.NewAppStore(app)
			defer st.Shutdown()
			st.PhoneMode = width < 500
			st.ActiveSessionID = conn.SessionID
			sess := st.SessionByID(conn.SessionID)
			sess.State = service.ConnectionStateConnected
			snap, err := app.Channel.GetTree(t.Context(), service.GetChannelTreeReq{SessionID: conn.SessionID})
			if err != nil {
				t.Fatal(err)
			}
			sess.ApplySnapshot(snap)
			posted := make(chan func(), 8)
			st.Dispatch = func(f func()) { posted <- f }
			draw := func() {
				c := ui.Current()
				c.SetTheme(st.PaletteTokens().UI)
				clientDBModal(st)
			}
			view := ui.NewTester(draw, float32(width), 680)
			defer view.Close()
			snapshot := func(name string) {
				t.Helper()
				dir := os.Getenv("TS3GUI_SNAPSHOT_DIR")
				if dir == "" {
					return
				}
				if err := os.MkdirAll(dir, 0755); err != nil {
					t.Fatal(err)
				}
				f, err := os.Create(filepath.Join(dir, fmt.Sprintf("directory-%s-%d.png", name, width)))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err = png.Encode(f, ui.Render(draw, width, 680, 1)); err != nil {
					t.Fatal(err)
				}
			}
			frame := func() { view.Frame(); view.Frame() }
			check := func(label string) {
				t.Helper()
				box, ok := view.Find(label)
				if !ok || box.W <= 0 || box.X < 0 || box.X+box.W > float32(width)+1 || box.Y < 0 || box.Y+box.H > 681 {
					t.Fatalf("%q out of bounds %+v: %v", label, box, view.Texts())
				}
			}
			click := func(label string) {
				t.Helper()
				check(label)
				if err := view.Click(label); err != nil {
					t.Fatal(err)
				}
				frame()
			}
			finish := func() {
				t.Helper()
				select {
				case f := <-posted:
					f()
				case <-time.After(3 * time.Second):
					t.Fatalf("missing result: %v", view.Texts())
				}
				frame()
			}
			st.OpenClientDBModal()
			m := st.ClientDBModal
			m.Pattern = "Offline"
			st.Bump()
			frame()
			srv.InjectPermissionDenied("clientdbfind")
			click("查询")
			finish()
			if !strings.Contains(m.Error, "权限不足") || m.Searched {
				t.Fatalf("permission: %+v", m)
			}
			srv.InjectPermissionDenied("")
			click("查询")
			finish()
			check("Offline 用户")
			snapshot("search")
			click("查看")
			finish()
			check("封禁设置")
			check("离线消息")
			check("加入组")
			check("移出组")
			check("删除成员记录…")
			snapshot("detail")
			openByUID := func() {
				t.Helper()
				st.OpenClientDBModal()
				m = st.ClientDBModal
				m.Mode, m.Pattern = "uid", "offline+uid/="
				st.Bump()
				frame()
				click("查询")
				finish()
				click("查看")
				finish()
			}
			click("封禁设置")
			finish()
			if !st.BansModal.Open || st.BansModal.UID != "offline+uid/=" || len(srv.BansSnapshot()) != 0 {
				t.Fatal("ban form must only prefill the matching identity")
			}
			st.BansModal.Open = false
			st.Bump()
			srv.InjectPermissionDenied("clientdbinfo")
			openByUID()
			if !strings.Contains(m.Error, "权限不足") || m.Verified || m.Selected == nil || m.Selected.UID != m.Pattern {
				t.Fatal("detail permission failure lost a successful UID search or enabled mutations")
			}
			click("离线消息")
			if sess.Inbox == nil || !sess.Inbox.Compose || sess.Inbox.Draft.TargetUID != "offline+uid/=" {
				t.Fatal("offline message recipient was not prefilled")
			}
			st.BackOfflineInbox()
			srv.InjectPermissionDenied("")
			openByUID()
			m.Description = "new description | 中文"
			st.Bump()
			frame()
			check("未保存修改")
			srv.InjectPermissionDenied("clientdbedit")
			click("保存")
			finish()
			if m.Error == "" || m.Description != "new description | 中文" || m.Selected.Description == m.Description {
				t.Fatalf("expected error preserving dirty edits: %+v", m)
			}
			check("未保存修改")
			srv.InjectPermissionDenied("")
			click("保存")
			finish()
			if m.Selected == nil || m.Selected.Description != m.Description || m.Error != "" {
				t.Fatalf("save failed: %+v", m)
			}
			if view.HasText("未保存修改") {
				t.Fatalf("expected unsaved indicator cleared after save, texts=%v", view.Texts())
			}
			check("已保存")
			m.GroupID = 7
			st.Bump()
			frame()
			for _, action := range []struct{ button, cmd string }{{"加入组", "servergroupaddclient"}, {"移出组", "servergroupdelclient"}} {
				click(action.button)
				finish()
				op := srv.LastGroupOp()
				if op.Command != action.cmd || op.DBID != 300 || op.GroupID != 7 {
					t.Fatalf("offline group command: %+v, error %q", op, m.Error)
				}
			}
			click("删除成员记录…")
			m.ConfirmID = "301"
			st.Bump()
			frame()
			click("确认删除")
			if m.Busy || !m.ConfirmDelete {
				t.Fatal("accepted incorrect ID")
			}
			click("取消")
			click("删除成员记录…")
			m.ConfirmID = "300"
			st.Bump()
			frame()
			click("确认删除")
			finish()
			finish()
			check("未找到匹配项")
			m.Mode, m.Pattern = "channel", "Lobby"
			st.Bump()
			frame()
			click("查询")
			finish()
			check("Lobby · #1")
			// A late response cannot populate a reopened dialog for this session.
			click("查询")
			st.CloseClientDBModal()
			st.OpenClientDBModal()
			st.Bump()
			finish()
			if st.ClientDBModal == nil || st.ClientDBModal.Searched || st.ClientDBModal.Error != "" {
				t.Fatal("stale result applied")
			}
			st.ActiveSessionID = "new"
			st.Bump()
			frame()
			if st.ClientDBModal != nil {
				t.Fatal("dialog survived a session change")
			}
			assertCleanReactiveTest(t, view)
		})
	}
}
