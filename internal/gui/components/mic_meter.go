package components

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ts3client/internal/gui/store"
	"ts3client/service"
)

// MicMeter renders the GPU-drawn 20Hz live microphone level bar with intuitive visual markers
// for background sound level, trigger threshold, live speech energy, and peak indicator.
func MicMeter(st *store.AppStore) {
	p := st.PaletteTokens()
	lvl := st.AudioLevel()
	vs := st.Voice
	live := st.MicTest.Running || (st.IsConnected() && vs.Running && !vs.InputMuted && !vs.OutputMuted)

	ui.Column().Style(s.Gap(8)).Children(func() {
		// TODO(mygo 1.0): .Border(p.Border) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(s.Height(28), s.Width(s.Percent(100)), s.Radius(8), s.BorderWidth(1), s.BorderColor(p.Border)).Draw(func(painter *ui.Painter, r ui.Rect) {
			// Background track
			painter.Fill(r, p.MeterTrack, 7)

			padX := float32(6)
			padY := float32(6)
			inner := ui.Rect{
				X: r.X + padX,
				Y: r.Y + padY,
				W: max(0, r.W-padX*2),
				H: max(0, r.H-padY*2),
			}
			if inner.W <= 4 {
				return
			}

			// Subtle scale ticks
			for i := 1; i < 10; i++ {
				tx := inner.X + inner.W*float32(i)/10.0
				painter.Line(tx, inner.Y+2, tx, inner.Y+inner.H-2, 1, p.BorderSubtle.Alpha(0.7))
			}

			// Estimated background sound band
			nfDB := lvl.NoiseFloorDB
			if nfDB == 0 {
				nfDB = vs.NoiseFloorDB
			}
			nfRatio := float32(dbToRatio(nfDB))
			if live && nfRatio > 0.01 {
				painter.Fill(ui.Rect{
					X: inner.X,
					Y: inner.Y + 2,
					W: inner.W * nfRatio,
					H: inner.H - 4,
				}, p.MeterNoise.Alpha(0.35), 4)
			}

			// Live microphone energy bar
			if live {
				rmsRatio := float32(dbToRatio(lvl.RMSDB))
				if rmsRatio > 0.005 {
					fromCol := p.Accent
					toCol := p.Encrypted
					if lvl.Whispering {
						fromCol = p.Whisper
						toCol = p.Away
					} else if lvl.Active {
						fromCol = p.Talking
						toCol = p.MeterPeak
					}
					barW := max(float32(4), inner.W*rmsRatio)
					painter.FillGradient(ui.Rect{
						X: inner.X,
						Y: inner.Y,
						W: barW,
						H: inner.H,
					}, ui.LinearGradient{
						From:  fromCol,
						To:    toCol,
						Angle: 90,
					}, 5)
				}

				// Peak hold marker
				peakRatio := float32(dbToRatio(lvl.PeakDB))
				if peakRatio > rmsRatio && peakRatio > 0.02 {
					px := inner.X + inner.W*peakRatio
					peakCol := p.MeterPeak
					if peakRatio > 0.92 {
						peakCol = p.Danger
					}
					painter.Fill(ui.Rect{X: px - 1.5, Y: inner.Y, W: 3, H: inner.H}, peakCol, 1.5)
				}
			}

			// Trigger threshold marker line (for automatic/manual trigger modes)
			if vs.CaptureMode == "" || vs.CaptureMode == service.CaptureModeVAD {
				thrDB := vs.VADThresholdDB
				if vs.VADMode == "" || vs.VADMode == service.VADModeAuto {
					if lvl.DynamicThresholdDB < 0 && lvl.DynamicThresholdDB > -115 {
						thrDB = lvl.DynamicThresholdDB
					} else if vs.DynamicThresholdDB < 0 && vs.DynamicThresholdDB > -115 {
						thrDB = vs.DynamicThresholdDB
					}
				}
				thrRatio := float32(dbToRatio(thrDB))
				if thrRatio > 0.01 && thrRatio < 0.99 {
					mx := inner.X + inner.W*thrRatio
					painter.Line(mx, r.Y+2, mx, r.Y+r.H-2, 2, p.MeterThreshold)
					painter.Fill(ui.Rect{X: mx - 3, Y: r.Y + 1, W: 6, H: 4}, p.MeterThreshold, 2)
				}
			}
		})

		// Plain-language visual legend row (zero technical jargon)
		ui.Row().Style(s.Wrap(true), s.Gap(10), s.Align(s.Center)).Children(func() {
			legendDot(p.MeterNoise, "背景音", p.TextMuted)
			if vs.CaptureMode == "" || vs.CaptureMode == service.CaptureModeVAD {
				legendDot(p.MeterThreshold, "触发线", p.TextMuted)
			}
			legendDot(p.Talking, "人声收音", p.TextMuted)
			ui.Spacer()

			stateText := "待机"
			stateColor := p.TextMuted
			stateBG := p.Elevated
			switch {
			case !live:
				stateText = "未启动"
			case lvl.Active:
				stateText = "正在收音"
				stateColor = p.Talking
				stateBG = p.TalkingSoft
			default:
				stateText = "安静待机"
				stateColor = p.TextSecondary
			}
			// TODO(mygo 1.0): .TextColor(stateColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Background(stateBG) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(stateText).Style(s.FontSize(11.5), s.FontWeight(600), s.TextColor(stateColor), s.Padding(2, 8), s.Radius(999), s.Background(stateBG))

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if live && lvl.Active && lvl.SpeechProb >= 0.55 {
				// TODO(mygo 1.0): .TextColor(p.Encrypted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				// TODO(mygo 1.0): .Background(p.EncryptedSoft) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("人声清晰").Style(s.FontSize(11.5), s.TextColor(p.Encrypted), s.Padding(2, 8), s.Radius(999), s.Background(p.EncryptedSoft))
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("防爆音已开启").Style(s.FontSize(11), s.TextColor(p.TextMuted))
		})
	})
}

func legendDot(dotCol s.Color, label string, textCol s.Color) {
	ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
		ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(dotCol))
		ui.Text(label).Style(s.FontSize(11.5), s.TextColor(textCol))
	})
}
