package components

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"ts3client/service"
)

func TestHostBannerFitMapping(t *testing.T) {
	cases := []struct {
		mode uint8
		want ui.Fit
	}{
		{service.HostBannerModeNoAdjust, ui.ScaleDown},
		{service.HostBannerModeAdjustIgnoreAspect, ui.FillBox},
		{service.HostBannerModeAdjustKeepAspect, ui.Contain},
		{99, ui.ScaleDown},
	}
	for _, tc := range cases {
		if got := hostBannerFit(tc.mode); got != tc.want {
			t.Fatalf("hostBannerFit(%d) = %v, want %v", tc.mode, got, tc.want)
		}
	}
}
