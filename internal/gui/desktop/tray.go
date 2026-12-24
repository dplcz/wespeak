package desktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"runtime"

	"github.com/egoist/mygo"

	"ts3client/internal/gui/store"
)

type trayVisualState string

const (
	trayOffline  trayVisualState = "offline"
	trayOnline   trayVisualState = "online"
	trayTalking  trayVisualState = "talking"
	trayMuted    trayVisualState = "muted"
	trayDeafened trayVisualState = "deafened"
	trayAway     trayVisualState = "away"
)

// TrayController owns the OS system tray icon and dynamic context menu.
type TrayController struct {
	tray      *mygo.Tray
	store     *store.AppStore
	showWin   func()
	toggleWin func()
	quitApp   func()
	lastState trayVisualState
	iconCache map[trayVisualState][]byte
}

// NewTrayController creates and initializes the OS system tray icon and menu.
func NewTrayController(st *store.AppStore, showWin, toggleWin, quitApp func()) (*TrayController, error) {
	tc := &TrayController{
		store:     st,
		showWin:   showWin,
		toggleWin: toggleWin,
		quitApp:   quitApp,
		iconCache: make(map[trayVisualState][]byte),
	}
	iconBytes := tc.iconFor(trayOffline)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		Icon:           iconBytes,
		IconIsTemplate: runtime.GOOS == "darwin",
		ToolTip:        "WeSpeak · 未连接",
	})
	if err != nil {
		return nil, err
	}
	tc.tray = tray
	tc.lastState = trayOffline

	if runtime.GOOS == "linux" {
		tc.tray.SetMenu(tc.buildMenu())
	} else {
		tc.tray.OnClick(func() {
			if tc.toggleWin != nil {
				tc.toggleWin()
			}
		})
		tc.tray.OnRightClick(func() {
			tc.tray.SetMenu(tc.buildMenu())
			tc.tray.PopUpMenu()
		})
		tc.tray.SetMenu(tc.buildMenu())
	}
	return tc, nil
}

// Sync refreshes tray icon color, tooltip, and menu entries to reflect current AppStore state.
func (tc *TrayController) Sync() {
	if tc == nil || tc.tray == nil {
		return
	}
	state, tip := tc.currentStateAndTip()
	if state != tc.lastState {
		tc.lastState = state
		_ = tc.tray.SetIcon(tc.iconFor(state), runtime.GOOS == "darwin")
	}
	tc.tray.SetToolTip(tip)
	tc.tray.SetMenu(tc.buildMenu())
}

// Destroy removes the system tray icon during graceful shutdown.
func (tc *TrayController) Destroy() {
	if tc != nil && tc.tray != nil {
		tc.tray.Destroy()
		tc.tray = nil
	}
}

func (tc *TrayController) currentStateAndTip() (trayVisualState, string) {
	st := tc.store
	if !st.IsConnected() {
		if st.IsReconnecting() {
			return trayAway, "WeSpeak · 正在重连…"
		}
		return trayOffline, "WeSpeak · 未连接"
	}
	me, hasMe := st.OwnClient()
	srvName := st.Session().Server.Name
	if srvName == "" {
		srvName = "已连接"
	}
	switch {
	case st.Voice.OutputMuted || me.OutputMuted:
		return trayDeafened, "WeSpeak · " + srvName + "（已全静音）"
	case st.Voice.InputMuted || me.InputMuted:
		return trayMuted, "WeSpeak · " + srvName + "（已闭麦）"
	case me.IsAway:
		return trayAway, "WeSpeak · " + srvName + "（离开）"
	case me.IsTalking || (!hasMe && st.Voice.Talking):
		return trayTalking, "WeSpeak · " + srvName + "（正在说话）"
	default:
		return trayOnline, "WeSpeak · " + srvName
	}
}

func (tc *TrayController) buildMenu() *mygo.Menu {
	st := tc.store
	connected := st.IsConnected()
	me, _ := st.OwnClient()

	items := []*mygo.MenuItem{
		{
			Label: "显示 / 隐藏主窗口",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				if tc.toggleWin != nil {
					tc.toggleWin()
				}
			},
		},
		mygo.Separator(),
		{
			Label:    "麦克风闭麦",
			Type:     mygo.MenuItemCheckbox,
			Checked:  st.Voice.InputMuted || me.InputMuted,
			Disabled: !connected,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				st.DispatchUI(func() { st.ToggleInputMute() })
			},
		},
		{
			Label:    "耳机全静音",
			Type:     mygo.MenuItemCheckbox,
			Checked:  st.Voice.OutputMuted || me.OutputMuted,
			Disabled: !connected,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				st.DispatchUI(func() { st.ToggleOutputMute() })
			},
		},
		{
			Label:    "离开状态",
			Type:     mygo.MenuItemCheckbox,
			Checked:  me.IsAway,
			Disabled: !connected,
			Click: func(*mygo.MenuItem, *mygo.Window) {
				st.DispatchUI(func() { st.ToggleAway() })
			},
		},
	}

	// Phone Bluetooth audio quick controls
	if st.BluetoothAudio.Supported {
		bt := st.BluetoothAudio
		devName := bt.ActiveDisplayName()
		items = append(items, mygo.Separator())
		switch {
		case bt.State == store.BTAudioStateConnected || bt.State == store.BTAudioStateConnecting:
			lbl := "断开手机音频"
			if devName != "" {
				lbl = "断开手机音频（" + devName + "）"
			}
			items = append(items, &mygo.MenuItem{
				Label:    lbl,
				Disabled: bt.Busy,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					st.DispatchUI(func() { st.DisconnectBluetoothAudio() })
				},
			})
			if bt.State == store.BTAudioStateConnected && bt.SupportsRouteWake {
				items = append(items, &mygo.MenuItem{
					Label:    "修复手机无声",
					Disabled: bt.WakeRouteRunning || bt.Busy,
					Click: func(*mygo.MenuItem, *mygo.Window) {
						st.DispatchUI(func() { st.WakeBluetoothAudioRoute() })
					},
				})
			}
		case bt.TargetDeviceID() != "":
			lbl := "连接手机音频"
			if devName != "" {
				lbl = "连接手机音频（" + devName + "）"
			}
			items = append(items, &mygo.MenuItem{
				Label:    lbl,
				Disabled: bt.Busy,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					st.DispatchUI(func() { st.ToggleBluetoothAudio() })
				},
			})
		default:
			items = append(items, &mygo.MenuItem{
				Label: "手机蓝牙音频（前往设置）",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if tc.showWin != nil {
						tc.showWin()
					}
					st.DispatchUI(func() { st.Navigate(store.PageAudio) })
				},
			})
		}
	}

	// Favorite bookmarks submenu
	if len(st.Bookmarks) > 0 {
		sub := make([]*mygo.MenuItem, 0, min(8, len(st.Bookmarks)))
		for i, bm := range st.Bookmarks {
			if i >= 8 {
				break
			}
			bmID := bm.ID
			sub = append(sub, &mygo.MenuItem{
				Label: bm.Name,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					if tc.showWin != nil {
						tc.showWin()
					}
					st.DispatchUI(func() { st.ConnectBookmark(bmID) })
				},
			})
		}
		items = append(items, mygo.Separator(), &mygo.MenuItem{
			Label:   "常用书签",
			Submenu: sub,
		})
	}

	if connected || st.IsReconnecting() {
		items = append(items, mygo.Separator(), &mygo.MenuItem{
			Label: "断开连接",
			Click: func(*mygo.MenuItem, *mygo.Window) {
				st.DispatchUI(func() { st.Disconnect() })
			},
		})
	}

	items = append(items, mygo.Separator(), &mygo.MenuItem{
		Label: "退出应用",
		Click: func(*mygo.MenuItem, *mygo.Window) {
			if tc.quitApp != nil {
				tc.quitApp()
			}
		},
	})
	return mygo.NewMenu(items)
}

func (tc *TrayController) iconFor(state trayVisualState) []byte {
	if cached, ok := tc.iconCache[state]; ok {
		return cached
	}
	img := renderTrayPNG(state)
	tc.iconCache[state] = img
	return img
}

func renderTrayPNG(state trayVisualState) []byte {
	const sz = 32
	img := image.NewNRGBA(image.Rect(0, 0, sz, sz))

	bg := color.NRGBA{R: 59, G: 130, B: 246, A: 255} // Calm Studio cobalt blue
	dot := color.NRGBA{R: 16, G: 185, B: 129, A: 255}
	showDot := true
	switch state {
	case trayOffline:
		bg = color.NRGBA{R: 71, G: 85, B: 105, A: 255}
		showDot = false
	case trayTalking:
		bg = color.NRGBA{R: 16, G: 185, B: 129, A: 255}
		dot = color.NRGBA{R: 167, G: 243, B: 208, A: 255}
	case trayMuted, trayDeafened:
		dot = color.NRGBA{R: 239, G: 68, B: 68, A: 255}
	case trayAway:
		dot = color.NRGBA{R: 234, G: 179, B: 8, A: 255}
	}
	if runtime.GOOS == "darwin" {
		bg = color.NRGBA{R: 0, G: 0, B: 0, A: 255}
		showDot = false
	}

	// Rounded badge background
	for y := 2; y < sz-2; y++ {
		for x := 2; x < sz-2; x++ {
			if insideRoundedRect(x, y, 2, 2, sz-3, sz-3, 7) {
				img.SetNRGBA(x, y, bg)
			}
		}
	}

	// Crisp white 3-bar soundwave glyph
	white := color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	if runtime.GOOS == "darwin" {
		white = color.NRGBA{R: 0, G: 0, B: 0, A: 0} // cut out on macOS template
	}
	drawBar := func(cx, y0, y1 int) {
		for y := y0; y <= y1; y++ {
			for x := cx - 1; x <= cx+1; x++ {
				img.SetNRGBA(x, y, white)
			}
		}
	}
	drawBar(10, 11, 20)
	drawBar(16, 7, 24)
	drawBar(22, 11, 20)

	// Status badge dot at bottom-right
	if showDot {
		cx, cy := 25, 25
		for y := cy - 5; y <= cy+5; y++ {
			for x := cx - 5; x <= cx+5; x++ {
				d2 := (x-cx)*(x-cx) + (y-cy)*(y-cy)
				if d2 <= 16 {
					img.SetNRGBA(x, y, dot)
				} else if d2 <= 25 {
					img.SetNRGBA(x, y, color.NRGBA{R: 14, G: 17, B: 23, A: 255})
				}
			}
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func insideRoundedRect(x, y, x0, y0, x1, y1, r int) bool {
	if x >= x0+r && x <= x1-r {
		return y >= y0 && y <= y1
	}
	if y >= y0+r && y <= y1-r {
		return x >= x0 && x <= x1
	}
	cx := x0 + r
	if x > x1-r {
		cx = x1 - r
	}
	cy := y0 + r
	if y > y1-r {
		cy = y1 - r
	}
	dx, dy := x-cx, y-cy
	return dx*dx+dy*dy <= r*r
}
