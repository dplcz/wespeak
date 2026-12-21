package main

import (
	"bytes"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"time"
)

const (
	diagLogDirName     = "logs"
	diagAppLogName     = "app.log"
	diagAppLogPrevName = "app.log.1"
	diagCrashLogName   = "crash.log"
	diagCrashPrevName  = "crash.prev.log"

	diagMaxAppLogBytes   = 2 << 20   // 2 MiB per rotating app log (4 MiB max)
	diagMaxCrashLogBytes = 256 << 10 // 256 KiB cap for preserved crash trace
)

type diagSection struct {
	Title string
	Body  string
}

type rotatingFile struct {
	mu       sync.Mutex
	path     string
	prevPath string
	maxBytes int64
	f        *os.File
	size     int64
}

func openRotatingFile(path, prevPath string, maxBytes int64) (*rotatingFile, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	var sz int64
	if info, serr := f.Stat(); serr == nil {
		sz = info.Size()
	}
	return &rotatingFile{
		path:     path,
		prevPath: prevPath,
		maxBytes: maxBytes,
		f:        f,
		size:     sz,
	}, nil
}

func (r *rotatingFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return len(p), nil
	}
	if r.maxBytes > 0 && r.size > 0 && r.size+int64(len(p)) > r.maxBytes {
		_ = r.rotateLocked()
	}
	n, err := r.f.Write(p)
	r.size += int64(n)
	return n, err
}

func (r *rotatingFile) rotateLocked() error {
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
	_ = os.Remove(r.prevPath)
	_ = os.Rename(r.path, r.prevPath)
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	r.f = f
	r.size = 0
	return nil
}

func (r *rotatingFile) clear() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f != nil {
		_ = r.f.Close()
		r.f = nil
	}
	_ = os.Remove(r.prevPath)
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	r.f = f
	r.size = 0
	return nil
}

func (r *rotatingFile) close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	err := r.f.Close()
	r.f = nil
	return err
}

type diagLogger struct {
	dir       string
	appPath   string
	prevPath  string
	crashPath string
	crashPrev string
	rot       *rotatingFile
	writer    io.Writer
	logger    *log.Logger
	prevOut   io.Writer
}

func initDiagLogger(configDir string) (*diagLogger, error) {
	dir := filepath.Join(configDir, diagLogDirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	d := &diagLogger{
		dir:       dir,
		appPath:   filepath.Join(dir, diagAppLogName),
		prevPath:  filepath.Join(dir, diagAppLogPrevName),
		crashPath: filepath.Join(dir, diagCrashLogName),
		crashPrev: filepath.Join(dir, diagCrashPrevName),
		prevOut:   log.Writer(),
	}

	// Archive any non-empty fatal crash output left by the previous launch.
	archivedCrash := preservePreviousCrash(d.crashPath, d.crashPrev, diagMaxCrashLogBytes)

	rot, err := openRotatingFile(d.appPath, d.prevPath, diagMaxAppLogBytes)
	if err != nil {
		return nil, err
	}
	d.rot = rot
	d.writer = io.MultiWriter(os.Stderr, rot)
	d.logger = log.New(d.writer, "", log.LstdFlags|log.Lmicroseconds)

	log.SetOutput(d.writer)
	log.SetFlags(log.LstdFlags | log.Lmicroseconds)

	// Wire Go runtime fatal crash output directly to crash.log so panics,
	// concurrent map errors, and native signal traces survive process death.
	if cf, cerr := os.OpenFile(d.crashPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); cerr == nil {
		if serr := debug.SetCrashOutput(cf, debug.CrashOptions{}); serr != nil {
			d.logger.Printf("[diag] debug.SetCrashOutput unavailable: %v", serr)
		}
		_ = cf.Close()
	} else {
		d.logger.Printf("[diag] failed to open crash output file: %v", cerr)
	}

	if archivedCrash {
		d.logger.Printf("[diag] WARN previous Go crash trace archived to %s", diagCrashPrevName)
	}
	return d, nil
}

func preservePreviousCrash(crashPath, crashPrev string, maxBytes int64) bool {
	info, err := os.Stat(crashPath)
	if err != nil || info.Size() == 0 {
		return false
	}
	data := readTailBytes(crashPath, maxBytes)
	if len(bytes.TrimSpace(data)) == 0 {
		return false
	}
	return os.WriteFile(crashPrev, data, 0o600) == nil
}

func (d *diagLogger) Logger() *log.Logger {
	if d == nil {
		return nil
	}
	return d.logger
}

func (d *diagLogger) Close() error {
	if d == nil {
		return nil
	}
	_ = debug.SetCrashOutput(nil, debug.CrashOptions{})
	if d.prevOut != nil {
		log.SetOutput(d.prevOut)
	}
	if d.rot != nil {
		return d.rot.close()
	}
	return nil
}

func (d *diagLogger) Clear() error {
	if d == nil {
		return nil
	}
	_ = os.Remove(d.crashPrev)
	if d.rot != nil {
		return d.rot.clear()
	}
	return nil
}

func (d *diagLogger) HasCrashRecord() bool {
	if d == nil {
		return false
	}
	if info, err := os.Stat(d.crashPrev); err == nil && info.Size() > 0 {
		return true
	}
	if info, err := os.Stat(d.crashPath); err == nil && info.Size() > 0 {
		return true
	}
	return false
}

func (d *diagLogger) TotalBytes() int64 {
	if d == nil {
		return 0
	}
	var total int64
	for _, p := range []string{d.appPath, d.prevPath, d.crashPrev, d.crashPath} {
		if info, err := os.Stat(p); err == nil {
			total += info.Size()
		}
	}
	return total
}

func (d *diagLogger) StatusSummary(nativeHasCrash bool) string {
	total := d.TotalBytes()
	hasCrash := d.HasCrashRecord() || nativeHasCrash
	sizeStr := formatDiagBytes(total)
	switch {
	case hasCrash && total > 0:
		return "检测到异常崩溃记录 · 当前日志 " + sizeStr
	case hasCrash:
		return "检测到异常崩溃记录，建议导出排查"
	case total > 0:
		return "当前已记录日志 " + sizeStr
	default:
		return "暂无日志记录"
	}
}

func (d *diagLogger) BuildExportReport(appVersion, deviceInfo string, extra []diagSection) []byte {
	var buf bytes.Buffer
	fmt.Fprintf(&buf, "=== WeSpeak Diagnostic Report ===\n")
	fmt.Fprintf(&buf, "ExportedAt: %s\n", time.Now().Format(time.RFC3339))
	if appVersion == "" {
		appVersion = "dev"
	}
	fmt.Fprintf(&buf, "Version: %s\n", appVersion)
	fmt.Fprintf(&buf, "Platform: %s/%s | %s | CPUs=%d\n", runtime.GOOS, runtime.GOARCH, runtime.Version(), runtime.NumCPU())
	if deviceInfo != "" {
		fmt.Fprintf(&buf, "Device: %s\n", deviceInfo)
	}
	buf.WriteByte('\n')

	for _, sec := range extra {
		body := bytes.TrimSpace([]byte(sec.Body))
		if len(body) == 0 {
			continue
		}
		fmt.Fprintf(&buf, "=== %s ===\n", sec.Title)
		buf.Write(body)
		buf.WriteString("\n\n")
	}

	if d != nil {
		if prevCrash := bytes.TrimSpace(readTailBytes(d.crashPrev, diagMaxCrashLogBytes)); len(prevCrash) > 0 {
			buf.WriteString("=== Previous Go Crash Output ===\n")
			buf.Write(prevCrash)
			buf.WriteString("\n\n")
		}
		if curCrash := bytes.TrimSpace(readTailBytes(d.crashPath, diagMaxCrashLogBytes)); len(curCrash) > 0 {
			buf.WriteString("=== Current Go Crash Output ===\n")
			buf.Write(curCrash)
			buf.WriteString("\n\n")
		}
		prevApp := bytes.TrimSpace(readTailBytes(d.prevPath, diagMaxAppLogBytes))
		curApp := bytes.TrimSpace(readTailBytes(d.appPath, diagMaxAppLogBytes))
		if len(prevApp) > 0 || len(curApp) > 0 {
			buf.WriteString("=== Go Runtime Log ===\n")
			if len(prevApp) > 0 {
				buf.Write(prevApp)
				buf.WriteByte('\n')
			}
			if len(curApp) > 0 {
				buf.Write(curApp)
				buf.WriteByte('\n')
			}
		} else {
			buf.WriteString("=== Go Runtime Log ===\n(empty)\n")
		}
	}
	return buf.Bytes()
}

func readTailBytes(path string, maxBytes int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil
	}
	size := info.Size()
	if maxBytes > 0 && size > maxBytes {
		if _, err := f.Seek(size-maxBytes, io.SeekStart); err != nil {
			return nil
		}
		data, err := io.ReadAll(f)
		if err != nil {
			return nil
		}
		return append([]byte("... (truncated older entries) ...\n"), data...)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil
	}
	return data
}

func formatDiagBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.0f KB", float64(n)/1024.0)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024.0*1024.0))
	}
}
