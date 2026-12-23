package service

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"

	"golang.org/x/image/draw"

	"ts3client/client"
)

const (
	iconMaxSide   = 32
	iconMaxDim    = 512
	iconMaxPixels = iconMaxDim * iconMaxDim
)

// Bound concurrent icon downloads across callers so a busy server view cannot flood ftinitdownload.
var iconDownloadSem = make(chan struct{}, 4)

// GetIconReq fetches a custom TS3 icon (/icon_<id>) for an active session.
type GetIconReq struct {
	SessionID string `json:"sessionId"`
	IconID    uint32 `json:"iconId"`
}

// IconDTO carries a decoded, bounded PNG thumbnail for a custom TS3 icon.
type IconDTO struct {
	IconID uint32 `json:"iconId"`
	PNG    []byte `json:"png"`
}

// GetIcon downloads, validates, and resizes a custom TS3 icon from channel 0.
func (s *ConnectionService) GetIcon(ctx context.Context, req GetIconReq) (IconDTO, error) {
	if req.SessionID == "" || req.IconID == 0 {
		return IconDTO{}, invalidArg("missing icon identity")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return IconDTO{}, err
	}
	select {
	case iconDownloadSem <- struct{}{}:
		defer func() { <-iconDownloadSem }()
	case <-ctx.Done():
		return IconDTO{}, mapError(ctx.Err())
	}
	data, err := sess.cli.DownloadIcon(ctx, req.IconID)
	if err != nil {
		return IconDTO{}, mapError(err)
	}
	pngBytes, err := sanitizeIcon(data)
	if err != nil {
		return IconDTO{}, err
	}
	return IconDTO{IconID: req.IconID, PNG: pngBytes}, nil
}

func sanitizeIcon(data []byte) ([]byte, error) {
	if len(data) == 0 || len(data) > client.MaxIconBytes {
		return nil, invalidArg("invalid icon size")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		return nil, invalidArg("unsupported icon image format")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > iconMaxDim || cfg.Height > iconMaxDim || cfg.Width*cfg.Height > iconMaxPixels {
		return nil, invalidArg("icon image dimensions exceed limit")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, invalidArg("invalid icon image data")
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > iconMaxSide || h > iconMaxSide {
		if w >= h {
			h = max(1, h*iconMaxSide/w)
			w = iconMaxSide
		} else {
			w = max(1, w*iconMaxSide/h)
			h = iconMaxSide
		}
	}
	dst := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, mapError(err)
	}
	return out.Bytes(), nil
}
