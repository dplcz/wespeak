package service

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"strings"

	"golang.org/x/image/draw"

	"ts3client/client"
	"ts3client/protocol"
)

const (
	// MaxAvatarSourceBytes limits local photos before decoding or sending them to a service.
	MaxAvatarSourceBytes = 8 << 20
	avatarSide           = 128
)

type GetAvatarReq struct {
	SessionID string `json:"sessionId"`
	ClientID  uint16 `json:"clientId"`
	UID       string `json:"uid"`
	Hash      string `json:"hash"`
}

type UploadAvatarReq struct {
	SessionID string `json:"sessionId"`
	UID       string `json:"uid"`
	PNG       []byte `json:"png"`
}

type AvatarDTO struct {
	Hash string `json:"hash"` // TS3 hash of the original file, before thumbnail generation.
	PNG  []byte `json:"png"`
}

// PrepareAvatar produces the exact static preview sent to TS3, removing photo metadata.
func PrepareAvatar(data []byte) ([]byte, error) {
	return resizeAvatar(data, 16<<20)
}

func resizeAvatar(data []byte, maxPixels int) ([]byte, error) {
	if len(data) == 0 || len(data) > MaxAvatarSourceBytes {
		return nil, invalidArg("请选择不超过 8 MB 的图片")
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "png" && format != "jpeg" && format != "gif") {
		return nil, invalidArg("请选择 PNG、JPEG 或 GIF 图片")
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 8192 || cfg.Height > 8192 || cfg.Width*cfg.Height > maxPixels {
		return nil, invalidArg("图片尺寸过大，请缩小后再试")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, invalidArg("无法读取图片内容")
	}
	b := img.Bounds()
	side := min(b.Dx(), b.Dy())
	start := b.Min.Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	dst := image.NewNRGBA(image.Rect(0, 0, avatarSide, avatarSide))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, image.Rectangle{Min: start, Max: start.Add(image.Pt(side, side))}, draw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, mapError(err)
	}
	return out.Bytes(), nil
}

// GetAvatar binds a download to the currently visible member and advertised file revision.
// The MD5 value is TS3's cache identifier, never an authentication credential.
func (s *ConnectionService) GetAvatar(ctx context.Context, req GetAvatarReq) (AvatarDTO, error) {
	if req.SessionID == "" || req.UID == "" || req.ClientID == 0 || len(req.Hash) != md5.Size*2 {
		return AvatarDTO{}, invalidArg("missing avatar identity")
	}
	if _, err := hex.DecodeString(req.Hash); err != nil {
		return AvatarDTO{}, invalidArg("invalid avatar hash")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AvatarDTO{}, err
	}
	member, ok := sess.cli.Book().Client(protocol.ClientId(req.ClientID))
	if !ok || member.Uid == nil || string(*member.Uid) != req.UID || member.AvatarHash != req.Hash {
		return AvatarDTO{}, newError(ErrCodeNotFound, "avatar is no longer current", nil)
	}
	data, err := sess.cli.DownloadAvatar(ctx, req.UID)
	if err != nil {
		return AvatarDTO{}, mapError(err)
	}
	return avatarThumbnail(data, req.Hash)
}

func avatarThumbnail(data []byte, hash string) (AvatarDTO, error) {
	sum := md5.Sum(data)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), hash) {
		return AvatarDTO{}, invalidArg("avatar revision changed")
	}
	// Network images can be highly compressed and arrive concurrently.
	preview, err := resizeAvatar(data, 1<<20)
	if err != nil {
		return AvatarDTO{}, err
	}
	return AvatarDTO{Hash: hash, PNG: preview}, nil
}

// UploadAvatar only accepts a confirmed preview for the active user's own identity.
func (s *ConnectionService) UploadAvatar(ctx context.Context, req UploadAvatarReq) (AvatarDTO, error) {
	if req.SessionID == "" || req.UID == "" || len(req.PNG) > client.MaxAvatarBytes {
		return AvatarDTO{}, invalidArg("invalid avatar upload")
	}
	sess, err := s.app.requireSession(req.SessionID)
	if err != nil {
		return AvatarDTO{}, err
	}
	me, ok := sess.cli.Book().OwnClient()
	if !ok || me.Uid == nil || string(*me.Uid) != req.UID {
		return AvatarDTO{}, newError(ErrCodeSessionMismatch, "avatar identity changed", nil)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(req.PNG))
	if err != nil || cfg.Width != avatarSide || cfg.Height != avatarSide {
		return AvatarDTO{}, invalidArg("invalid avatar preview")
	}
	if _, err := png.Decode(bytes.NewReader(req.PNG)); err != nil {
		return AvatarDTO{}, invalidArg("invalid avatar preview")
	}
	hash, err := sess.cli.UploadAvatar(ctx, req.PNG)
	if err != nil {
		return AvatarDTO{}, mapError(err)
	}
	return AvatarDTO{Hash: hash, PNG: req.PNG}, nil
}
