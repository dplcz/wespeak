package store

import (
	"context"
	"net/url"
	"strings"

	"ts3client/internal/gui/theme"
	"ts3client/service"
)

const (
	UpdatePhaseIdle        = ""
	UpdatePhaseChecking    = "checking"
	UpdatePhaseUpToDate    = "uptodate"
	UpdatePhaseAvailable   = "available"
	UpdatePhaseDownloading = "downloading"
	UpdatePhaseVerifying   = "verifying"
	UpdatePhaseReady       = "ready"
	UpdatePhaseInstalling  = "installing"
	UpdatePhaseError       = "error"
)

// UpdateUIState tracks the manual update flow rendered in the Settings view.
type UpdateUIState struct {
	Phase           string
	LatestVersion   string
	IsDevBuild      bool
	PublishedAt     string
	Notes           string
	ReleaseURL      string
	AssetName       string
	AssetSize       int64
	AssetSHA256     string
	CanSelfUpdate   bool
	UsedMirror      bool
	DownloadedBytes int64
	TotalBytes      int64
	Percent         float64
	StagedPath      string
	ErrorMessage    string
}

// SaveUpdateMirrorPrefix validates and persists the optional download mirror prefix.
func (s *AppStore) SaveUpdateMirrorPrefix(raw string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed != "" {
		u, err := url.Parse(trimmed)
		isLocal := u != nil && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
		if err != nil || u.Host == "" || (u.Scheme != "https" && !(u.Scheme == "http" && isLocal)) {
			s.PushToast(ToastNotice{
				Title:       "加速地址格式不正确",
				Description: "请填写完整的安全链接前缀（以 https:// 开头）",
				Type:        "warning",
			})
			return false
		}
	}
	s.UpdateMirrorInput = trimmed
	s.Prefs.UpdateMirrorPrefix = trimmed
	s.SavePrefs()
	if trimmed == "" {
		s.PushToast(ToastNotice{Title: "已清空下载加速地址", Type: "info"})
	} else {
		s.PushToast(ToastNotice{Title: "已保存下载加速地址", Type: "success"})
	}
	return true
}

// ClearUpdateMirrorPrefix removes any configured download mirror prefix.
func (s *AppStore) ClearUpdateMirrorPrefix() {
	s.SaveUpdateMirrorPrefix("")
}

// CheckForUpdate triggers a manual update check via service.App.Update.
func (s *AppStore) CheckForUpdate() {
	if s.Update.Phase == UpdatePhaseChecking ||
		s.Update.Phase == UpdatePhaseDownloading ||
		s.Update.Phase == UpdatePhaseVerifying || s.Update.Phase == UpdatePhaseInstalling {
		return
	}
	mirror := strings.TrimSpace(s.UpdateMirrorInput)
	if mirror != s.Prefs.UpdateMirrorPrefix {
		if !s.SaveUpdateMirrorPrefix(mirror) {
			return
		}
	}

	s.Update = UpdateUIState{
		Phase:      UpdatePhaseChecking,
		ReleaseURL: s.Update.ReleaseURL,
	}

	go func() {
		info, err := s.App.Update.Check(context.Background(), service.CheckUpdateReq{
			MirrorPrefix: mirror,
		})
		s.DispatchUI(func() {
			if err != nil {
				s.Update.Phase = UpdatePhaseError
				s.Update.ErrorMessage = theme.FriendlyError(err)
				return
			}
			s.Update.LatestVersion = info.LatestVersion
			s.Update.IsDevBuild = info.IsDevBuild
			s.Update.PublishedAt = info.PublishedAt
			s.Update.Notes = info.Notes
			s.Update.ReleaseURL = info.ReleaseURL
			s.Update.AssetName = info.AssetName
			s.Update.AssetSize = info.AssetSize
			s.Update.AssetSHA256 = info.AssetSHA256
			s.Update.CanSelfUpdate = info.CanSelfUpdate
			s.Update.UsedMirror = info.UsedMirror
			s.Update.ErrorMessage = ""

			if info.HasUpdate {
				s.Update.Phase = UpdatePhaseAvailable
			} else {
				s.Update.Phase = UpdatePhaseUpToDate
			}
		})
	}()
}

// StartDownloadUpdate downloads and verifies the previously discovered release binary.
func (s *AppStore) StartDownloadUpdate() {
	if s.Update.Phase != UpdatePhaseAvailable && s.Update.Phase != UpdatePhaseError {
		return
	}
	if !s.Update.CanSelfUpdate || s.Update.LatestVersion == "" || s.Update.AssetName == "" || s.Update.AssetSHA256 == "" {
		return
	}

	req := service.DownloadUpdateReq{
		Version:      s.Update.LatestVersion,
		AssetName:    s.Update.AssetName,
		ExpectedHash: s.Update.AssetSHA256,
		ExpectedSize: s.Update.AssetSize,
		MirrorPrefix: s.Prefs.UpdateMirrorPrefix,
	}

	s.Update.Phase = UpdatePhaseDownloading
	s.Update.DownloadedBytes = 0
	s.Update.TotalBytes = req.ExpectedSize
	s.Update.Percent = 0
	s.Update.ErrorMessage = ""

	go func() {
		resp, err := s.App.Update.Download(context.Background(), req)
		s.DispatchUI(func() {
			if err != nil {
				if service.CodeOf(err) == service.ErrCodeCanceled {
					s.Update.Phase = UpdatePhaseAvailable
					s.Update.DownloadedBytes = 0
					s.Update.Percent = 0
					s.PushToast(ToastNotice{Title: "已取消下载更新", Type: "info"})
					return
				}
				s.Update.Phase = UpdatePhaseError
				s.Update.ErrorMessage = theme.FriendlyError(err)
				return
			}
			s.Update.Phase = UpdatePhaseReady
			s.Update.StagedPath = resp.StagedPath
			s.Update.Percent = 100
			s.PushToast(ToastNotice{
				Title:       "新版本已准备就绪",
				Description: "点击“立即重启并更新”即可完成升级",
				Type:        "success",
			})
		})
	}()
}

// CancelUpdateDownload aborts an active download.
func (s *AppStore) CancelUpdateDownload() {
	go func() {
		_, _ = s.App.Update.CancelDownload(context.Background(), service.CancelUpdateReq{})
	}()
}

// ApplyUpdateAndRestart swaps the staged binary into place and relaunches WeSpeak.
// When an active voice session is connected, prompts the user for confirmation first.
func (s *AppStore) ApplyUpdateAndRestart() {
	if s.Update.Phase != UpdatePhaseReady || s.Update.StagedPath == "" {
		return
	}
	if s.LiveSession() != nil {
		ver := s.Update.LatestVersion
		s.DeleteConfirm = DeleteConfirmState{
			Open:    true,
			Title:   "立即重启并更新？",
			Message: "当前正处于语音连接中，更新至 " + ver + " 将短暂断开当前通话并自动重启应用。是否继续？",
			Confirm: "立即重启",
			OnOK: func() {
				s.applyStagedUpdateNow()
			},
		}
		return
	}
	s.applyStagedUpdateNow()
}

func (s *AppStore) applyStagedUpdateNow() {
	staged := s.Update.StagedPath
	if staged == "" || s.Update.Phase != UpdatePhaseReady {
		return
	}
	s.Update.Phase = UpdatePhaseInstalling
	s.Update.StagedPath = ""
	start, dispatch := s.RelaunchAfterUpdate, s.Dispatch
	if dispatch == nil {
		dispatch = func(f func()) { f() }
	}
	// Hashing, unpacking and macOS signature verification must not block rendering.
	go func() {
		_, err := s.App.ApplyUpdateAndRestart(context.Background(), service.ApplyUpdateReq{StagedPath: staged}, start)
		dispatch(func() {
			if err != nil {
				s.Update.Phase = UpdatePhaseError
				s.Update.ErrorMessage = theme.FriendlyError(err)
				s.PushToast(ToastNotice{Title: "应用更新失败", Description: s.Update.ErrorMessage, Type: "error"})
				return
			}
			if start != nil && s.QuitAfterUpdate != nil {
				s.QuitAfterUpdate()
				return
			}
			s.Update.Phase = UpdatePhaseIdle
			s.PushToast(ToastNotice{Title: "更新已安装", Description: "请重新打开 WeSpeak 以使用新版本", Type: "success"})
		})
	}()
}

// OpenUpdateReleasePage opens the latest release page in the system browser.
func (s *AppStore) OpenUpdateReleasePage() {
	if s.OpenExternalURL == nil {
		return
	}
	target := strings.TrimSpace(s.Update.ReleaseURL)
	if target == "" {
		target = "https://github.com/dplcz/wespeak/releases"
	}
	s.OpenExternalURL(target)
}
