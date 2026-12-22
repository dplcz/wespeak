package service

import (
	"bytes"
	"crypto/md5"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"
)

func TestAvatarThumbnailCropsAndChecksRevision(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 12, 4))
	for y := range 4 {
		for x := range 12 {
			c := color.RGBA{R: 250, A: 255}
			if x >= 4 && x < 8 {
				c = color.RGBA{G: 250, A: 255}
			}
			src.Set(x, y, c)
		}
	}
	for _, format := range []string{"png", "jpeg", "gif"} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			var err error
			switch format {
			case "png":
				err = png.Encode(&buf, src)
			case "jpeg":
				err = jpeg.Encode(&buf, src, nil)
			case "gif":
				err = gif.Encode(&buf, src, nil)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Photo metadata and any trailing bytes must not be uploaded.
			buf.WriteString("PRIVATE_METADATA")
			hash := fmt.Sprintf("%x", md5.Sum(buf.Bytes()))
			thumb, err := avatarThumbnail(buf.Bytes(), hash)
			if err != nil || thumb.Hash != hash || bytes.Contains(thumb.PNG, []byte("PRIVATE_METADATA")) {
				t.Fatalf("thumbnail or metadata: %v", err)
			}
			got, err := png.Decode(bytes.NewReader(thumb.PNG))
			if err != nil || got.Bounds() != image.Rect(0, 0, 128, 128) {
				t.Fatalf("invalid thumbnail: %v", err)
			}
			r, g, _, _ := got.At(8, 8).RGBA()
			if g <= r {
				t.Fatal("thumbnail should contain only the green center")
			}
			if _, err := avatarThumbnail(buf.Bytes(), "00000000000000000000000000000000"); CodeOf(err) != ErrCodeInvalidArgument {
				t.Fatalf("accepted wrong revision: %v", err)
			}
		})
	}
}

func TestAvatarRejectsInvalidAndOversizedImages(t *testing.T) {
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewGray(image.Rect(0, 0, 1025, 1024))); err != nil {
		t.Fatal(err)
	}
	if _, err := PrepareAvatar(photo.Bytes()); err != nil {
		t.Fatalf("local photo: %v", err)
	}
	if _, err := avatarThumbnail(photo.Bytes(), fmt.Sprintf("%x", md5.Sum(photo.Bytes()))); CodeOf(err) != ErrCodeInvalidArgument {
		t.Fatalf("oversized remote photo: %v", err)
	}
	// A compressed 8193x1 image tests the dimension limit separately from file size.
	var wide bytes.Buffer
	if err := png.Encode(&wide, image.NewGray(image.Rect(0, 0, 8193, 1))); err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{nil, []byte("not an image"), make([]byte, MaxAvatarSourceBytes+1), wide.Bytes(), wide.Bytes()[:35]} {
		if _, err := PrepareAvatar(data); CodeOf(err) != ErrCodeInvalidArgument {
			t.Fatalf("invalid input of %d bytes: %v", len(data), err)
		}
	}
}
