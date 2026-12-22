package main

import (
	"log"
	"os"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/sounds"
	"ts3client/internal/gui/store"
	"ts3client/internal/gui/theme"
	"ts3client/internal/gui/views"
	"ts3client/service"
)

func main() {
	// MyGo's Android host populates HOME/XDG_CONFIG_HOME with Context.filesDir
	// before starting Go, so ResolveGUIConfigDir("") resolves to persistent
	// app-private storage without requiring a custom Kotlin plugin in Phase A1.
	resolvedConfigDir, _, err := store.ResolveGUIConfigDir("")
	if err != nil {
		log.Fatalf("ts3android: failed to resolve config directory: %v", err)
	}

	diag, diagErr := initDiagLogger(resolvedConfigDir)
	if diagErr != nil {
		log.Printf("ts3android: diagnostic file logger disabled: %v", diagErr)
	}

	svcApp, err := service.NewApp(service.AppOptions{
		ConfigDir: resolvedConfigDir,
		LoadSound: sounds.Load,
		Logger:    diag.Logger(),
	})
	if err != nil {
		log.Fatalf("ts3android: failed to initialize service app: %v", err)
	}
	log.Printf("ts3android: startup version=%s configDir=%s", svcApp.Version(), resolvedConfigDir)

	st := store.NewAppStore(svcApp)
	st.Bootstrap()

	bridge := store.NewEventBridge(st)

	var (
		win            *mygo.Window
		closeOnce      sync.Once
		nativeHasCrash atomic.Bool
	)

	cleanup := func() {
		closeOnce.Do(func() {
			log.Printf("ts3android: shutdown starting")
			st.IdentityQR = nil
			st.Dispatch = nil
			st.OnTrayDirty = nil
			st.OnThemeDirty = nil
			st.NotifyDesktop = nil
			st.OpenFileDialog = nil
			st.SaveDataDialog = nil
			st.LogStatus = nil
			st.ExportLogs = nil
			st.ClearLogs = nil
			st.OpenExternalURL = nil
			clearAndroidBridge()
			st.Shutdown()
			bridge.Stop()
			_ = svcApp.Close()
			if diag != nil {
				_ = diag.Close()
			}
		})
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
	}

	mygo.App.SetName("WeSpeak")
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		cleanup()
	})
	mygo.App.OnMemoryWarning(func() {
		debug.FreeOSMemory()
	})
	mygo.Power.OnSuspend(func() {
		st.SetWindowVisible(false)
	})
	mygo.Power.OnResume(func() {
		st.SetWindowVisible(true)
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		st.SetWindowVisible(hasVisibleWindows)
	})

	mygo.App.WhenReady(func() {
		st.SystemDark = mygo.Theme.IsDark()
		applyThemeSource(st.Prefs.ThemeMode)

		win = mygo.NewWindow(mygo.WindowOptions{
			Title: "WeSpeak",
			Content: ui.View(func(c *ui.Context) {
				views.AppView(c, st)
			}),
		})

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
		// Dialog.Open returns a readable temp copy of the picked document on Android,
		// so importing .ini identities works directly. SaveDataDialog writes a temp
		// file and hands it to Dialog.SaveCopy (Android SAF ACTION_CREATE_DOCUMENT).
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
		st.SaveDataDialog = func(_ string, defaultName string, data []byte, _ []string) (string, error) {
			tmp, err := os.CreateTemp("", "wespeak-export-*.ini")
			if err != nil {
				return "", err
			}
			tmpPath := tmp.Name()
			defer os.Remove(tmpPath)
			if _, err := tmp.Write(data); err != nil {
				_ = tmp.Close()
				return "", err
			}
			if err := tmp.Close(); err != nil {
				return "", err
			}
			return mygo.Dialog.SaveCopy(tmpPath, defaultName)
		}
		st.LogStatus = func() string {
			return diag.StatusSummary(nativeHasCrash.Load())
		}
		st.ExportLogs = func() {
			saveFn := st.SaveDataDialog
			if saveFn == nil {
				return
			}
			go func() {
				deviceInfo, extra, hasCrash := fetchNativeDiagnostics()
				nativeHasCrash.Store(hasCrash)
				report := diag.BuildExportReport(svcApp.Version(), deviceInfo, extra)
				name := "wespeak-" + time.Now().Format("20060102-150405") + ".log"
				saved, err := saveFn("导出运行日志", name, report, []string{"log", "txt"})
				if err == nil && saved == "" {
					return
				}
				st.DispatchUI(func() {
					if err != nil {
						log.Printf("ts3android: export logs failed: %v", err)
						st.PushToast(store.ToastNotice{Title: "导出日志失败", Type: "error"})
						return
					}
					st.PushToast(store.ToastNotice{Title: "运行日志已导出", Description: name, Type: "success"})
				})
			}()
		}
		st.ClearLogs = func() {
			go func() {
				err := diag.Clear()
				clearNativeDiagnostics()
				nativeHasCrash.Store(false)
				st.DispatchUI(func() {
					if err != nil {
						log.Printf("ts3android: clear logs failed: %v", err)
						st.PushToast(store.ToastNotice{Title: "清空日志失败", Type: "error"})
						return
					}
					st.PushToast(store.ToastNotice{Title: "日志已清空", Type: "info"})
				})
			}()
		}
		st.OpenExternalURL = func(rawURL string) {
			if rawURL == "" {
				return
			}
			go func() {
				_ = mygo.Shell.OpenExternal(rawURL)
			}()
		}

		mygo.Theme.OnUpdated(func() {
			dark := mygo.Theme.IsDark()
			st.DispatchUI(func() {
				st.SystemDark = dark
			})
		})

		installAndroidBridge(st, svcApp)
		go func() {
			_, _, hasCrash := fetchNativeDiagnostics()
			nativeHasCrash.Store(hasCrash)
			if hasCrash {
				log.Printf("ts3android: WARN previous Kotlin/JVM crash record detected")
			}
		}()
		bridge.Start()
	})

	if err := mygo.App.Run(); err != nil {
		cleanup()
		log.Fatalf("ts3android: app exited with error: %v", err)
	}
	cleanup()
}
