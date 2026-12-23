// Package harmony connects the foreground ArkUI client to WeSpeak's services.
// The native host supplies the app's private filesDir and audio device factory.
package harmony

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"ts3client/service"
	"ts3client/voice/audio"
)

type request struct {
	Op         string `json:"op"`
	SessionID  string `json:"sessionId"`
	ConfigDir  string `json:"configDir"`
	Address    string `json:"address"`
	Nickname   string `json:"nickname"`
	Password   string `json:"password"`
	Microphone bool   `json:"microphone"`
	ChannelID  string `json:"channelId"`
	Muted      *bool  `json:"muted"`
}

type channel struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Depth  int    `json:"depth"`
	Count  int    `json:"count"`
	Locked bool   `json:"locked"`
}

type member struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Talking bool   `json:"talking"`
	Muted   bool   `json:"muted"`
	Self    bool   `json:"self"`
}

type response struct {
	OK          bool      `json:"ok"`
	Error       string    `json:"error"`
	SessionID   string    `json:"sessionId"`
	Connected   bool      `json:"connected"`
	Server      string    `json:"server"`
	ChannelID   string    `json:"channelId"`
	ChannelName string    `json:"channelName"`
	Channels    []channel `json:"channels"`
	Members     []member  `json:"members"`
	InputMuted  bool      `json:"inputMuted"`
	Microphone  bool      `json:"microphone"`
	Output      bool      `json:"output"`
}

// Controller owns one foreground session. mu protects only admission and
// cancellation; never hold it over network, audio or storage operations.
type Controller struct {
	factory    func(bool) (audio.DeviceManager, error)
	mu         sync.Mutex
	epoch, seq uint64
	current    *session
}

type session struct {
	id      string // Unique across service.App replacements, unlike the internal ID.
	ctx     context.Context
	cancel  context.CancelFunc
	mu      sync.Mutex // serializes operations and finalization
	app     *service.App
	devices audio.DeviceManager
}

// New takes ownership of each device manager returned by factory.
func New(factory func(bool) (audio.DeviceManager, error)) *Controller {
	return &Controller{factory: factory}
}

// Epoch is captured before queuing native work, not when a worker becomes available.
func (c *Controller) Epoch() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.epoch
}

func (c *Controller) Call(raw string) string { return c.CallAt(raw, c.Epoch()) }

// CallAt executes on a worker, except for stop, which only signals cancellation.
func (c *Controller) CallAt(raw string, epoch uint64) string {
	var req request
	var res response
	if len(raw) > 64<<10 || json.Unmarshal([]byte(raw), &req) != nil {
		res.Error = "请求格式不正确"
	} else {
		res = c.handle(req, epoch)
	}
	res.OK = res.Error == ""
	if res.Channels == nil {
		res.Channels = []channel{}
	}
	if res.Members == nil {
		res.Members = []member{}
	}
	buf, _ := json.Marshal(res) // only strings, booleans, integers and slices
	return string(buf)
}

func (c *Controller) handle(req request, epoch uint64) response {
	c.mu.Lock()
	if epoch != c.epoch {
		c.mu.Unlock()
		return response{Error: "操作已取消"}
	}
	s := c.current
	if req.Op == "stop" {
		c.epoch++
		if s != nil && s.ctx.Err() == nil {
			s.cancel()
			go c.release(s)
		}
		c.mu.Unlock()
		return response{}
	}
	if req.Op == "connect" {
		if s != nil {
			c.mu.Unlock()
			return response{Error: "已有连接或正在断开，请稍后再试"}
		}
		c.seq++
		ctx, cancel := context.WithCancel(context.Background())
		s = &session{id: strconv.FormatUint(c.seq, 10), ctx: ctx, cancel: cancel}
		s.mu.Lock() // new, not published until the connect operation owns it
		c.current = s
		c.mu.Unlock()
	} else {
		c.mu.Unlock()
		if s == nil || req.SessionID != s.id {
			return response{Error: "连接已失效，请重新连接"}
		}
		s.mu.Lock()
	}
	defer s.mu.Unlock()

	if s.ctx.Err() != nil {
		return response{Error: "操作已取消"}
	}
	if req.Op == "disconnect" {
		c.closeLocked(s)
		return response{}
	}
	var msg string
	if req.Op == "connect" {
		msg = c.connect(s, req)
		if msg != "" {
			c.closeLocked(s)
			return response{Error: msg}
		}
	} else {
		msg = s.apply(req)
	}
	if s.ctx.Err() != nil {
		return response{Error: "操作已取消"}
	}
	res := s.snapshot()
	if !res.Connected {
		c.closeLocked(s)
		return response{Error: "连接已断开，请重新连接"}
	}
	res.Error = msg
	return res
}

// release can run after a synchronous disconnect or an unsuccessful connect.
// Only the owner may clear c.current; late cleanup cannot close another session.
func (c *Controller) release(s *session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c.closeLocked(s)
}

func (c *Controller) closeLocked(s *session) {
	s.cancel()
	if s.app != nil {
		_ = s.app.QuickDisconnect("WeSpeak")
		_ = s.app.Close()
		s.app = nil
	}
	// Injected device managers are borrowed by service.App.
	if s.devices != nil {
		_ = s.devices.Close()
		s.devices = nil
	}
	c.mu.Lock()
	if c.current == s {
		c.current = nil
	}
	c.mu.Unlock()
}

func (c *Controller) connect(s *session, req request) string {
	if !filepath.IsAbs(req.ConfigDir) || strings.TrimSpace(req.Address) == "" || strings.TrimSpace(req.Nickname) == "" {
		return "请检查应用目录、服务器地址和昵称"
	}
	if c.factory == nil {
		return "无法初始化音频设备"
	}
	var err error
	s.devices, err = c.factory(req.Microphone)
	if err != nil || s.devices == nil {
		return "无法初始化音频设备"
	}
	if s.ctx.Err() != nil {
		return "操作已取消"
	}
	s.app, err = service.NewApp(service.AppOptions{
		ConfigDir: req.ConfigDir, DisableCapture: !req.Microphone,
		DeviceManager: &foregroundDevices{DeviceManager: s.devices, ctx: s.ctx},
	})
	if err != nil {
		return "无法打开应用数据目录"
	}
	// App.Close waits for event callbacks. Release from another goroutine
	// so a server disconnect cleans up even when ArkUI has stopped polling.
	s.app.OnEvent(func(ev service.Event) {
		if ev.Name == service.EventDisconnected && s.ctx.Err() == nil {
			s.cancel()
			go c.release(s)
		}
	})
	ctx, cancel := context.WithTimeout(s.ctx, 25*time.Second)
	defer cancel()
	off := false
	_, err = s.app.Connection.Connect(ctx, service.ConnectReq{
		Address: req.Address, Nickname: req.Nickname, ServerPassword: &req.Password,
		AutoReconnect: &off, DebugPackets: &off,
	})
	return friendly(err, "连接失败，请检查地址和网络")
}

// Engine.Start opens playback and capture independently of the connect
// context. A stop may arrive during either native call, while release is
// still waiting for the session lock.
type foregroundDevices struct {
	audio.DeviceManager
	ctx context.Context
}

func (d *foregroundDevices) OpenPlayback(cfg audio.StreamConfig) (audio.PlaybackStream, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	out, err := d.DeviceManager.OpenPlayback(cfg)
	if err == nil && d.ctx.Err() != nil {
		_ = out.Close()
		return nil, d.ctx.Err()
	}
	return out, err
}

func (d *foregroundDevices) OpenCapture(cfg audio.StreamConfig) (audio.CaptureStream, error) {
	if err := d.ctx.Err(); err != nil {
		return nil, err
	}
	in, err := d.DeviceManager.OpenCapture(cfg)
	if err != nil {
		return nil, err
	}
	if err := d.ctx.Err(); err != nil {
		_ = in.Close()
		return nil, err
	}
	// Release the mic even if a network operation delays QuickDisconnect.
	closeMic := sync.OnceValue(in.Close)
	stop := context.AfterFunc(d.ctx, func() { _ = closeMic() })
	return &foregroundCapture{CaptureStream: in, ctx: d.ctx, close: func() error {
		stop()
		return closeMic()
	}}, nil
}

type foregroundCapture struct {
	audio.CaptureStream
	ctx   context.Context
	close func() error
}

func (s *foregroundCapture) Close() error { return s.close() }

func (s *foregroundCapture) ReadFrame(ctx context.Context, dst []float32) error {
	if s.ctx.Err() != nil {
		return audio.ErrStreamClosed
	}
	err := s.CaptureStream.ReadFrame(ctx, dst)
	// Discard in-flight PCM and suppress the engine's device recovery loop.
	if s.ctx.Err() != nil {
		return audio.ErrStreamClosed
	}
	return err
}

func (s *session) apply(req request) string {
	ctx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
	defer cancel()
	switch req.Op {
	case "state":
		return ""
	case "join":
		id, err := strconv.ParseUint(req.ChannelID, 10, 64)
		if err != nil || id == 0 {
			return "频道编号无效"
		}
		_, err = s.app.Channel.Join(ctx, service.JoinChannelReq{ChannelID: id, Password: req.Password})
		return friendly(err, "无法加入该频道")
	case "mute":
		if req.Muted == nil {
			return "缺少静音状态"
		}
		voice, err := s.app.Voice.GetStatus(ctx, service.GetVoiceStatusReq{})
		if err != nil || !voice.InputHardware {
			return "当前仅可收听，麦克风不可用"
		}
		_, err = s.app.Voice.SetInputMuted(ctx, service.SetMuteReq{Muted: req.Muted})
		return friendly(err, "无法更改麦克风状态")
	default:
		return "不支持的操作"
	}
}

func (s *session) snapshot() response {
	state, err := s.app.Connection.GetState(s.ctx, service.GetStateReq{})
	if err != nil || !state.Connected {
		return response{}
	}
	tree, err := s.app.Channel.GetTree(s.ctx, service.GetChannelTreeReq{})
	if err != nil {
		return response{}
	}
	voice, err := s.app.Voice.GetStatus(s.ctx, service.GetVoiceStatusReq{})
	if err != nil || s.ctx.Err() != nil {
		return response{}
	}
	res := response{
		SessionID: s.id, Connected: true, Server: tree.Server.Name,
		Microphone: voice.InputHardware, Output: voice.OutputHardware,
		InputMuted: voice.InputMuted || !voice.InputHardware,
	}
	res.appendTree(tree.Tree, tree.OwnClientID, voice.Talking)
	return res
}

// Read the channel and members from the same snapshot. Channel IDs may exceed
// the exact integer range of the JS number type.
func (res *response) appendTree(nodes []service.ChannelTreeNodeDTO, ownID uint16, talking bool) {
	for _, node := range nodes {
		ch := node.Channel
		id := strconv.FormatUint(ch.ID, 10)
		res.Channels = append(res.Channels, channel{
			ID: id, Name: ch.Name, Depth: node.Depth,
			Count: len(node.Clients), Locked: ch.HasPassword,
		})
		for _, client := range node.Clients {
			if client.ID != ownID {
				continue
			}
			res.ChannelID, res.ChannelName = id, ch.Name
			for _, cl := range node.Clients {
				m := member{
					ID: strconv.FormatUint(uint64(cl.ID), 10), Name: cl.Name,
					Self: cl.ID == ownID, Talking: cl.IsTalking,
					Muted: cl.InputMuted || !cl.InputHardwareEnabled,
				}
				if m.Self {
					m.Muted = res.InputMuted
					m.Talking = talking
				}
				res.Members = append(res.Members, m)
			}
			break
		}
		res.appendTree(node.Children, ownID, talking)
	}
}

// Never pass server-controlled error strings, paths or passwords to the UI.
func friendly(err error, fallback string) string {
	if err == nil {
		return ""
	}
	switch service.CodeOf(err) {
	case service.ErrCodeCanceled:
		return "操作已取消"
	case service.ErrCodeTimeout:
		return "操作超时，请检查网络"
	case service.ErrCodeTS3PermissionDenied:
		return "没有执行此操作的权限"
	case service.ErrCodeTS3InvalidPassword:
		return "密码不正确，请重新输入"
	case service.ErrCodeTS3Flooding:
		return "操作过于频繁，请稍后再试"
	case service.ErrCodeNotFound:
		return "未找到目标频道"
	default:
		return fallback
	}
}
