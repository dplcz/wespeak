package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ts3client/cmd/ts3gui/internal/desktop"
	"ts3client/cmd/ts3gui/internal/sounds"
	"ts3client/cmd/ts3gui/internal/store"
	"ts3client/cmd/ts3gui/internal/theme"
	"ts3client/cmd/ts3gui/internal/views"
	"ts3client/service"
)

func main() {
	// Tune GC headroom for a low-memory desktop client while still honoring explicit env overrides.
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(35)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(24 << 20)
	}

	configDir := flag.String("config-dir", "", "optional local configuration directory override")
	pprofAddr := flag.String("pprof", "", "optional pprof HTTP listen address, e.g. 127.0.0.1:6060")
	memLogInterval := flag.Duration("mem-log", 0, "optional periodic Go MemStats log interval, e.g. 5s")
	flag.Parse()

	if *pprofAddr != "" {
		addr := *pprofAddr
		go func() {
			log.Printf("ts3gui: pprof listening on http://%s/debug/pprof/", addr)
			if err := http.ListenAndServe(addr, nil); err != nil {
				log.Printf("ts3gui: pprof server stopped: %v", err)
			}
		}()
	}

	var stopMemLog chan struct{}
	if *memLogInterval > 0 {
		stopMemLog = make(chan struct{})
		interval := *memLogInterval
		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			logMemStats("startup")
			for {
				select {
				case <-stopMemLog:
					return
				case <-ticker.C:
					logMemStats("tick")
				}
			}
		}()
	}

	svcApp, err := service.NewApp(service.AppOptions{
		ConfigDir: *configDir,
	})
	if err != nil {
		log.Fatalf("ts3gui: failed to initialize service app: %v", err)
	}

	st := store.NewAppStore(svcApp)
	st.Bootstrap()

	bridge := store.NewEventBridge(st)

	var (
		win         *mygo.Window
		tray        *desktop.TrayController
		shortcuts   *desktop.ShortcutController
		quitting    bool
		closingFlow bool
		readyToExit bool
		closeOnce   sync.Once
	)

	saveWindowSize := func() {
		if win != nil && !win.IsDestroyed() {
			w, h := win.Size()
			if w >= 860 && h >= 600 {
				st.Prefs.WindowWidth = w
				st.Prefs.WindowHeight = h
			}
		}
	}

	cleanup := func() {
		closeOnce.Do(func() {
			if stopMemLog != nil {
				close(stopMemLog)
			}
			// Detach UI/tray/hotkey callbacks first so teardown never posts late frames.
			st.Dispatch = nil
			st.OnTrayDirty = nil
			st.OnHotkeysDirty = nil
			st.OnThemeDirty = nil
			saveWindowSize()
			st.Shutdown()
			bridge.Stop()
			if shortcuts != nil {
				shortcuts.Close()
			}
			if tray != nil {
				tray.Destroy()
			}
			_ = svcApp.Close()
		})
	}

	shouldPlayDisconnectOnQuit := func() bool {
		return (st.IsSessionActive() || st.Session().Connecting) &&
			st.Prefs.EnableSoundEffects && st.Prefs.SoundEffectsVolume > 0
	}

	showWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		st.SetWindowVisible(true)
		if win.IsMinimized() {
			win.Restore()
		}
		win.Show()
		win.Focus()
	}

	hideWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		st.SetWindowVisible(false)
		win.Hide()
		time.AfterFunc(1*time.Second, func() {
			if !st.IsWindowVisible() {
				desktop.TrimMemoryOnHide()
			}
		})
	}

	toggleWindow := func() {
		if win == nil || win.IsDestroyed() {
			return
		}
		if win.IsVisible() && !win.IsMinimized() {
			hideWindow()
		} else {
			showWindow()
		}
	}

	// beginGracefulQuit runs the ordered user-initiated shutdown:
	// 1) Disconnect cleanly from TS3 server (awaiting UDP ACK)
	// 2) Play disconnected.wav to completion
	// 3) Tear down resources and close the window / exit process.
	beginGracefulQuit := func() {
		if readyToExit {
			mygo.App.Quit()
			return
		}
		if closingFlow {
			return
		}
		if !shouldPlayDisconnectOnQuit() {
			quitting = true
			readyToExit = true
			cleanup()
			mygo.App.Quit()
			return
		}

		quitting = true
		closingFlow = true
		saveWindowSize()
		st.Session().StatusBanner = "正在断开连接…"
		if win != nil && !win.IsDestroyed() {
			win.Invalidate()
		}
		vol := st.Prefs.SoundEffectsVolume

		go func() {
			// Stop bridge & polling first so Disconnect does not trigger a duplicate sound cue.
			st.Shutdown()
			bridge.Stop()

			// Step 1: Disconnect from TS3 server first.
			discCtx, discCancel := context.WithTimeout(context.Background(), 3*time.Second)
			_, _ = svcApp.Connection.Disconnect(discCtx, service.DisconnectReq{Reason: "app shutdown"})
			discCancel()

			// Step 2: Play disconnect sound cue and wait for it to finish playing out.
			if wav := sounds.Bytes(sounds.CueDisconnected); len(wav) > 0 {
				playCtx, playCancel := context.WithTimeout(context.Background(), 4*time.Second)
				_, _ = svcApp.AudioDevice.PlaySound(playCtx, service.PlaySoundReq{
					WAVData:          wav,
					Volume:           vol,
					IgnoreOutputMute: true,
					Wait:             true,
				})
				playCancel()
			}

			// Step 3: Release remaining resources and close the window & app on the main thread.
			mygo.RunOnMain(func() {
				readyToExit = true
				cleanup()
				if win != nil && !win.IsDestroyed() {
					win.Destroy()
				}
				mygo.App.Quit()
			})
		}()
	}

	quitApp := func() {
		beginGracefulQuit()
	}

	applyThemeSource := func(mode theme.Mode) {
		var src mygo.ThemeSource
		switch mode {
		case theme.ModeDark:
			src = mygo.ThemeDark
		case theme.ModeLight:
			src = mygo.ThemeLight
		default:
			src = mygo.ThemeSystem
		}
		mygo.Theme.SetSource(src)
		if win != nil && !win.IsDestroyed() {
			win.SetWindowButtonsTheme(src)
		}
	}

	mygo.App.SetName("TS3 语音")
	mygo.App.OnBeforeQuit(func(e *mygo.QuitEvent) {
		if e.SessionEnding {
			quitting = true
			readyToExit = true
			cleanup()
			return
		}
		if !readyToExit && shouldPlayDisconnectOnQuit() {
			e.PreventDefault()
			beginGracefulQuit()
			return
		}
		quitting = true
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		cleanup()
	})
	mygo.App.OnWindowAllClosed(func() {
		if readyToExit || quitting || !st.Prefs.MinimizeToTray {
			quitting = true
			readyToExit = true
			cleanup()
			mygo.App.Quit()
		}
	})

	mygo.App.WhenReady(func() {
		st.SystemDark = mygo.Theme.IsDark()
		applyThemeSource(st.Prefs.ThemeMode)

		win = mygo.NewWindow(mygo.WindowOptions{
			Title:          "TS3 语音",
			Width:          st.Prefs.WindowWidth,
			Height:         st.Prefs.WindowHeight,
			MinWidth:       860,
			MinHeight:      600,
			TitleBarStyle:  mygo.TitleBarHidden,
			TitleBarHeight: 40,
			Content: ui.View(func(c *ui.Context) {
				views.AppView(c, st)
			}),
		})
		_ = win.SetIcon(desktop.AppIconPNG())
		applyThemeSource(st.Prefs.ThemeMode)

		st.Dispatch = func(fn func()) {
			if win == nil || win.IsDestroyed() {
				return
			}
			win.Update(fn)
		}
		st.OnThemeDirty = func(mode theme.Mode) {
			mygo.RunOnMain(func() { applyThemeSource(mode) })
		}
		st.NotifyDesktop = func(title, body string) {
			if !mygo.NotificationsSupported() {
				return
			}
			_ = mygo.NewNotification(mygo.NotificationOptions{
				Title: title,
				Body:  body,
			}).Show()
		}
		st.OpenFileDialog = func(title string, exts []string) (string, error) {
			paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent: win,
				Title:  title,
				Filters: []mygo.FileFilter{
					{Name: "身份文件", Extensions: exts},
				},
			})
			if err != nil || len(paths) == 0 {
				return "", err
			}
			return paths[0], nil
		}
		st.SaveFileDialog = func(title, defaultName string, exts []string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{
				Parent:      win,
				Title:       title,
				DefaultPath: defaultName,
				Filters: []mygo.FileFilter{
					{Name: "身份文件", Extensions: exts},
				},
			})
		}
		st.OpenFolder = func(path string) {
			_ = mygo.Shell.OpenPath(path)
		}

		win.OnClose(func(e *mygo.CloseEvent) {
			if readyToExit {
				return
			}
			if !quitting && st.Prefs.MinimizeToTray {
				e.PreventDefault()
				hideWindow()
				return
			}
			if closingFlow {
				e.PreventDefault()
				return
			}
			if shouldPlayDisconnectOnQuit() {
				e.PreventDefault()
				beginGracefulQuit()
				return
			}
			quitting = true
			readyToExit = true
			cleanup()
		})
		win.OnClosed(func() {
			if readyToExit || quitting || !st.Prefs.MinimizeToTray {
				quitting = true
				readyToExit = true
				cleanup()
				mygo.App.Quit()
			}
		})

		mygo.Theme.OnUpdated(func() {
			dark := mygo.Theme.IsDark()
			st.DispatchUI(func() {
				st.SystemDark = dark
			})
		})

		// Initialize system tray
		if t, terr := desktop.NewTrayController(st, showWindow, toggleWindow, quitApp); terr == nil {
			tray = t
			st.OnTrayDirty = func() {
				mygo.RunOnMain(func() {
					if tray != nil {
						tray.Sync()
					}
				})
			}
			tray.Sync()
		}

		// Initialize global toggle shortcuts + zero-CGO hold-key monitor
		shortcuts = desktop.NewShortcutController(st, toggleWindow)
		st.OnHotkeysDirty = func() {
			mygo.RunOnMain(func() {
				if shortcuts != nil {
					shortcuts.Sync()
				}
			})
		}
		shortcuts.Sync()

		// Start service event bridge
		bridge.Start()
	})

	if err := mygo.App.Run(); err != nil {
		cleanup()
		log.Fatalf("ts3gui: app exited with error: %v", err)
	}
	cleanup()
}

func logMemStats(tag string) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	goCommittedMB := float64(ms.Sys-ms.HeapReleased) / (1024 * 1024)
	log.Printf("[mem:%s] HeapAlloc=%.1fMB HeapInuse=%.1fMB HeapIdle=%.1fMB HeapReleased=%.1fMB GoCommitted=%.1fMB Sys=%.1fMB Goroutines=%d NumGC=%d",
		tag,
		float64(ms.HeapAlloc)/(1024*1024),
		float64(ms.HeapInuse)/(1024*1024),
		float64(ms.HeapIdle)/(1024*1024),
		float64(ms.HeapReleased)/(1024*1024),
		goCommittedMB,
		float64(ms.Sys)/(1024*1024),
		runtime.NumGoroutine(),
		ms.NumGC,
	)
}
