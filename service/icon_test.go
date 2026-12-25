package service

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"ts3client/book"
	"ts3client/client"
	"ts3client/internal/ts3mock"
	"ts3client/protocol"
)

func encodeTestIconPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 40, G: 180, B: 240, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestToServerSummaryDTOMapsIconID(t *testing.T) {
	srv := book.Server{
		Id:   1,
		Name: "IconSrv",
		Icon: protocol.IconId(123456789),
	}
	dto := toServerSummaryDTO(srv, 4, 2, 0)
	if dto.IconID != 123456789 {
		t.Fatalf("expected IconID=123456789, got %d", dto.IconID)
	}
}

func TestGetIconDownloadResizeAndValidation(t *testing.T) {
	srv := ts3mock.Start(t)
	defer srv.Close()

	const customID uint32 = 2345678901
	const badImgID uint32 = 2345678902
	const hugeDimID uint32 = 2345678903
	const hugeSizeID uint32 = 2345678904

	srv.SetIcon(customID, encodeTestIconPNG(t, 64, 32))
	srv.SetIcon(badImgID, []byte("not-an-image"))
	srv.SetIcon(hugeDimID, encodeTestIconPNG(t, 600, 600))
	srv.SetIcon(hugeSizeID, make([]byte, client.MaxIconBytes+1))

	app, err := NewApp(AppOptions{
		ConfigDir:              t.TempDir(),
		DeviceManager:          ts3mock.NewAudioDeviceManager(),
		AllowCustomLicenseRoot: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()

	autoRec := false
	resp, err := app.Connection.Connect(t.Context(), ConnectReq{
		Address:       srv.Addr(),
		Nickname:      "IconTester",
		AutoReconnect: &autoRec,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	// Valid 64x32 icon downloads and scales down preserving aspect ratio to 32x16.
	got, err := app.Connection.GetIcon(t.Context(), GetIconReq{
		SessionID: resp.SessionID,
		IconID:    customID,
	})
	if err != nil {
		t.Fatalf("GetIcon valid failed: %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(got.PNG))
	if err != nil {
		t.Fatalf("decode returned PNG: %v", err)
	}
	if cfg.Width != 32 || cfg.Height != 16 {
		t.Fatalf("expected resized 32x16 icon, got %dx%d", cfg.Width, cfg.Height)
	}

	// Missing icon returns error.
	if _, err := app.Connection.GetIcon(t.Context(), GetIconReq{SessionID: resp.SessionID, IconID: 9999999}); err == nil {
		t.Fatal("expected error for missing icon")
	}
	// Invalid arguments.
	if _, err := app.Connection.GetIcon(t.Context(), GetIconReq{SessionID: resp.SessionID, IconID: 0}); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("expected invalid argument for iconId=0, got %v", err)
	}
	// Corrupt payload rejected.
	if _, err := app.Connection.GetIcon(t.Context(), GetIconReq{SessionID: resp.SessionID, IconID: badImgID}); err == nil {
		t.Fatal("expected error for non-image icon")
	}
	// Over-dimension icon rejected.
	if _, err := app.Connection.GetIcon(t.Context(), GetIconReq{SessionID: resp.SessionID, IconID: hugeDimID}); err == nil {
		t.Fatal("expected error for oversized dimensions icon")
	}
	// Over-byte-limit icon rejected at transfer layer.
	if _, err := app.Connection.GetIcon(t.Context(), GetIconReq{SessionID: resp.SessionID, IconID: hugeSizeID}); err == nil {
		t.Fatal("expected error for oversized byte payload icon")
	}
}
