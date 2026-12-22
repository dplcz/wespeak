package audio

import (
	"go/build"
	"testing"
)

// The Android driver needs the conversion code, but desktop releases must
// only see it when the explicit offline test tag is requested.
func TestAAudioBuildConstraints(t *testing.T) {
	for _, tt := range []struct {
		os, arch string
		cgo      bool
		offline  bool
		want     bool
	}{
		{"windows", "amd64", false, false, false},
		{"darwin", "arm64", false, false, false},
		{"linux", "amd64", true, false, false},
		{"android", "arm64", false, false, false},
		{"android", "arm64", true, false, true},
		{"linux", "amd64", false, true, true},
	} {
		ctx := build.Default
		ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = tt.os, tt.arch, tt.cgo
		ctx.BuildTags = nil
		if tt.offline {
			ctx.BuildTags = []string{"aaudio_test"}
		}
		for _, file := range []string{"aaudio_conv.go", "aaudio_conv_test.go"} {
			got, err := ctx.MatchFile(".", file)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("%s/%s cgo=%t tags=%v: %s matched=%t, want %t",
					tt.os, tt.arch, tt.cgo, ctx.BuildTags, file, got, tt.want)
			}
		}
	}
}
