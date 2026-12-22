package views

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

func TestIdentityQRRequiresConsentAndHides(t *testing.T) {
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageIdentities
	desktop := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 1024, 680)
	desktop.Frame()
	click := func(label string) {
		t.Helper()
		if err := desktop.Click(label); err != nil {
			t.Fatalf("cannot click %q: %v", label, err)
		}
		desktop.Frame()
	}
	show := func() {
		t.Helper()
		click("身份二维码")
		if st.IdentityQR == nil || st.IdentityQR.Bitmap != nil || !desktop.HasText("确认展示") {
			t.Fatal("must show risk warning before producing any private bitmap")
		}
		click("确认展示")
		if st.IdentityQR == nil || st.IdentityQR.Bitmap == nil || !desktop.HasText("隐藏二维码") {
			t.Fatal("expected a QR bitmap after confirmation")
		}
	}
	show()
	click("隐藏二维码")
	if st.IdentityQR != nil {
		t.Fatal("close did not release QR")
	}
	show()
	desktop.Advance(61 * time.Second)
	if st.IdentityQR != nil {
		t.Fatal("expired QR still displayed")
	}
	show()
	desktop.SetWindowActive(false)
	desktop.Frame()
	if st.IdentityQR != nil {
		t.Fatal("expected QR to disappear when focus is lost")
	}
}

func TestIdentityQRIgnoresLateResult(t *testing.T) {
	source := newMobileTestStore(t, false)
	account := source.Identities[0]
	results := make(chan func(), 1)
	st := &store.AppStore{
		App:        source.App,
		IdentityQR: &store.IdentityQRState{Open: true, Account: account},
		Dispatch:   func(fn func()) { results <- fn },
	}
	st.RevealIdentityQR()
	// The old modal was closed and the same identity opened again.
	st.IdentityQR = &store.IdentityQRState{Open: true, Account: account}
	select {
	case apply := <-results:
		apply()
	case <-time.After(5 * time.Second):
		t.Fatal("QR generation did not return")
	}
	if st.IdentityQR == nil || st.IdentityQR.Bitmap != nil {
		t.Fatal("a late result must not bypass a new warning")
	}
}

func TestIdentityQRScannerFailure(t *testing.T) {
	for _, failure := range []struct {
		err  error
		want string
	}{
		{os.ErrPermission, "相机权限"},
		{context.DeadlineExceeded, "扫码超时"},
		{errors.New("private-unrelated-content"), "无法打开相机"},
	} {
		st := &store.AppStore{ScanIdentityQR: func(context.Context) (string, error) {
			return "", failure.err
		}}
		st.StartIdentityScan()
		if st.IdentityQR != nil || len(st.PendingToasts) != 1 || !strings.Contains(st.PendingToasts[0].Title, failure.want) ||
			strings.Contains(st.PendingToasts[0].Title, "private-unrelated-content") {
			t.Fatal("scanner error should show only a safe explanation")
		}
	}
}

func testIdentityQR(t *testing.T) (service.IdentityDTO, string) {
	t.Helper()
	desktop := newMobileTestStore(t, false)
	id := desktop.Identities[0]
	exp, err := desktop.App.Identity.ExportINI(context.Background(), service.ExportIdentityINIReq{IDOrName: id.ID})
	if err != nil {
		t.Fatal(err)
	}
	code, err := service.EncodeIdentityQR(exp.Content)
	if err != nil {
		t.Fatal(err)
	}
	return id, code
}

func TestIdentityQRScanLifecycle(t *testing.T) {
	id, code := testIdentityQR(t)
	dest := newMobileTestStore(t, false)
	results := make(chan func(), 1)
	applyResult := func() {
		t.Helper()
		select {
		case fn := <-results:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("no QR task result")
		}
	}
	st := &store.AppStore{
		App:            dest.App,
		ActivePage:     store.PageIdentities,
		WindowVisible:  true,
		Dispatch:       func(fn func()) { results <- fn },
		ScanIdentityQR: func(context.Context) (string, error) { return code, nil },
	}
	st.StartIdentityScan()
	st.SetWindowVisible(false) // Android opened the scanner.
	st.SetWindowVisible(true)
	applyResult()
	if st.IdentityQR == nil || st.IdentityQR.Preview == nil {
		t.Fatal("opening the native camera must not cancel the scan")
	}
	st.SetWindowVisible(false)
	if st.IdentityQR != nil {
		t.Fatal("suspend retained a preview")
	}
	st.SetWindowVisible(true)
	st.StartIdentityScan()
	applyResult()
	st.ConfirmIdentityImport()
	st.SetWindowVisible(false)
	st.Navigate(store.PageWorkspace)
	if st.IdentityQR == nil || !st.IdentityQR.Busy || st.IdentityQR.Preview != nil {
		t.Fatal("suspending or leaving a page must preserve a confirmed write")
	}
	applyResult()
	if st.IdentityQR != nil || len(st.Identities) != 1 || st.Identities[0].UID != id.UID {
		t.Fatal("confirmed write was lost")
	}
	st.SetWindowVisible(true)
	st.ActivePage = store.PageIdentities
	st.StartIdentityScan()
	st.IdentityQR = nil // UI cleanup while awaiting a native result.
	st.Dispatch = nil
	applyResult()
	if st.IdentityQR != nil {
		t.Fatal("late native result restored a preview after shutdown")
	}
}

func TestIdentityQRScanCancelAndConfirm(t *testing.T) {
	id, code := testIdentityQR(t)
	st := newMobileTestStore(t, false)
	st.ActivePage = store.PageIdentities
	var scanned string
	st.ScanIdentityQR = func(context.Context) (string, error) { return scanned, nil }
	phone := ui.NewTester(func(c *ui.Context) { AppView(c, st) }, 360, 680)
	phone.Frame()
	click := func(label string) {
		t.Helper()
		if err := phone.Click(label); err != nil {
			t.Fatalf("cannot click %q: %v", label, err)
		}
		phone.Frame()
	}
	click("扫码导入身份")
	if st.IdentityQR != nil || len(st.Identities) != 1 {
		t.Fatal("canceled scanner should not create a preview or an identity")
	}
	scanned = "private-unrelated-content"
	click("扫码导入身份")
	if st.IdentityQR != nil || strings.Contains(strings.Join(phone.Texts(), ""), scanned) {
		t.Fatal("invalid scanner data must not reach the UI")
	}
	scanned = code
	click("扫码导入身份")
	if !phone.HasText(id.UID) || !phone.HasText("确认导入") || len(st.Identities) != 1 {
		t.Fatal("must preview the actual UID before import")
	}
	if !handlePhoneBack(st) || st.IdentityQR != nil || st.ActivePage != store.PageIdentities {
		t.Fatal("Back should dismiss only the QR preview")
	}
	phone.Frame()
	click("扫码导入身份")
	phone.Advance(61 * time.Second)
	if st.IdentityQR != nil || len(st.Identities) != 1 {
		t.Fatal("timed-out preview should release the pending identity")
	}
	click("扫码导入身份")
	click("确认导入")
	if st.IdentityQR != nil || len(st.Identities) != 2 || st.Identities[1].UID != id.UID {
		t.Fatal("expected exactly one imported identity matching the source")
	}
	click("扫码导入身份")
	click("确认导入")
	if len(st.Identities) != 2 || st.IdentityQR != nil {
		t.Fatal("scanning an imported identity again must not duplicate it")
	}
}
