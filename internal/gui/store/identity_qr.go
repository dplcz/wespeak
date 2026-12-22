package store

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/skip2/go-qrcode"

	"ts3client/service"
)

// IdentityQRState lives only for the current modal. Its address also identifies
// the request so a late callback cannot reopen a dismissed QR code.
type IdentityQRState struct {
	Open    bool
	Account service.IdentityDTO
	Bitmap  *ui.Bitmap
	Preview *service.ScannedIdentity
	Busy    bool
	HideAt  time.Time
}

// DismissIdentityQR releases a displayed code or preview. Opening the native
// camera temporarily hides the host window. Neither that scan nor a confirmed
// write is a visible dialog, so leave those operations alone.
func (s *AppStore) DismissIdentityQR() bool {
	if s.IdentityQR == nil || !s.IdentityQR.Open {
		return false
	}
	s.IdentityQR = nil
	return true
}

// RevealIdentityQR is called only after the user confirms the private-key
// warning. Export directly to memory, bypassing save dialogs and temporary files.
func (s *AppStore) RevealIdentityQR() {
	m := s.IdentityQR
	if runtime.GOOS == "android" || m == nil || !m.Open || m.Busy || m.Account.ID == "" || m.Bitmap != nil {
		return
	}
	account := m.Account
	m.Busy = true
	s.runQRTask(m, func() func() {
		bitmap := s.identityBitmap(account)
		return func() {
			if bitmap == nil {
				s.IdentityQR = nil
				s.PushToast(ToastNotice{Title: "无法生成身份二维码，请尝试导出 .ini 文件", Type: "error"})
				return
			}
			m.Busy = false
			m.Bitmap = bitmap
		}
	})
}

func (s *AppStore) identityBitmap(account service.IdentityDTO) *ui.Bitmap {
	exp, err := s.App.Identity.ExportINI(context.Background(), service.ExportIdentityINIReq{IDOrName: account.ID})
	if err != nil || exp.Identity.UID != account.UID {
		return nil
	}
	payload, err := service.EncodeIdentityQR(exp.Content)
	if err != nil {
		return nil
	}
	qr, err := qrcode.New(payload, qrcode.Medium)
	if err != nil {
		return nil
	}
	return ui.NewBitmap(qr.Image(-1)).Pixelated()
}

// StartIdentityScan opens the native scanner. Back cancels silently. A valid
// code only prepares a preview; importing it is a separate affirmative action.
func (s *AppStore) StartIdentityScan() {
	scan := s.ScanIdentityQR
	if scan == nil || s.IdentityQR != nil {
		return
	}
	m := &IdentityQRState{Busy: true}
	s.IdentityQR = m
	s.runQRTask(m, func() func() {
		ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
		defer cancel()
		code, err := scan(ctx)
		var preview *service.ScannedIdentity
		var message string
		switch {
		case errors.Is(err, os.ErrPermission):
			message = "未获得相机权限，请在系统设置中允许 WeSpeak 使用相机"
		case errors.Is(err, context.DeadlineExceeded):
			message = "扫码超时，请重试"
		case err != nil:
			if !errors.Is(err, context.Canceled) {
				message = "无法打开相机，可改用 .ini 文件导入"
			}
		case code != "":
			preview, err = service.ParseIdentityQR(code)
			if err != nil {
				message = "无法识别此二维码，请扫描 WeSpeak 的身份二维码"
			}
		}
		return func() {
			if preview == nil || s.ActivePage != PageIdentities {
				s.IdentityQR = nil
				if message != "" {
					s.PushToast(ToastNotice{Title: message, Type: "error"})
				}
				return
			}
			m.Busy = false
			m.Open = true
			m.Preview = preview
		}
	})
}

func (s *AppStore) ConfirmIdentityImport() {
	m := s.IdentityQR
	if m == nil || !m.Open || m.Preview == nil || m.Busy {
		return
	}
	preview := m.Preview
	// Disable rescanning while the confirmed write is in flight.
	pending := &IdentityQRState{Busy: true}
	s.IdentityQR = pending
	s.runQRTask(pending, func() func() {
		id, err := preview.Import(context.Background(), s.App.Identity)
		return func() {
			s.IdentityQR = nil
			if err != nil {
				title := "身份导入失败"
				if service.CodeOf(err) == service.ErrCodeAlreadyExists {
					title = "本机已有这个身份"
				}
				s.PushToast(ToastNotice{Title: title, Type: "error"})
				return
			}
			// Navigating back may already have refreshed the list.
			if !slices.ContainsFunc(s.Identities, func(item service.IdentityDTO) bool { return item.ID == id.ID }) {
				s.Identities = append(s.Identities, id)
			}
			s.SelectIdentity(id.ID)
			s.PushToast(ToastNotice{Title: "身份已导入", Type: "success"})
		}
	})
}

// The scanner waits for a native activity. Keep storage and QR rendering off
// the UI thread too. Headless tests have no window dispatcher.
func (s *AppStore) runQRTask(request *IdentityQRState, work func() func()) {
	dispatch := s.Dispatch
	run := func() {
		deliver := work()
		dispatch(func() {
			// Close, shutdown and replacement invalidate earlier requests.
			if s.IdentityQR == request {
				deliver()
			}
		})
	}
	if dispatch == nil {
		dispatch = func(fn func()) { fn() }
		run()
		return
	}
	go run()
}
