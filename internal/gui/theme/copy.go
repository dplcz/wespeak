package theme

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	"ts3client/service"
)

// FriendlyError converts any *service.Error or generic Go error into concise,
// plain-language Chinese text suitable for user-facing UI dialogs and toasts.
func FriendlyError(err error) string {
	if err == nil {
		return ""
	}
	var se *service.Error
	if errors.As(err, &se) {
		switch se.Code {
		case service.ErrCodeTS3InvalidPassword:
			return "密码不正确，请重新输入"
		case service.ErrCodeTS3InvalidPrivilegeKey:
			return "权限密钥无效或已被使用"
		case service.ErrCodeHostMessageQuit:
			if msg := strings.TrimSpace(se.HostMessage); msg != "" {
				return msg
			}
			return "服务器要求断开连接"
		case service.ErrCodeTS3Flooding:
			if se.RetryAfterMs > 0 {
				sec := int(math.Ceil(float64(se.RetryAfterMs) / 1000.0))
				if sec < 1 {
					sec = 1
				}
				return fmt.Sprintf("操作过于频繁，请 %d 秒后再试", sec)
			}
			return "操作过于频繁，请稍后再试"
		case service.ErrCodeTS3PermissionDenied:
			return "没有执行此操作的权限"
		case service.ErrCodeAudioUnavailable:
			return "未检测到可用音频设备"
		case service.ErrCodeMicrophonePermission:
			switch runtime.GOOS {
			case "android":
				return "当前仅可收听语音；请在系统应用权限中允许 WeSpeak 使用麦克风后重试"
			case "linux":
				return "请在系统声音设置中检查麦克风，并允许应用录音后重试"
			default:
				return "请在系统设置的“隐私与安全性”中允许麦克风访问，然后重试"
			}
		case service.ErrCodeBluetoothUnavailable:
			return "手机蓝牙音频当前不可用，请确认系统支持且手机蓝牙已开启并在附近"
		case service.ErrCodeNotConnected:
			return "当前未连接到服务器"
		case service.ErrCodeAlreadyConnected:
			return "已连接到服务器，请先断开当前连接"
		case service.ErrCodeNotFound:
			return "未找到目标对象"
		case service.ErrCodeAlreadyExists:
			return "名称已存在，请更换其他名称"
		case service.ErrCodeTimeout:
			return "连接或操作超时，请检查网络或蓝牙后重试"
		case service.ErrCodeCanceled:
			return "操作已取消"
		case service.ErrCodeInvalidArgument:
			return "输入内容有误，请检查后重试"
		case service.ErrCodeUpdateCheckFailed:
			return "无法连接更新服务器，请检查网络或填写下载加速地址"
		case service.ErrCodeUpdateVerifyFailed:
			return "更新文件安全校验未通过，已中止更新"
		case service.ErrCodeUpdateDownloadFailed:
			return "下载更新文件失败，请稍后重试或切换加速地址"
		case service.ErrCodeUpdateDirReadOnly:
			return "当前程序目录没有写入权限，请前往下载页手动替换"
		case service.ErrCodeUpdateApplyFailed:
			return "替换程序文件失败，请稍后重试或手动下载替换"
		case service.ErrCodeTS3Error:
			msg := strings.TrimSpace(se.Message)
			lower := strings.ToLower(msg)
			switch {
			case strings.Contains(lower, "nickname is already in use"):
				return "该昵称已被占用，请更换昵称"
			case strings.Contains(lower, "maxclients") || strings.Contains(lower, "server is full"):
				return "服务器人数已满"
			case strings.Contains(lower, "channel maxclients") || strings.Contains(lower, "channel is full"):
				return "该频道人数已满"
			case strings.Contains(lower, "security level"):
				return "当前身份安全等级不足，请先在身份页提升安全等级"
			case strings.Contains(lower, "banned"):
				return "当前账号已被服务器限制进入"
			case strings.Contains(lower, "invalid channel order"):
				return "频道排序位置无效，请刷新后重试"
			case strings.Contains(lower, "non permanent") || strings.Contains(lower, "parent can not"):
				return "永久频道不能移动到临时或半永久频道下"
			case strings.Contains(lower, "channel name is already in use"):
				return "目标层级下已存在同名频道"
			default:
				if se.TS3Code != 0 {
					return fmt.Sprintf("服务器拒绝了此操作（错误码 %d）", se.TS3Code)
				}
				return "服务器拒绝了此操作，请稍后再试"
			}
		default:
			return "操作未能完成，请稍后重试"
		}
	}
	return "操作未能完成，请稍后重试"
}

// CaptureModeLabel returns the plain-language label for a capture/activation mode.
func CaptureModeLabel(captureMode, vadMode string) string {
	switch captureMode {
	case service.CaptureModePTT:
		return "按键说话"
	case service.CaptureModeContinuous:
		return "持续开麦"
	default:
		if vadMode == service.VADModeManual {
			return "手动音量触发"
		}
		return "自动识别说话"
	}
}

// NoiseSuppressionLabel returns the plain-language label for smart noise suppression tiers.
func NoiseSuppressionLabel(level string) string {
	switch level {
	case service.NoiseSuppressionOff:
		return "关闭"
	case service.NoiseSuppressionLow:
		return "轻度"
	case service.NoiseSuppressionHigh:
		return "强力"
	default:
		return "标准"
	}
}

// DeviceDisplayName formats a device name cleanly without technical audio API tags.
func DeviceDisplayName(name string, isDefault bool) string {
	clean := strings.TrimSpace(name)
	if clean == "" {
		return "系统默认"
	}
	if isDefault {
		return clean + "（系统默认）"
	}
	return clean
}

// FormatDurationShort formats milliseconds into a compact human-readable duration.
func FormatDurationShort(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	d := time.Duration(ms) * time.Millisecond
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	secs := int(d.Seconds()) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%d 天 %d 小时", days, hours)
	case hours > 0:
		return fmt.Sprintf("%d 小时 %d 分", hours, mins)
	case mins > 0:
		return fmt.Sprintf("%d 分 %d 秒", mins, secs)
	default:
		return fmt.Sprintf("%d 秒", secs)
	}
}

// FormatBandwidth formats bytes-per-second into concise KB/s or MB/s text.
func FormatBandwidth(bytesPerSec uint64) string {
	kb := float64(bytesPerSec) / 1024.0
	if kb >= 1024.0 {
		return fmt.Sprintf("%.1f MB/s", kb/1024.0)
	}
	return fmt.Sprintf("%.1f KB/s", kb)
}

// FormatBytes formats a cumulative byte count with automatic B / KB / MB / GB / TB unit conversion.
func FormatBytes(bytes uint64) string {
	const (
		kb = 1024.0
		mb = kb * 1024.0
		gb = mb * 1024.0
		tb = gb * 1024.0
	)
	if bytes < 1024 {
		return fmt.Sprintf("%d B", bytes)
	}
	v := float64(bytes)
	switch {
	case v < mb:
		return fmt.Sprintf("%.1f KB", v/kb)
	case v < gb:
		return fmt.Sprintf("%.2f MB", v/mb)
	case v < tb:
		return fmt.Sprintf("%.2f GB", v/gb)
	default:
		return fmt.Sprintf("%.2f TB", v/tb)
	}
}

// FormatLatency formats ping in ms cleanly.
func FormatLatency(ms float64) string {
	if ms <= 0 {
		return "-- ms"
	}
	return fmt.Sprintf("%.0f ms", math.Round(ms))
}

// NetworkQualityLabel summarizes latency and loss into plain language.
func NetworkQualityLabel(pingMs, lossRate float64) string {
	if pingMs <= 0 {
		return "检测中"
	}
	if lossRate >= 0.05 || pingMs >= 180 {
		return "网络波动"
	}
	if lossRate >= 0.015 || pingMs >= 90 {
		return "连接一般"
	}
	return "连接良好"
}

// IsMusicChannel checks if a channel uses high-bandwidth music audio encoding.
func IsMusicChannel(codec string) bool {
	return strings.Contains(strings.ToLower(codec), "music")
}

// ShortUID truncates a long identity UID for compact display.
func ShortUID(uid string) string {
	uid = strings.TrimSpace(uid)
	if len(uid) <= 18 {
		return uid
	}
	return uid[:10] + "…" + uid[len(uid)-6:]
}
