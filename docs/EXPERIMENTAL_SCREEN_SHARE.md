# 实验性“_vlan 频道屏幕共享”设计与开发方案

> **关联追踪**：`FEAT-030`（见 [ISSUE_TRACKER.md](ISSUE_TRACKER.md)）  
> **前置与协同**：依赖 `FEAT-029`（[EXPERIMENTAL_CHANNEL_VLAN.md](EXPERIMENTAL_CHANNEL_VLAN.md)）控制面安全与 `_vlan` 频道边界；高码率/游戏实时场景平滑对接 `FEAT-031`（[EXPERIMENTAL_VLAN_P2P.md](EXPERIMENTAL_VLAN_P2P.md)）单 UDP 套接字 P2P 直连；桌面渲染依赖 `TASK-006` 已完成的 `mygo@v1.0.0-beta.16` 迁移（`ui.Bitmap.UpdateYUV` 与 `plugins/screencapture`）  
> **状态**：Phase 0–2 已合入 `main`（[PR #43](https://github.com/dplcz/wespeak/pull/43)，`c8888cc`），弱网 `WVS1` NACK、掉线自愈、监控流量统计与独立窗口缩放修复已随 [PR #44](https://github.com/dplcz/wespeak/pull/44)（`9bad7f9`）合入 `main`（[CI 52908033166](https://github.com/dplcz/wespeak/actions/runs/52908033166) 7/7 通过，含 Linux `-race`）；待真实弱网复测、3 节点混合拓扑与断链回退联调  
> **适用范围**：**自建可控 TS3 测试服务器** · **仅 `_vlan` 频道** · **Windows 桌面端优先（`amd64` / `arm64`，零 CGO）** · 排除 Android / iOS

> [!WARNING]
> 本方案在无 P2P 直连时沿用 `FEAT-029` 的 `VoiceWhisper(NP=0)` 透传加密二进制载荷，属于**非官方协议用法**，闭源 `ts3server` 未承诺长期兼容性，请勿在未获授权的第三方公网服务器上启用。屏幕共享内容受当前频道传输通道带宽上限约束，完整高画质与实时游戏体验依赖 `FEAT-031` P2P 直连升级。

---

## 1. 范围、目标与明确非目标

### 1.1 核心目标
- **严格绑定 `_vlan` 频道，无需管理员权限或 Wintun 驱动**：
  - 复用 `FEAT-029` 双条件准入规则（本地已开启实验 VLAN 开关且当前频道名以 `_vlan` 结尾，忽略首尾空白与大小写），共享同一套同频道成员白名单、`prime256v1` 身份签名验证与 X25519 / 组密钥会话。
  - **不依赖 Wintun L3 TUN 网卡**：数据面直接运行在用户态传输层，非管理员权限的 Windows 桌面用户进入 `_vlan` 频道后即可发起或观看屏幕共享，无 UAC 提权与虚拟网卡防火墙门槛。
- **单一实时 H.264 码流，覆盖文档协作并兼顾实时游戏**：
  - 放弃纯 Go 分块差分 JPEG 等双栈维护方案，全场景统一采用 **H.264 Annex-B（YUV420 / NV12）** 实时码流。
  - 主要覆盖看代码、浏览器、文档与低帧率演示（静态画面零发包、清晰锐利），同时在接入 `FEAT-031` P2P 直连后兼顾 1080p 30 fps 实时游戏观看体验。
- **全程零 CGO（`CGO_ENABLED=0`）**：
  - 采集：复用 `mygo/plugins/screencapture`（Windows 侧纯 Go COM vtable 调用 `Windows.Graphics.Capture`）。
  - 编解码：Windows Media Foundation（COM vtable + `golang.org/x/sys/windows`）调用硬件 MFT（`NVENC` / `QuickSync` / `AMF` / D3D11VA）与微软内置软件 H.264 MFT；Windows N/KN 缺失 Media Feature Pack 时提供可选签名钉扎 `openh264`（`purego` 加载）兜底。
  - 渲染：复用 `mygo` 的 `ui.Bitmap.UpdateYUV(*ui.YUVImage)`，GPU 采样直出，**零 CPU RGB 转换**。
- **极简交互与可控的解码切换**：
  - 画质/场景**仅提供 `低` / `中` / `高` 三档预设**，隐藏码率、GOP、帧率、分辨率、MTU、QP 等底层参数，内部按当前实际传输通道自动钳制并给出简洁非术语提示。
  - 观看端显式提供 **`自动` / `硬解` / `软解`** 三选一（手动选硬解失败时明确报错并提示可一键切回软解；自动模式静默回退软解并标示实际生效后端）；编码端默认自动优先硬编、失败静默回退软编。
- **无人观看零发包，平滑对接 `FEAT-031`**：
  - 一期通过 `WhisperDataPlane` 定向组播仅向当前已订阅观看的同频道白名单成员发包；无观看者时编码暂停且网络发包为 **0**。
  - 通过抽象 `ScreenTransport` 接口无缝接入 `FEAT-031` 单 UDP 套接字直连；直连建立或断开时自动热切换，无需中断观看会话。

### 1.2 明确非目标
- **不保留纯 Go 分块差分 JPEG 或双编码协议栈**。
- **不部署独立 UDP / TURN / SFU 中继服务器**，也**不经由 Wintun L3 TUN 网卡传输视频流**（Wintun 既不增加带宽，又徒增管理员权限与防火墙放行成本）。
- **不支持 Android / iOS**：通过 `//go:build !android && !ios` 与独立契约测试确保移动端零引入 `internal/screenshare` 及 `mygo/plugins/screencapture`。
- **一期不包含系统音频共享**：系统内录（`mygo/plugins/audiocapture` `SystemAudio: true` + `gopus` + 进程排除回环防止队友语音回声）明确划为二期，见第 8 节路线图。
- **一期不实现 macOS / Linux 实机编解码后端**：保留跨平台接口与 stub 隔离，一期优先打通 `windows && (amd64 || arm64)`，macOS（ScreenCaptureKit + VideoToolbox）与 Linux（PipeWire + VA-API / OpenH264）列为后续阶段。
- **不做远程桌面控制（键鼠反控）**，也不做视频录制落盘或公网 RTMP/WebRTC 推流。

### 1.3 与关联需求的协同边界

| 需求 ID | 职责定位 | 协同契约 |
| :--- | :--- | :--- |
| **`FEAT-029`**（[EXPERIMENTAL_CHANNEL_VLAN.md](EXPERIMENTAL_CHANNEL_VLAN.md)） | `_vlan` 频道准入、身份签名、X25519 + 组密钥轮换、本机静音/闭麦保护、`WhisperDataPlane` | 控制面 `wespeak.vlan.v1`，数据魔数 `"WVL1"`；`FEAT-030` 复用其同频道白名单与组密钥材料（经 HKDF 域分离），扩展定向组播 `SendToTargets` |
| **`FEAT-030`**（本文档） | `_vlan` 频道屏幕共享（采集、H.264 编解码、`WVS1` 媒体分片重组、软/硬解切换、YUV 渲染与极简 UI） | 控制面 `wespeak.screen.v1`，媒体魔数 `"WVS1"`；通过 `ScreenTransport` 抽象解耦底层通道 |
| **`FEAT-031`**（[EXPERIMENTAL_VLAN_P2P.md](EXPERIMENTAL_VLAN_P2P.md)） | 基于 TS3 信令调度的单 UDP 套接字 P2P 打洞穿透 | 控制面 `wespeak.p2p.v1`，探针魔数 `"WVP1"`；单 UDP 套接字按前 4 字节魔数 `"WVP1"` / `"WVL1"` / `"WVS1"` 多路复用，打通后自动为 `FEAT-030` 解锁 `1200 B` MTU 与高画质档位 |
| **`TASK-006`** | `egoist/mygo` 升级至 `v1.0.0-beta.16` | 提供 `plugins/screencapture`（Windows WGC 录制）与 `ui.Bitmap.UpdateYUV`（`NV12`/`I420` 零 CPU 转换渲染） |

---

## 2. 总体架构

### 2.1 端到端架构与数据流

```mermaid
flowchart TB
    subgraph TX["发送端（Windows 桌面端，零 CGO）"]
        CAP["mygo/plugins/screencapture\nWGC 捕获（屏幕/窗口 -> *image.RGBA）"]
        PRE["预处理管线\n融合缩放 + RGBA->NV12（BT.709）+ 静态末帧缓存"]
        ENC["Windows MF H.264 编码器\n自动优先硬件 MFT，失败静默回退微软软件 MFT\n（0 B帧 / 低延迟 / Annex-B / 内联 SPS+PPS）"]
        PKT["WVS1 封装与平滑发包\nHKDF 组密钥 AES-256-GCM + 分片 + Pacer + AIMD"]
    end

    subgraph CTRL["控制面（TS3 plugincmd: wespeak.screen.v1）"]
        SIG["会话信令与协调\nshare_start / watch_start / req_idr / viewer_stats\n（prime256v1 签名 + Book 同频道校验 + 独立令牌桶）"]
    end

    subgraph XPORT["抽象传输层: ScreenTransport（魔数 WVS1）"]
        WH["一期默认: WhisperScreenTransport\n复用 WhisperDataPlane 定向组播\n仅填观看者 ClientId（0 观看者 = 0 发包）"]
        P2P["二期平滑升级: FEAT-031 P2P 直连\n单 UDP 套接字多路复用（WVP1 / WVL1 / WVS1）"]
    end

    subgraph TS3["现有 ts3client 挂载点"]
        PC["client/client.go\nnotifyplugincmd 分发与 IsNonVoiceWhisper 分类"]
        VWH["client/voice.go\nhandleVoicePacket 前置魔数分流（WVL1 / WVS1）"]
        TR["transport/client.go\nSendDataWhisper / SendDataWhisperJumbo"]
        VE["voice.Engine（真语音路径，零干扰）"]
    end

    subgraph RX["观看端（Windows 桌面端，零 CGO）"]
        REASM["WVS1 校验与帧重组\n256-bit 防重放 + AES-256-GCM + 丢片跳至 IDR"]
        DEC["H.264 解码器（手动切换: 自动 / 硬解 / 软解）\nCMSH264DecoderMFT（D3D11VA 硬解 / 纯 CPU 软解）\n或 Windows N/KN 可选钉扎 openh264"]
        POOL["三缓冲 NV12 帧池（丢旧帧保新帧）\n经 service.App 高频回调投递至 UI 线程"]
        UI["mygo 渲染与交互\nui.Bitmap.UpdateYUV -> ChatStage 舞台 / 独立窗口"]
    end

    CAP --> PRE --> ENC --> PKT
    SIG <--> PC
    SIG -.订阅者列表 / 降档反馈 / 强制 IDR.-> PKT
    SIG -.强制 IDR / 预设调整.-> ENC
    PKT --> WH
    PKT -.直连可用时热切换.-> P2P
    WH --> TR
    VWH -->|"非 WVL1 且非 WVS1"| VE
    VWH -->|"WVS1 且白名单内"| REASM
    P2P -->|"WVS1 魔数分流"| REASM
    REASM --> DEC --> POOL --> UI
    REASM -.丢片触发 req_idr / 周期统计.-> SIG
```

### 2.2 抽象 `ScreenTransport` 接口（面向 `FEAT-031` 零侵入升级）

为彻底解耦“视频编码/封装”与“底层网络传输”，`internal/screenshare` 定义极简的 `ScreenTransport` 抽象接口：

```go
// internal/screenshare/transport.go
package screenshare

import "ts3client/protocol"

// TransportPathKind 描述某一观看者当前实际生效的底层媒体路径。
type TransportPathKind uint8

const (
	PathWhisperStandard TransportPathKind = iota // TS3 VoiceWhisper(NP=0) <= 500 B
	PathWhisperJumbo                             // 自建服实验 VoiceWhisper(NP=0) <= 1400 B
	PathP2PDirect                                // FEAT-031 单 UDP 套接字直连 <= 1200 B
)

// PeerTransportInfo 描述指定同频道白名单成员的实时路径与单包载荷预算。
type PeerTransportInfo struct {
	ClientID   protocol.ClientId
	Path       TransportPathKind
	MaxPayload int // 单包可用于完整 WVS1 帧（含 14B AAD + 10B 内头 + 16B GCM Tag）的最大字节数
}

// ScreenTransport 抽象屏幕共享媒体面发送通道。
// 一期由 WhisperScreenTransport（包装 internal/vlan WhisperDataPlane）实现；
// FEAT-031 落地后由 HybridScreenTransport 在单 UDP 直连与 Whisper 之间按对端状态自动切换。
type ScreenTransport interface {
	PeerInfo(target protocol.ClientId) (PeerTransportInfo, bool)
	// SendToTargets 向同一路径组内的白名单观看者发送已封装的 WVS1 帧；
	// len(targets) == 0 时必须直接返回 nil，严禁发送任何数据包。
	SendToTargets(targets []protocol.ClientId, wvs1Frame []byte) error
	// OnPathChanged 注册对端路径变更通知（P2P 打通或断链回退 Whisper），用于即时更新画质钳制与 UI 徽标。
	OnPathChanged(fn func(peer protocol.ClientId, path TransportPathKind)) (unsubscribe func())
	Close() error
}
```

#### 混合拓扑处理（部分观看者直连、部分回退 Whisper）
当同频道有多个观看者且网络环境异构（例如观看者 B 已打通 `FEAT-031` P2P 直连，而观看者 C 处于对称 NAT 停留在 `Whisper` 兼容通道）时：
1. **单次编码，按路径组分片**：H.264 编码仅执行一次，随后按观看者的 `Path` 将目标集合分为 `p2pGroup`（每片最大 `1160 B` 视频净载荷，逐对端经单 UDP 套接字直发）与 `whisperGroup`（每片最大 `436 B` 或 `1336 B`，经 `WhisperDataPlane` 单次定向组播发给 `whisperGroup` 内全部成员）。
2. **码率按最慢路径钳制**：只要当前活跃观看者中存在至少 1 名 `Whisper` 成员，编码目标码率自动钳制在 `Whisper` 预算内（UI 简洁提示“有观看者处于兼容通道，已自动调整画质”）；当全部活跃观看者均升级为 `PathP2PDirect` 时，自动解除钳制并无缝切入 P2P 画质档位，同时 `Whisper` 媒体发包降至 **0**。
3. **热切换无黑屏**：同一共享者发出的 `WVS1` 帧在 P2P 与 Whisper 两条路径上共享同一把 HKDF 派生的 `screenGroupKey` 与严格递增的 `Seq`；观看端按 256-bit 滑窗统一接收，路径切换期间不会出现密钥错位或解包中断。

---

## 3. 协议设计

### 3.1 控制面：`plugincmd`（`wespeak.screen.v1`）

沿用 TS3 官方 `PluginCommandRequest`（C2S `plugincmd`）与 `PluginCommand`（S2C `notifyplugincmd`），并严格遵循三插件跨文档命名约定：

| 功能模块 | `plugincmd` `name` | 媒体/数据魔数 | 角色 |
| :--- | :--- | :---: | :--- |
| `FEAT-029` 频道 VLAN | `"wespeak.vlan.v1"` | `"WVL1"` | 基础信任根、同频道成员发现、X25519 与组密钥分发 |
| **`FEAT-030` 屏幕共享** | **`"wespeak.screen.v1"`** | **`"WVS1"`** | **共享宣告、按需订阅、关键帧请求与接收端质量反馈** |
| `FEAT-031` P2P 直连 | `"wespeak.p2p.v1"` | `"WVP1"` | 候选地址交换与同步打洞协调 |

#### 通用协议约束
- **单条大小硬上限**：压缩 JSON 字符串严格 **≤ `1024 B`（`1 KiB`）**（含 `prime256v1` 签名后约 `380–520 B`），避免触及 TS3 命令缓冲与转义膨胀。
- **独立令牌桶与合并防刷屏预算**：
  - `wespeak.screen.v1` 独占令牌桶：**稳态 `2 条/秒`、突发 `4 条`**（远低于 TS3 默认 `virtualserver_antiflood_points_needed_command_block = 150` / `tick_reduce = 5`）。
  - 结合 `FEAT-029`（稳态保活约 `0.15 条/秒`）与 `FEAT-031`（仅建链期短促突发），三插件稳态合并控制面发包率控制在 **`< 1.5 条/秒/节点`**。
  - 遇到 `524`（`protocol.ErrClientIsFlooding`）时复用 `client/voice.go` 与 `internal/vlan/manager.go` 的退避范式：读取 `tsErr.FloodRetryAfter()`（钳制至 `[500 ms, 3000 ms]`），最多重试 3 次，并记录 `ctrlFlood524` 诊断计数。
- **强制自回显过滤与同频道校验**：
  - Phase 0 已证实 `CurrentChannel(0)` 广播 **4/4 会回显给发送端自身**，接收端必须在入口过滤 `invokerid == ownID || invokeruid == ownUID`。
  - 接收端必须通过 `Book` 镜像校验 `invokerid` 与 `invokeruid` 确系当前所在 `_vlan` 频道成员，且已在 `FEAT-029` 白名单内完成握手；非本频道、未握手或 UID 不匹配的指令直接丢弃。
- **身份签名绑定（`prime256v1`）**：
  - 对状态变更类信令（`share_start`、`share_stop`、`watch_start`、`watch_stop`）强制附加 `omega` 与 `sig`（64 B 原始 P-256 ECDSA 签名，Base64 RawURL 编码）。
  - 规范化摘要域分离前缀固定为 `"wespeak-screen-v1|ctrl-sig"`，逐字段长度前缀哈希绑定：`cid`、`invokeruid`、`op`、`sid`、`stream_id`、`preset`、`codec`、`w`、`h`、`fps`、`ts`；验证 `UIDFromOmega(omega) == invokeruid` 后验签。
  - 高频状态反馈（`req_idr`、`viewer_stats`、`quality_hint`）仅发往已完成 `FEAT-029` 签名握手的同频道白名单节点，按 `stream_id` + `Book` 同频道身份校验并受严格冷却节流保护。

#### 控制面消息定义

| `op` | `targetmode` | 签名 | 核心字段 | 说明与节流规则 |
| :--- | :--- | :---: | :--- | :--- |
| `share_start` | `CurrentChannel (0)` / 新入房单播 `Client (2)` | 必签 | `sid`（VLAN 会话 ID）, `stream_id`（`uint32` 随机非零流 ID）, `codec`（`"h264"`）, `preset`（`"low"\|"medium"\|"high"`）, `w`, `h`, `fps`, `src_kind`（`"display"\|"window"`）, `ts`, `omega`, `sig` | 发起共享、切换预设或检测到新 VLAN 对端上线时通告当前流元数据；客户端收到后仅在 UI 展示“可观看”，**不自动订阅** |
| `share_stop` | `CurrentChannel (0)` | 必签 | `sid`, `stream_id`, `reason`（`"user"\|"window_closed"\|"channel_left"\|"error"`）, `ts`, `omega`, `sig` | 停止共享、目标窗口关闭或离开 `_vlan` 频道时广播，接收端立即关闭舞台并释放解码器 |
| `watch_start` | `Client (2)`（单播给共享者） | 必签 | `sid`, `stream_id`, `ts`, `omega`, `sig` | 观看者点击「观看」后单播订阅；共享者校验白名单后将其加入 `viewers` 集合、启动/唤醒编码器并立即输出 1 个携带 SPS/PPS 的 IDR 关键帧 |
| `watch_stop` | `Client (2)`（单播给共享者） | 必签 | `sid`, `stream_id`, `ts`, `omega`, `sig` | 观看者退出观看或关闭独立窗口时发送；共享者立即移出 `viewers`；若 `len(viewers) == 0`，暂停编码并停止全部视频发包 |
| `req_idr` | `Client (2)`（单播给共享者） | 选签 | `sid`, `stream_id`, `last_frame`（最近完整帧号）, `reason`（`"loss"\|"decode_switch"\|"join"`）, `ts` | 丢片无法续解或观看端热切换软/硬解时请求关键帧；**PR #44 已调整观看端为单飞可取消并带退避冷却**（`450 ms × 3 → 1 s × 2 → 1.5 s`，解码恢复归零），**共享端全局聚合冷却 ≥ `400 ms`**；`share_start`/`share_stop`/`watch_start`/`watch_stop` 等关键状态信令已与 `ctrlLimit` 解耦，且观看端连续 `3 s` 未收视频包时按 `3 s / 6 s / 10 s` 退避补发签名 `watch_start` |
| `viewer_stats` | `Client (2)`（单播给共享者） | 选签 | `sid`, `stream_id`, `rx_fps`, `loss_pct`, `drop_frames`, `rtt_ms`, `dec_mode`（`"hw"\|"sw"`）, `ts` | 观看中每 `2 s` 上报一次（单观看者 ≤ `0.5 条/秒`），驱动共享端 AIMD 动态码率调节 |
| `quality_hint` | `Client (2)` 或 `CurrentChannel (0)` | 选签 | `sid`, `stream_id`, `preset`, `eff_w`, `eff_h`, `eff_fps`, `clamped`（`bool`）, `path`（`"whisper"\|"jumbo"\|"p2p"`）, `ts` | 共享端在通道切换（如 P2P 打通/回退）或动态降档后同步生效状态，供观看端更新简洁状态提示 |

#### 会话与生命周期清理时序

```mermaid
sequenceDiagram
    participant S as 共享者（Sharer）
    participant TS as TS3 服务端（plugincmd / Whisper）
    participant V as 观看者（Viewer）

    Note over S,V: 前置条件：双方同在 _vlan 频道且已完成 FEAT-029 签名握手与组密钥分发
    S->>TS: plugincmd("wespeak.screen.v1", share_start, CurrentChannel)
    TS-->>S: 自回显（直接过滤丢弃）
    TS-->>V: notifyplugincmd(share_start)
    Note over S: viewers=[] -> 编码器待机，0 视频发包
    Note over V: 频道条/成员行显示“正在共享屏幕”与「观看」按钮

    V->>TS: plugincmd("wespeak.screen.v1", watch_start, Client=S)
    TS-->>S: notifyplugincmd(watch_start)
    Note over S: 验签并校验 Book 同频道 -> viewers=[V] -> 唤醒编码器（若静止则重喂缓存末帧）
    S->>V: WVS1[IDR + SPS/PPS]（经 Whisper 定向组播或 P2P 直连）
    S->>V: WVS1[P-Frames...]（平滑 Pacing 发包）

    loop 观看期间（每 2 s）
        V->>TS: plugincmd("wespeak.screen.v1", viewer_stats, Client=S)
        TS-->>S: notifyplugincmd(viewer_stats)
    end

    alt 发生丢片或观看端切换软/硬解
        V->>TS: plugincmd("wespeak.screen.v1", req_idr, Client=S)
        TS-->>S: notifyplugincmd(req_idr)
        S->>V: WVS1[新 IDR + SPS/PPS]（800 ms 聚合节流）
    end

    alt 观看者退出 / 离开频道 / 断线
        V->>TS: plugincmd("wespeak.screen.v1", watch_stop, Client=S)
        Note over S: 或通过 notifyclientleftview / notifyclientmoved 立即清理
        Note over S: viewers=[] -> 暂停编码，0 视频发包
    end
```

---

### 3.2 媒体面：`WVS1` 帧封装、加密与分片设计

#### 为什么必须独立使用 `"WVS1"` 而非复用 `"WVL1"`？
核实 [internal/vlan/frame.go](../internal/vlan/frame.go) 现有设计后，`"WVL1"` 存在四项结构性限制，直接复用会引入协议破坏或性能瓶颈：
1. **`PayloadType` 2-bit 已全部占满**：`WVL1` 的 `FLG` 位 `2..3` 仅有 4 个枚举值（`0=IPv4`、`1=AppRelay`、`2=DataPing`、`3=DataPong`），没有剩余槽位承载视频/二期音频流。
2. **`MaxFragCount = 8` 远不足以承载 H.264 关键帧**：在标准 Whisper（`M=3`，每片 `446 B`）下，`WVL1` 单条消息硬上限仅 `8 × 446 = 3,568 B`；而一帧 720p/1080p H.264 IDR 关键帧通常为 `15–80 KiB`（需 `35–185` 片）。
3. **重组模型与防重放窗口不匹配**：`WVL1` 面向独立 IPv4 包（64-bit 滑窗、`MaxInFlightPerPeer = 16`），而实时 H.264 流需要帧级标识（`StreamID`、`FrameSeq`、`IsKeyFrame`、`TimestampMs`）以支持“新 IDR 到达立即淘汰旧残帧”、“丢 1 片即跳帧求 IDR”，且高帧率大关键帧突发需要更宽的 **256-bit** 防重放滑窗防止误杀乱序分片。
4. **跨传输层统一多路复用**：独立 4 字节魔数使 `client/voice.go` 的 `VoiceWhisper` 前置分流与 `FEAT-031` 单 UDP 套接字能够统一通过 `pkt[0:4]` 无歧义路由 `"WVL1"` / `"WVS1"` / `"WVP1"`。

#### `WVS1` 字节级帧头布局（Big-Endian，总封装开销 = `40 B`）

```text
外层明文 AAD 头（14 字节，受 AES-256-GCM 认证不可篡改）:
 0   1   2   3   4   5   6   7   8   9  10  11  12  13
+---+---+---+---+---+---+---+---+---+---+---+---+---+---+
| W | V | S | 1 |FLG|KID|   StreamID    |      Seq      |
+---+---+---+---+---+---+---+---+---+---+---+---+---+---+

密文载荷（AES-256-GCM 加密，紧随 14 B AAD 之后）:
 0   1   2   3   4   5   6   7   8   9  10 ...          +16 B
+---+---+---+---+---+---+---+---+---+---+---------------+---------+
|   FrameSeq    |  TimestampMs  |Idx|Cnt| VideoChunk... | GCM Tag |
+---+---+---+---+---+---+---+---+---+---+---------------+---------+
|<--------- 10 B 内层视频子头 --------->|<--- 分片载荷 -->|<--16 B-->|
```

- **外层明文 AAD 头（`14 B`）**：
  - `Magic`（4 B）：固定 `"WVS1"`（`0x57 0x56 0x53 0x31`）。
  - `FLG`（1 B）：
    - `bit 0..1`：协议版本（当前固定 `0x01`）。
    - `bit 2..3`：媒体类型（`0 = VideoH264`、`1 = Reserved`、`2 = AudioOpus（二期预留）`、`3 = WVS1MediaNACK（选择性 NACK 重传，PR #44）`）。
    - `bit 4`：`IsKeyFrame`（`1` 表示本分片属于 IDR 关键帧，允许接收端快速识别同步点）。
    - `bit 5`：`HasParamSets`（`1` 表示本帧首片前内联携带 Annex-B `SPS + PPS`）。
    - `bit 6`：`IsGroup`（当前固定 `1`，表示使用发送方组密钥派生密钥加密；`0` 预留给单播对偶密钥）。
    - `bit 7`：保留，须为 `0`（非零直接判畸形帧丢弃）。
  - `KID`（1 B）：`epoch & 0xFF`，用于密钥轮换宽限期（`EpochGrace = 10 s`）内快速定位当前或上一代密钥。
  - `StreamID`（4 B `uint32`）：与 `share_start` 宣告的 `stream_id` 一致；共享重启或切换来源时更换新值，接收端直接丢弃不匹配的旧流残留分片。
  - `Seq`（4 B `uint32`）：发送方在当前 `(epoch)` 下 `WVS1` 专属严格单调递增序号（从 `1` 起）。
- **内层加密视频子头（`10 B`）**：
  - `FrameSeq`（4 B `uint32`）：单调递增的视频帧序号（每编码完成一帧访问单元 +1）。
  - `TimestampMs`（4 B `uint32`）：相对 `share_start` 的采集时间戳（毫秒），用于平滑呈现及二期音画同步。
  - `FragIdx`（1 B `uint8`）：当前分片索引（`0 .. FragCnt-1`）。
  - `FragCnt`（1 B `uint8`）：本帧总分片数（`1 .. 255`，硬上限 `MaxVideoFragCount = 255`；超限时编码器自动提高 QP 压低单帧尺寸）。
- **AES-256-GCM Tag（`16 B`）**：校验整个 14 B 明文 AAD 与密文完整性。
- **最小合法帧长**：即使视频载荷为 0 字节，整包亦有 `14 + 10 + 16 = 40 B >= 26 B`（`vlan.MinFrameSize`），**永不触发 TS3 §4.6 的空帧语音结束（EOS）语义**。

#### 密钥派生、Nonce 唯一性与防重放（与 `FEAT-029` 零额外握手且完全域分离）
核实 [internal/vlan/crypto.go](../internal/vlan/crypto.go) 现有密码学模型：`FEAT-029` 已为每个发送方在每个 `epoch` 生成 32 字节随机 `ownGroupTX` 并经 X25519 对偶密钥加密（`gk_env`）安全下发给同频道白名单对端。`FEAT-030` **不增加额外密钥协商轮次**，直接从 `groupKeyRaw` 做 HKDF 域分离派生独立密钥：

```text
screenGroupKey = HKDF-SHA256(
    ikm  = groupKeyRaw,                                  // 32 B，来自 FEAT-029 ownGroupTX / peer curGroupRX
    salt = uint64_be(channelID) || uint32_be(epoch),     // 12 B，绑定频道与密钥纪元
    info = "wespeak-screen-v1|group|" + string(senderUID)
)
```

- **12 字节 GCM Nonce 布局**：`[purpose(1B = 0x05), 0x00, 0x00, 0x00, epoch(4B), Seq(4B)]`。
  - `purpose = 0x05`（`noncePurposeScreenGroup`）与 `FEAT-029` 已占用的 `0x01..0x04` 严格不重叠；且底层 AES-256 密钥已通过 HKDF 独立派生，形成**密钥 + Nonce 双重域分离**。
  - `Seq` 严格单调递增，达到 `RekeySeqThreshold = 1 << 31` 或到达 `FEAT-029` `DefaultRekeyInterval = 1 h` 时由 `vlan.Manager.RekeyAll` 自动推进 `epoch` 并轮换组密钥（旧密钥保留 `EpochGrace = 10 s`），**Nonce 永不复用**。
- **256-bit 滑动防重放窗口**：
  - 每个 `(senderUID, epoch)` 维护独立 `[4]uint64`（256-bit）滑动窗口；先做无副作用的 `Check(Seq)` 预检，仅在 AES-256-GCM 验签通过后再原子 `Commit(Seq)`。
  - 相比 `WVL1` 的 64-bit 窗口，256-bit 窗口可容忍单帧 100+ 分片突发期间的 UDP 乱序而不会误杀迟到分片，每对端内存开销仅 32 字节。
- **密钥即刻清零**：当 `OnPeerLeft`、`OnOwnChannelChanged`、`OnDisconnected` 或 `DisableVLAN` 发生时，同步 `clear(...)` 擦除所有 `screenGroupKey` 与接收重组缓冲。

#### SPS / PPS / IDR 携带策略与丢包恢复
- **Annex-B 统一格式**：编码输出均使用 4 字节起始码 `0x00 0x00 0x00 0x01`，严禁输出 B 帧（`B = 0`），解码序即显示序。
- **关键帧自包含**：编码器从首帧或 `MF_MT_MPEG_SEQUENCE_HEADER` 提取 `SPS`（NAL 7）与 `PPS`（NAL 8），每当输出 IDR 帧（NAL 5）时强制按 `[SPS][PPS][IDR]` 顺序拼接装入同一访问单元，并置 `FLG.IsKeyFrame = 1`、`FLG.HasParamSets = 1`。新加入或丢包恢复的观看者收到下一帧 IDR 即可零依赖立即起播。
- **选择性 NACK 重传与丢片不喂脏流（PR #44 已升级）**：
  - 数据面复用 `WVS1` `MediaType = 3`（`WVS1MediaNACK`，不占 `plugincmd`），共享端维护有限容量 FIFO 重传缓存（`512` 分片 / `2 MiB` / `900 ms` TTL），重传时使用新 `seq`/nonce 重封包并严格单播校验 `streamID` 与 `ss.viewers`；`Whisper` 重传限速 `120 pps`（突发 `24`），`P2P` 限速 `400 pps`（突发 `60`）。
  - 接收端每流最多缓存 `6` 个在途 `FrameSeq`（基础超时：`P2P 220 ms` / `Whisper 350 ms`，丢包期按 RTT 自适应放宽至最高 `900 ms`），总重组内存硬上限 **`2 MiB`**，配合 `10 ms` 乱序宽限（0% 丢包下 0 NACK / 0 RTX）与保序暂存队列。
  - 一旦收到更新且完整的 IDR 帧，立刻丢弃所有更早未完成帧并直接解码该 IDR；若重试耗尽（默认 6 轮）仍缺片或 `FrameSeq` 跳号：**严禁将残缺码流送入解码器**，置 `awaitingIDR = true` 并通过 `idrRetryTicker` 持续带退避发送 `req_idr`，直至下一完整 IDR 到来恢复渲染。

#### 传输通道分片预算精确核算
基于 [internal/packet/packet.go](../internal/packet/packet.go)（C2S 头 `13 B`、标准载荷上限 `487 B`）与 [voice/protocol/packet.go](../voice/protocol/packet.go)（`VoiceWhisper(NP=0)` 路由头 `5 + 2×M`）：

| 传输路径 | 单 UDP 线长上限 | 传输层路由/头开销 | 可用于 `WVS1` 整帧上限 | 减去 `40 B` `WVS1` 后单片视频净载荷 | 封装净效率 | 255 片理论最大单帧 |
| :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **`Whisper` 标准（`M=1` 观看者）** | `500 B` | `13 + 7 = 20 B` | `480 B` | **`440 B`** | `88.0%` | `109.6 KiB` |
| **`Whisper` 标准（`M=3` 满房观看）** | `500 B` | `13 + 11 = 24 B` | `476 B` | **`436 B`** | `87.2%` | `108.6 KiB` |
| **`Whisper -jumbo`（`M=1`，自建服）** | `1400 B` | `13 + 7 = 20 B` | `1380 B` | **`1340 B`** | `95.7%` | `333.7 KiB` |
| **`Whisper -jumbo`（`M=3`，自建服）** | `1400 B` | `13 + 11 = 24 B` | `1376 B` | **`1336 B`** | `95.4%` | `332.7 KiB` |
| **`FEAT-031` P2P 直连 UDP** | `1200 B`（安全路径 MTU） | `0 B`（无 TS3 头） | `1200 B` | **`1160 B`** | `96.7%` | `288.9 KiB` |

> [!NOTE]
> 上表中 S2C `VoiceWhisper` 头部仅 `11 + 5 = 16 B`，恒小于 C2S（`20–24 B`），因此发送端上行始终是分片尺寸瓶颈。在标准 `Whisper` 下通过编码器单帧上限（`maxIDR <= 48 KiB`，约 `110` 片）确保单帧分片远低于 `255` 上限且不会形成过长队头阻塞。

---

### 3.3 `WhisperDataPlane` 定向组播扩展与 `client/voice.go` 分流设计

#### 扩展 `internal/vlan` 新增定向组播与密钥共享钩子（最小侵入）
核实 [internal/vlan/manager.go](../internal/vlan/manager.go) 与 [internal/vlan/dataplane.go](../internal/vlan/dataplane.go)：
- 当前 `vlan.Manager` 仅暴露 `SendUnicast(target, ...)` 与 `SendBroadcast(...)`（发给全部已握手对端），尚未提供面向子集的定向组播能力。
- 同时已核实 `WhisperDataPlane.Send(targets, frame)` 仅校验 `len(frame) >= MinFrameSize (26)` 与 `len(frame) <= MaxPayload(targets)`，**并不硬编码校验 `"WVL1"` 魔数**，且通过 `transport.Client.SendDataWhisper` / `SendDataWhisperJumbo` 写入独立数据计数器（不污染 TS3 语音连接统计）。
- 因此只需在 `internal/vlan` 做三处克制扩展：
  1. **新增 `Manager.SendToTargets(targets []protocol.ClientId, pType PayloadType, payload []byte) error`**：将 `targets` 过滤为当前频道已握手白名单子集，复用 `ownGroupTX` 单次加密并调用 `dp.Send(validTargets, sealed)`；当 `len(validTargets) == 0` 时直接返回 `nil`（零发包）。（同步重构 `SendBroadcast` 复用同一核心路径。）
  2. **新增 `Manager.SendRawToTargets(targets []protocol.ClientId, frame []byte) error`（供 `WhisperScreenTransport` 调用）**：严格校验每个 `target` 均在当前频道已建立白名单中、校验 `len(frame) >= MinFrameSize` 且未超 `dp.MaxPayload(validTargets)`，复用底层 `WhisperDataPlane.Send(validTargets, frame)` 将已加密的 `WVS1` 帧以单次上行 `VoiceWhisper(NP=0)` 仅发给观看者列表；`len(validTargets) == 0` 时 0 发包。
  3. **新增只读组密钥派生接口（`GroupCryptoProvider`）**：暴露当前 `channelID`、`ownEpoch`、通过 HKDF 派生的发送端 `screenGroupKey`（不直接暴露 `ownGroupTX.raw` 明文给外部）以及按 `(fromClientID, keyID)` 查询对端当前/宽限期内 `screenGroupKey` 的能力，并挂接 `OnPeerLeft` / `OnRekey` / `OnSessionReset` 生命周期回调。

#### `client/voice.go` 与 `client/client.go` 魔数前置分流
为了与真语音路径及 `FEAT-029` 彻底隔离，仅需两处最小改动：
1. **[client/voice.go](../client/voice.go) `handleVoicePacket`**：
   ```go
   if pkt.Type == packet.TypeVoiceWhisper {
       if c.tryConsumeVLANWhisper(pkt.Payload, pkt.ReceivedAt) {
           return // "WVL1" 且发送方在当前频道 VLAN 白名单内
       }
       if c.tryConsumeScreenWhisper(pkt.Payload, pkt.ReceivedAt) {
           return // "WVS1" 且发送方在当前频道 VLAN 白名单内
       }
       if rawFn != nil && rawFn(pkt) {
           return
       }
   }
   ```
   - 非 `"WVL1"` 且非 `"WVS1"`，或发送方不在当前频道白名单内的包直接落入原 `v.HandleIncomingVoice`，**零影响正常语音通话与密语**。
   - 屏幕共享未激活且无活跃接收流时，仅多一次 `atomic.Bool` 快速判空，热路径近零开销。
2. **[client/client.go](../client/client.go) `IsNonVoiceWhisper` 与 `PluginCommand` 分发**：
   - `IsNonVoiceWhisper` 回调由 `return c.isVLANWhisper(s2cPayload)` 扩展为 `return c.isVLANWhisper(s2cPayload) || c.isScreenWhisper(s2cPayload)`，确保 `transport` 层不会将 `"WVS1"` 视频包误计入语音接收统计/语音丢包率。
   - `case *protocol.PluginCommand:` 除分发给 `c.handleVLANPluginCommand` 外，按 `m.Name == "wespeak.screen.v1"` 分发给 `c.handleScreenPluginCommand(m, time.Now())`（未来 `FEAT-031` 同理按 `"wespeak.p2p.v1"` 分发）。

---

## 4. Windows 捕获、H.264 编解码与渲染技术细则

### 4.1 `mygo/plugins/screencapture` 集成细则（已核实 `v1.0.0-beta.16` 源码）

通过核实 `mygo@v1.0.0-beta.16` 源码（`plugins/screencapture/screencapture.go` 与 `capture_windows.go`），已确认以下真实行为约束并据此设计适配层：

| 维度 | `mygo@v1.0.0-beta.16` 已核实实现行为 | `FEAT-030` 适配与工程对策 |
| :--- | :--- | :--- |
| **底层接口与版本** | `Windows.Graphics.Capture`（WGC），纯 Go COM vtable，要求 **Windows 10 1903+**；`HideCursor` 需 **Windows 10 2004+**（`IGraphicsCaptureSession2`） | 启动前捕获 `errors.ErrUnsupported`，向用户提示需要 Windows 10 1903 及以上版本 |
| **来源列举** | 显示器：`mygo.Screen.Displays()` → `DisplaySource(d.ID)`；窗口：`screencapture.Windows(ctx)` → `w.Source()`（按 Z 序过滤隐藏/Cloaked/工具窗口） | UI 来源选择器分为「屏幕」与「应用窗口」两栏；窗口列表每次打开弹窗刷新，过滤空标题窗口 |
| **捕获黄框限制** | **`Options` 仅暴露 `FrameRate int` 与 `HideCursor bool`，未暴露 `IGraphicsCaptureSession3.put_IsBorderRequired`** | Windows 将在被捕获的显示器/窗口边缘绘制系统黄色提示框；文档与用户提示如实说明该系统限制，将其作为额外的防误共享视觉提示（后续若上游 `mygo` 暴露或二期自研 D3D11 零拷贝采集管线再可选关闭） |
| **输出像素格式与背压** | WGC D3D11 `BGRA` 纹理 → Staging 纹理读回 → `Recording.deliver` 在 Go 侧转为新分配的 `*image.RGBA`（sRGB 物理像素），经 `frameBuffer = 2` 通道交付，消费落后时自动丢弃最旧等待帧 | 预处理阶段直接消费 `*image.RGBA`，采用**单趟融合算法（面积/双线性缩放 + RGBA→NV12 BT.709 限幅范围）**写入复用的双缓冲 NV12 内存，避免二次分配缩放后的中间 RGBA 大图；宽高强制向下对齐至偶数（4:2:0 硬约束） |
| **事件驱动与静态画面** | 仅在屏幕像素变化且距上一帧 ≥ `interval * 7/8` 时产帧；**静止画面 0 帧输出** | ① 静止期间编码器与发送端零消耗；② 预处理层保留**最近 1 帧 NV12 副本**（720p 仅 ~1.38 MiB），当新观看者发来 `watch_start` 或收到 `req_idr` 而当前屏幕静止超过 `150 ms` 时，自动重喂该缓存帧并强制 IDR，确保新观众 `< 200 ms` 看到静态代码/文档 |
| **窗口尺寸与 DPI 变化** | WGC 回调检测到 `ContentSize != poolW/poolH` 时重建 `FramePool` 并跳过该帧，下一帧以新物理像素尺寸到达（4K 200% DPI 屏输出 `3840×2160`） | 按预设上限等比缩放并居中等比填充（Letterbox）至偶数目标尺寸；当窗口宽高比发生显著变化（如横屏拖为窄竖窗）时平滑防抖 `300 ms` 后重建编码器输出尺寸并广播新 `quality_hint` |
| **窗口最小化与关闭** | ① 窗口被遮挡仍可正常捕获，但**最小化时不产帧**（通道保持打开）；② 窗口被关闭时 `IsWindow` 返回 0，调用 `rec.end(nil)` 关闭 `rec.Frames()` 且 **`rec.Err() == nil`** | ① 共享期间仅靠 `rec.Frames()` 通道关闭检测结束——即使 `rec.Err() == nil` 且非主动 `Stop()`，也须识别为“共享窗口已关闭”，立即广播 `share_stop(reason="window_closed")` 并弹出友好提示；② 窗口最小化（`IsIconic(hwnd)` 为真）时挂起静止状态提示“共享窗口已最小化，恢复窗口后继续”，不误报采集故障 |

> [!TIP]
> **性能演进预留**：在 `mygo@v1.0.0-beta.16` 现行实现中，4K 屏以 30 fps 捕获时 `capture_windows.go` 的 CPU 读回与 BGRA→RGBA 拷贝每次约 `33 MiB`。Phase 0 将实测 1080p/4K 下的采集+预处理 CPU 占比；若未来在 `FEAT-031` P2P 4K→1080p@30fps 游戏场景下成为瓶颈，可在 `internal/screenshare/capture_d3d11_windows.go` 中引入直通 WGC `ID3D11Texture2D` → `ID3D11VideoProcessor`（GPU 硬件缩放 + BGRA→NV12）→ D3D11 硬件编码 MFT 的全 GPU 零拷贝通路，对上层 `Encoder` / `WVS1` 接口完全透明。

---

### 4.2 Windows Media Foundation H.264 MFT 零 CGO 方案

#### 4.2.1 COM 线程与生命周期规范
- **零 CGO 加载**：通过 `golang.org/x/sys/windows.NewLazySystemDLL` 加载系统目录 `mfplat.dll`、`mf.dll`、`d3d11.dll`、`dxgi.dll`、`ole32.dll`；全部 CLSID / IID / `CODECAPI_*` / `MF_MT_*` GUID 常量直接以 Go 结构体声明，经 COM vtable 偏移 + `syscall.SyscallN` 调用。
- **独立 MTA 专线程**：
  - 每个编码器实例与每个解码器实例各自独占一条 `runtime.LockOSThread()` 协程，线程启动后执行 `CoInitializeEx(0, COINIT_MULTITHREADED)`（若返回 `RPC_E_CHANGED_MODE` 容忍继续）及引用计数的 `MFStartup(MF_VERSION, MFSTARTUP_LITE)`，退出时按逆序释放全部 COM 对象、`MFShutdown()` 与 `CoUninitialize()`。
  - **严禁**在 `mygo` 主 UI 线程或无锁线程绑定的普通 goroutine 中直接调用 COM / MF 接口。

#### 4.2.2 编码器与解码器 MFT 枚举及绑定策略

| 角色 | 后端类型 | Windows MFT 激活方式 | D3D11 绑定与异步模式 | 说明 |
| :--- | :--- | :--- | :--- | :--- |
| **编码器（优先）** | **硬件编码**（NVENC / QuickSync / AMF） | `MFTEnumEx(MFT_CATEGORY_VIDEO_ENCODER, MFT_ENUM_FLAG_HARDWARE \| MFT_ENUM_FLAG_SORTANDFILTER, NV12 -> H264)` | 创建带 `D3D11_CREATE_DEVICE_VIDEO_SUPPORT` 与 `ID3D11Multithread(TRUE)` 的 `ID3D11Device` → `MFCreateDXGIDeviceManager` → `MFT_MESSAGE_SET_D3D_MANAGER`；若 `MF_TRANSFORM_ASYNC == 1` 则先置 `MF_TRANSFORM_ASYNC_UNLOCK = 1` 并运行 `IMFMediaEventGenerator` 事件循环（`METransformNeedInput` / `METransformHaveOutput`） | 失败时**静默回退**微软软件编码 MFT（不弹窗打扰用户） |
| **编码器（回退）** | **微软内置软件编码** | 直接 `CoCreateInstance(CLSID_CMSH264EncoderMFT)`（`{6CA50344-051A-4DED-9779-A43305165E35}`） | 同步 MFT（`ProcessInput` / `ProcessOutput`），不绑定 D3D 管理器 | 规避用户电脑上残留的损坏第三方编解码包 |
| **解码器（硬解）** | **D3D11VA / DXVA2 硬件解码** | 首选微软内置 `CLSID_CMSH264DecoderMFT`（`{62CE7E72-4C71-4D20-B15D-452831A87D9D}`）**开启 D3D11 加速**（检查 `MF_SA_D3D11_AWARE == 1`，注入 `IMFDXGIDeviceManager` 并置 `CODECAPI_AVDecVideoAcceleration_H264 = 1`）；若不支持再尝试 `MFTEnumEx(MFT_ENUM_FLAG_HARDWARE)` 厂商硬解 MFT | 复用独立 `ID3D11Device` + `IMFDXGIDeviceManager`；解码输出 `IMFDXGIBuffer` → `ID3D11Texture2D` → `CopySubresourceRegion` 至可复用 `D3D11_USAGE_STAGING` NV12 纹理 → `Map` 拷贝至三缓冲 `YUVFrame` 后立即 `Unmap` | 通用兼容 NVIDIA / Intel / AMD 核显与独显 |
| **解码器（软解）** | **微软内置软件解码** | 直接 `CoCreateInstance(CLSID_CMSH264DecoderMFT)`，**显式置 `CODECAPI_AVDecVideoAcceleration_H264 = 0` 且绝不发送 `MFT_MESSAGE_SET_D3D_MANAGER`** | 纯 CPU 同步 MFT，输出系统内存 NV12 缓冲（`IMF2DBuffer` 或 `IMFMediaBuffer`） | 防止 Windows 内置解码器在“强制软解”模式下暗中回启 DXVA 硬件加速 |
| **兜底（Windows N/KN）** | **可选签名钉扎 `openh264`** | 仅当检测到 `REGDB_E_CLASSNOTREG`（`0x80040154`）或 `MFStartup` 缺组件时启用；通过 `purego` 绑定用户提供且经校验的官方 Cisco `openh264` DLL | 纯 CPU I420 输入/输出（`UpdateYUV` 原生支持 `ui.I420`） | 严格复刻 [wintun_windows.go](../internal/vlan/wintun_windows.go) 的 `WinVerifyTrustEx` + SHA-256 钉扎 + `LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR \| LOAD_LIBRARY_SEARCH_SYSTEM32` 范式，绝不自动下载未签名二进制、绝不入库第三方 DLL |

#### 4.2.3 编码器关键 `ICodecAPI` 与媒体类型配置
- **输入格式**：`MFVideoFormat_NV12`，`MF_MT_INTERLACE_MODE = MFVideoInterlace_Progressive`，`MF_MT_YUV_MATRIX = MFVideoTransferMatrix_BT709`，`MF_MT_VIDEO_NOMINAL_RANGE = MFNominalRange_16_235`（与 `ui.YUVImage{Format: ui.NV12, Matrix: ui.BT709, FullRange: false}` 精确一致，消除色偏与灰蒙感）。
- **输出格式**：`MFVideoFormat_H264`，`MF_MT_MPEG2_PROFILE = eAVEncH264VProfile_Main`（老旧 HMFT 不支持时降级为 `Base`），`MF_MT_AVG_BITRATE` 与 `MF_MT_FRAME_RATE` 按三档预设及当前通道动态设定。
- **核心低延迟 `ICodecAPI` 属性**：
  - `CODECAPI_AVLowLatencyMode = TRUE`：关闭编码器内部多帧前瞻缓冲，端到端编码延迟压至 1 帧以内。
  - `CODECAPI_AVEncMPVDefaultBPictureCount = 0`：禁用 B 帧，避免解码重排延迟与丢包雪崩。
  - `CODECAPI_AVEncCommonRateControlMode`：`Whisper` 路径统一采用 CBR（`BufferMs = 250`）抑制码率尖峰，`P2P` 直连保持 `PeakConstrainedVBR`（`BufferMs = 350`）；`SetBitrate` 同步调整 `CODECAPI_AVEncCommonBufferSize`（PR #44）。
  - `CODECAPI_AVEncMPVGOPSize`：PR #44 已统一缩短至 **`2.0–2.5 s`**（Whisper `low` 25 / `med/high` 30 帧；Jumbo `low` 30 / `med/high` 40 帧；P2P `low` 30 / `med` 48 / `high` 60 帧），加快丢包后恢复速度。
  - `CODECAPI_AVEncH264CABACEnable = TRUE`（Main Profile 下启用，对代码/文字锐利边缘节省约 10–15% 码率）。
  - `CODECAPI_AVEncVideoForceKeyFrame = 1`：响应新观看者加入、软/硬解热切换与 `req_idr`（经 400 ms 全局聚合节流）。
  - 运行期调码率直接调用 `ICodecAPI::SetValue(CODECAPI_AVEncCommonMeanBitRate, ...)`，不中断流；仅在分辨率切换时重建 MFT。
- **SPS / PPS 提取与 Annex-B 重注**：
  - 对每个编码输出 `IMFSample`，扫描 NAL 单元起始码（支持 3 字节 `0x000001` 与 4 字节 `0x00000001` 并规范化为 4 字节）。
  - 缓存最新 `SPS`（type `7`）与 `PPS`（type `8`）；若某次 IDR（type `5`）输出未自动携带 SPS/PPS（部分硬件 MFT 仅在首帧或 `MF_MT_MPEG_SEQUENCE_HEADER` 中给出），由封装器在内存前置拼接 `[SPS][PPS]` 后再切片封装 `WVS1`。

#### 4.2.4 解码器 NV12 Stride、对齐高度与裁切处理（防绿边与防 Panic）
Windows 硬件与软件 H.264 MFT 解码输出存在以下真实陷阱，解码封装必须严格处理：
1. **流变化重协商**：`ProcessOutput` 返回 `MF_E_TRANSFORM_STREAM_CHANGE` 时，重新遍历 `GetOutputAvailableType` 选择 `MFVideoFormat_NV12` 并调用 `SetOutputType`，再读取实际输出媒体属性。
2. **16 像素宏块对齐与显示裁切**：
   - `MF_MT_FRAME_SIZE` 给出的是解码表面**对齐尺寸** `(codedW, codedH)`（例如 1080p 常为 `1920×1088`），其 UV 平面起始偏移位于 **`stride × codedH`** 而非 `stride × 1080`！
   - 必须读取 `MF_MT_MINIMUM_DISPLAY_APERTURE`（缺失时回退 `MF_MT_GEOMETRIC_APERTURE`，再回退 `codedW × codedH`）获取真实可视裁切区域 `(cropX, cropY, visW, visH)`，按 `visW × visH` 拷贝有效像素，彻底消除底部 8 像素绿边/花边。
3. **行跨距（Stride）解析**：
   - 优先对 `IMFMediaBuffer` 执行 `QueryInterface(IID_IMF2DBuffer)` 并调用 `Lock2D(&pbScanline0, &lPitch)` 获取权威步长；若仅支持 `IMFMediaBuffer::Lock`，则读取 `MF_MT_DEFAULT_STRIDE`（注意转换为有符号 `int32` 并取绝对值）。
   - 拷贝进三缓冲 `YUVFrame` 时统一采用紧凑偶数步长（`yStride = visW`，`uvStride = 2 * ((visW + 1) / 2)`），保证 `uvStride % 2 == 0` 永远成立。

#### 4.2.5 观看端软解 / 硬解手动切换与自动回退状态机

```mermaid
stateDiagram-v2
    [*] --> Idle
    Idle --> InitHW : 开始观看（模式 = 自动 或 硬解）
    Idle --> InitSW : 开始观看（模式 = 软解）

    InitHW --> RunningHW : D3D11VA/DXVA2 初始化成功
    InitHW --> InitSW : 初始化失败且为自动模式 -> 静默回退软解并标示实际后端
    InitHW --> ErrorHW : 初始化失败且为手动硬解 -> 明确报错并提示可切回软解

    InitSW --> RunningSW : CMSH264DecoderMFT 或钉扎 openh264 初始化成功
    InitSW --> ErrorSW : Windows N/KN 缺媒体组件且未配置 openh264

    RunningHW --> ReinitSW : 用户手动切换为软解
    RunningHW --> InitSW : 运行期显卡异常或连续3帧错误（自动）-> 静默回退软解并请求 IDR
    RunningHW --> ErrorHW : 运行期显卡异常或连续3帧错误（手动硬解）-> 报错并提示切回软解

    RunningSW --> ReinitHW : 用户手动切换为硬解或自动
    ErrorHW --> ReinitSW : 用户点击「切换为软解」

    ReinitSW --> InitSW : 释放旧解码器 + 保留末帧防黑屏 + 发送 req_idr
    ReinitHW --> InitHW : 释放旧解码器 + 保留末帧防黑屏 + 发送 req_idr

    RunningHW --> Idle : 停止观看 / 共享结束 / 离开频道
    RunningSW --> Idle : 停止观看 / 共享结束 / 离开频道
    ErrorHW --> Idle : 停止观看 / 离开频道
    ErrorSW --> Idle : 停止观看 / 离开频道
```

---

### 4.3 渲染与 UI 线程安全（基于 `mygo` `ui.Bitmap.UpdateYUV`）

核实 `mygo@v1.0.0-beta.16/ui/yuv.go` 后，确认 `Bitmap.UpdateYUV(*ui.YUVImage)` 有四项必须严格遵守的硬约束：
1. **零拷贝切片所有权约束**：`UpdateYUV` 直接持有调用方传入的 `NV12` `Planes[0]` / `Planes[1]` 切片直至**下一次 `UpdateYUV` 调用**（不拷贝内存）。因此解码线程严禁复用仍在显示的缓冲区！
2. **主线程调用约束**：必须在 `mygo` 主 UI 线程调用（复用 [cmd/ts3gui/main.go](../cmd/ts3gui/main.go) 的 `st.Dispatch` → `win.Update(fn)`）。
3. **Panic 防护约束**：`Width <= 0 || Height <= 0`、平面字节不足、未知 `Matrix`/`Format`，或 **`NV12` 下 `Strides[1] % 2 != 0`** 都会直接 `panic`。
4. **GPU 缩放特性**：`UpdateYUV` 由 GPU 采样器直接完成 YUV→RGB 与缩放，不生成多级缩小拷贝，CPU 转换成本为 **0**。

#### 三缓冲零冲突帧队列与跨层投递方案
- **三缓冲槽位（`[3]YUVFrame`）**：
  - `slotDisplayed`：当前正被 `ui.Bitmap` 持有的帧（UI 线程只读，解码线程严禁写入）。
  - `slotPending`：解码线程最新完成的待呈现帧（若 UI 尚未消费完上一帧而新帧已解码完成，解码线程直接覆盖 `slotPending`——**丢旧帧保新帧**，杜绝渲染积压导致延迟雪球）。
  - `slotDecoding`：解码线程正在拷贝写入的独占缓冲区。
  - 当 UI 线程执行 `st.Dispatch` 回调时，原子交换 `slotPending ↔ slotDisplayed`，先做参数合法性校验，再调用 `bmp.UpdateYUV(&slotDisplayed.YUV)` 并触发画面重绘；原 `slotDisplayed` 立即安全归还给解码线程。
- **不违反 `service/contract_test.go` 的高频视频帧通道**：
  - 核实 [service/app.go](../service/app.go)（第 61 行架构注释）与 [service/contract_test.go](../service/contract_test.go)（`TestMyGoBindingContractAndZeroInternalTypeLeak`）：`ScreenShareService` 仅暴露纯 JSON 可序列化的控制类 RPC 方法 `Method(ctx, ReqStruct) (RespStruct, error)`，绝不通过 JSON 事件总线传递数十 MB/s 的原始视频像素。
  - 遵循 `*service.App` 既有范式（事件订阅与生命周期钩子挂在 `*service.App` 上），在 `*service.App` 新增 Go 侧低开销回调 `SubscribeScreenFrames(fn func(service.ScreenYUVFrame)) func()`，其中 `ScreenYUVFrame` 为纯 `service` 包值类型（仅含 `OwnerClientID`、`StreamID`、`Format`、`Width`、`Height`、`Planes`、`Strides`、`Matrix`、`FullRange`、`Release func()`），同时满足 `TestGUIConsumesOnlyServicePackage` 与 `TestMyGoBindingContractAndZeroInternalTypeLeak` 两项门禁。
- **舞台布局（默认内嵌 + 一键独立窗口）**：
  - **默认形态**：在 [chat_stage.go](../internal/gui/components/chat_stage.go) 的 `VLANChannelStrip` 与 `chatTabBar` 之间挂载**可折叠/可调节高度的屏幕共享舞台区**，看代码讨论时可同步阅读与发送聊天消息，收起后仅保留一行紧凑提示条。
  - **独立窗口形态**：点击舞台工具栏「独立窗口」时，调用 `mygo.NewWindow`（遵循 [cmd/ts3gui/main.go](../cmd/ts3gui/main.go) 窗口管理模式）打开独立原生观看窗口，支持自由缩放、全屏与多显示器拖放；关闭独立窗口时自动停止独立渲染（可选择返回内嵌舞台或退出观看）。

---

## 5. 极简交互、三档预设矩阵与流控共存

### 5.1 `低 / 中 / 高` 三档预设矩阵（内部按通道自动钳制）

用户界面**仅提供 `低` / `中` / `高` 三个预设按钮**，完全隐藏码率、帧率、分辨率、GOP、MTU、QP 等专业调优参数。内部根据实际传输通道自动映射并钳制参数（基于 `FEAT-029` Phase 0–3 实测吞吐：`Whisper` 标准 `200 KB/s`、`Whisper -jumbo` `320 KB/s`）：

| 用户预设 | 适用场景 | `Whisper` 标准通道（≤ `500 B`，`436 B`/片） | `Whisper -jumbo` 自建服（≤ `1400 B`，`1336 B`/片） | `FEAT-031` P2P 直连（≤ `1200 B`，`1160 B`/片） |
| :--- | :--- | :--- | :--- | :--- |
| **`低`**（流畅省流） | 看代码 / 文档 / 浏览器，或同时玩 VLAN 联机游戏 | `1280×720 @ 10 fps`<br>目标 `350 kbps`（峰值 `500 kbps`）<br>GOP `4 s` · 均速 `~100 pps` | `1280×720 @ 12 fps`<br>目标 `450 kbps`（峰值 `650 kbps`）<br>GOP `4 s` · 均速 `~45 pps` | `1280×720 @ 15 fps`<br>目标 `500 kbps`（峰值 `800 kbps`）<br>GOP `3 s` · 均速 `~55 pps` |
| **`中`**（均衡推荐） | 日常演示 / 网页滚动 / 轻度动态画面 | `1280×720 @ 15 fps`<br>目标 `750 kbps`（峰值 `1.0 Mbps`）<br>GOP `4 s` · 均速 `~215 pps` | `1280×720 @ 20 fps`<br>目标 `950 kbps`（峰值 `1.3 Mbps`）<br>GOP `3 s` · 均速 `~90 pps` | `1280×720 @ 24 fps`<br>目标 `1.5 Mbps`（峰值 `2.2 Mbps`）<br>GOP `3 s` · 均速 `~160 pps` |
| **`高`**（高清高帧） | 清晰小字代码 / 实时游戏画面 | **自动钳制至「中」档上限**<br>（`1280×720 @ 15 fps`，`750 kbps`）<br>UI 提示：**“直连后解锁高画质”** | **自动钳制至大包上限**<br>（`1600×900 @ 20 fps`，目标 `1.2 Mbps` / 峰值 `1.6 Mbps`，`~115 pps`）<br>UI 提示：**“直连后解锁完整高画质”** | **完整解锁**<br>`1920×1080 @ 30 fps`<br>目标 `3.5 Mbps`（峰值 `5.0 Mbps`）<br>GOP `2 s` · 均速 `~377 pps` |

> [!IMPORTANT]
> **分辨率与小字清晰度策略**：当源显示器分辨率低于预设上限（例如 720p 窗口）时绝不放大，按原始偶数尺寸直出；当源为 4K/2K 屏幕时保持原始宽高比等比缩放，不裁切、不拉伸，确保代码编辑器文字边缘清晰。

### 5.2 发送端平滑发包（Pacing）、AIMD 动态降档与流量共存

1. **发送端微间隔平滑发包（Pacer）**：
   - 严禁将单帧 IDR 的 60–150 个分片在 `1 ms` 内一次性倾泻到 UDP 套接字，否则极易触发路由器/NAT 队尾丢包或 `ts3server` `max packet cache size` 告警。
   - Pacer 将每帧分片均匀摊分在 `min(frameInterval * 0.75, 40 ms)` 时间窗内，按 `2–5 ms` 节拍小批吐出（每拍 `2–6` 包），严格受当前路径令牌桶约束。
2. **基于 `viewer_stats` 的 AIMD 闭环调速**：
   - 共享端每 2 秒汇总活跃观看者的最差丢包率 `maxLossPct` 与残帧数 `maxDropFrames`：
     - **拥塞降档**：`maxLossPct >= 5%` 或 `maxDropFrames >= 2` → 目标码率乘性下降 `× 0.75`（下探至保底 `200 kbps`），持续 2 个周期拥塞时步降帧率（`30 → 20 → 15 → 10 fps`）。
     - **平稳回升**：连续 3 个周期（6 s）`maxLossPct < 1%` 且 `maxDropFrames == 0` → 目标码率加性回升 `+ 10%` 直至当前预设上限。
3. **与 `FEAT-029` VLAN 及真语音的共存仲裁**：
   - **真语音绝对优先**：真语音通道（约 `50 pps`、`6–12 KB/s`）与屏幕共享独立排队，屏幕共享的 `Whisper` 发送预算与 `FEAT-029` 共享总天花板：标准 `Whisper` 下 `VLAN + Screen` 合计不超过 **`350 pps` / `180 KB/s`**（`-jumbo` 下不超过 **`300 pps` / `280 KB/s`**），远低于 Phase 0 实测健康的 `500 pps / 233 KB/s` 边界。
   - **联动让路**：当检测到 `FEAT-029` VLAN 数据流量持续活跃（例如联机游戏跑图时 `VLAN TX+RX > 100 KB/s` 且仍走 `Whisper` 通道），屏幕共享自动将 `Whisper` 侧视频上限暂让至 `<= 450 kbps`（约 `120 pps`），保障游戏延迟不恶化；一旦 `FEAT-031` P2P 直连打通，两者均不再受 TS3 服务端 PPS 约束。

### 5.3 极简 UI 控件清单与无黑话合规守卫

为确保严格通过 [cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go) 中的 `TestNoTechnicalJargonInUserFacingUI` 及 `TestNoUnorderedMapIterationInUIViews`：
- **严禁出现在用户可见字符串中的术语**：`H.264`、`Annex-B`、`MFT`、`NV12`、`I420`、`D3D11`、`DXVA2`、`GOP`、`IDR`、`MTU`、`QP`、`NP=0`、`WVS1`、`WVL1`、`WASAPI`、`P2P NAT` 等内部协议/编解码名词。
- **用户可见控件清单**：

| 界面位置 | 控件 / 状态元素 | 说明与合规文案示例 |
| :--- | :--- | :--- |
| **`VLANChannelStrip`**（[vlan_strip.go](../internal/gui/components/vlan_strip.go)） | ①「共享屏幕」/「停止共享」按钮<br>② 他人共享提醒条（「XXX 正在共享屏幕」+「观看」） | 只要 `VLANStatus.Enabled == true` 且在 `_vlan` 频道即可操作，**即使 `vlanTUNNotRunning`（未启动虚拟网卡/非管理员）也完整可用** |
| **频道树成员行**（[channel_tree.go](../internal/gui/components/channel_tree.go)） | 共享中成员旁显示小徽标「共享中」，右键菜单增加「观看屏幕」 | 列表排序沿用确定性有序切片，不遍历无序 map |
| **发起共享弹窗** | ① 来源选择（`整个屏幕` / `应用窗口` +「刷新列表」）<br>② 画质三选一分段控件（`低` / `中` / `高`）<br>③ 可选勾选项「隐藏鼠标指针」<br>④ 简洁提示行（兼容通道选「高」时显示：“直连后解锁高画质”）<br>⑤「开始共享」按钮 | 每次显式选择来源并点击确认，绝不自动开播 |
| **观看端舞台区**（[chat_stage.go](../internal/gui/components/chat_stage.go) / 独立窗口） | ① 顶部极简工具栏：共享者昵称、通道胶囊（`直连` / `兼容通道`）、画质状态（如 `720p · 15 帧`）<br>② 解码方式三选一：**`自动`** / **`硬解`** / **`软解`**（旁注实际状态如 `当前：硬解` 或 `当前：软解`）<br>③ 视图按钮：`适应窗口` / `原始比例`、`独立窗口`、`收起`、`退出观看`<br>④ 硬解失败错误态：提示“当前设备无法使用硬解，可切换为软解继续观看” + 一键「切换为软解」按钮 | 共享者本人同样可在共享状态栏热切换 `低 / 中 / 高` 预设与「停止共享」 |

---

## 6. 仓库集成方案与编译/契约边界

### 6.1 新增包 `internal/screenshare/` 模块规划

所有文件统一标记 `//go:build !android && !ios`（Windows 专有实现进一步限定 `//go:build windows && (amd64 || arm64)`，其余桌面平台提供清晰 stub）：

| 文件 | Build Tag | 核心职责 |
| :--- | :--- | :--- |
| `protocol.go` | `!android && !ios` | `wespeak.screen.v1` JSON 信令编解码、≤ `1 KiB` 校验、`prime256v1` 摘要签名/验签、预设常量定义 |
| `frame.go` | `!android && !ios` | `WVS1` 14 B AAD + 10 B 内层视频子头编解码、分片器（`<= 255` 片）、帧级重组器（`4` 在途帧 / `2 MiB` 上限 / 新 IDR 淘汰旧残帧）、256-bit 防重放滑窗 |
| `crypto.go` | `!android && !ios` | 基于 `FEAT-029` 组密钥的 HKDF-SHA256 `screenGroupKey` 派生、AES-256-GCM 封装/解封（Nonce `purpose=0x05`）与密钥清零 |
| `transport.go` | `!android && !ios` | `ScreenTransport` 接口、`WhisperScreenTransport` 实现、Pacer 平滑发送器、AIMD 拥塞控制器 |
| `codec.go` | `!android && !ios` | 跨平台 `Encoder` / `Decoder` / `Capturer` 抽象接口、`DecodeMode`（`Auto` / `Hardware` / `Software`）状态机、SPS/PPS Annex-B 解析与重注器 |
| `yuv_convert.go` | `!android && !ios` | 纯 Go 单趟融合缩放 + RGBA→NV12（BT.709 限幅范围）转换器与三缓冲 `YUVFrame` 池 |
| `nack.go` | `!android && !ios` | `WVS1MediaNACK`（`MediaType=3`）编解码、有界 FIFO 重传缓存（`512` 片 / `2 MiB` / `900 ms` TTL）与自适应重组超时（PR #44） |
| `nack_test.go` & `weaknet_test.go` | `!android && !ios` | NACK 编解码/安全/限速/30% 丢包及弱网保活、关键信令解耦、防乱序与静默续订回归测试（PR #44） |
| `manager.go` | `!android && !ios` | 会话协调器：共享/观看状态机、0 观看者零发包闸门、静态末帧缓存、异步发送 pacing worker、新入房重广播、切频道/离房/断线全量清理、`WVS1` 独立 TX/RX 计数与静默续订自愈 |
| `capture_mygo.go` | `windows && (amd64 || arm64)` | 封装 `mygo/plugins/screencapture`（枚举显示器/窗口、`Record()`、窗口关闭/最小化/尺寸变化处理） |
| `mf_com_windows.go` | `windows && (amd64 || arm64)` | 零 CGO Windows Media Foundation & D3D11 COM vtable 绑定、GUID 常量、`MFStartup`/`IMFDXGIDeviceManager` 辅助 |
| `mf_encoder_windows.go` | `windows && (amd64 || arm64)` | 专线程 MTA H.264 编码器：优先 `MFT_ENUM_FLAG_HARDWARE`（含异步事件循环），失败静默回退 `CLSID_CMSH264EncoderMFT` |
| `mf_decoder_windows.go` | `windows && (amd64 || arm64)` | 专线程 MTA H.264 解码器：`CLSID_CMSH264DecoderMFT`（D3D11VA 硬解 vs `CODECAPI_AVDecVideoAcceleration_H264=0` 纯软解）、`MF_E_TRANSFORM_STREAM_CHANGE`、`MF_MT_MINIMUM_DISPLAY_APERTURE` 与 Staging 拷贝 |
| `openh264_windows.go` | `windows && (amd64 || arm64)` | Windows N/KN 缺 Media Feature Pack 时的可选 `purego` 兜底加载器（SHA-256 + `WinVerifyTrustEx` 校验） |
| `platform_stub.go` | `!android && !ios && !(windows && (amd64 || arm64))` | macOS / Linux / 32 位构建的空实现，返回 `ErrPlatformUnsupported` |

### 6.2 现有文件微改清单（最小侵入）

| 文件/包 | 变更性质 | 具体改动 |
| :--- | :---: | :--- |
| [internal/vlan/manager.go](../internal/vlan/manager.go) & [internal/vlan/crypto.go](../internal/vlan/crypto.go) | 扩展 | 新增 `SendToTargets`、`SendRawToTargets` 与只读 `GroupCryptoProvider`（派生子密钥句柄与 `OnPeerLeft`/`OnRekey`/`OnSessionReset` 钩子） |
| [client/voice.go](../client/voice.go) | 微改 | `handleVoicePacket` 在 `tryConsumeVLANWhisper` 后增加 `c.tryConsumeScreenWhisper(pkt.Payload, pkt.ReceivedAt)` |
| [client/client.go](../client/client.go) | 微改 | ① `IsNonVoiceWhisper` 纳入 `c.isScreenWhisper`；② `notifyplugincmd` 按 `"wespeak.screen.v1"` 分发；③ `ClientLeft` / `ClientMoved` / 断线通知屏幕共享清理 |
| `client/screenshare.go` & `client/screenshare_stub.go` | 新增 | 对齐 [client/vlan.go](../client/vlan.go) 与 [client/vlan_stub.go](../client/vlan_stub.go) 范式，移动端编译为空桩，零依赖 `internal/screenshare` |
| [storage/settings.go](../storage/settings.go) | 微改 | 在 `Settings` 中新增极简 `ScreenShareSettings`（仅持久化 `DefaultPreset` `"low"\|"medium"\|"high"`、`DecodeMode` `"auto"\|"hw"\|"sw"`、`HideCursor` 及可选 Windows N/KN `OpenH264Path`/`OpenH264SHA256`） |
| `service/screenshare_service.go` & [service/app.go](../service/app.go) | 新增/微改 | 注册纯 JSON 契约的 `ScreenShare *ScreenShareService`（`ListSources`、`StartShare`、`StopShare`、`SetPreset`、`StartWatch`、`StopWatch`、`SetDecodeMode`、`GetStatus`）与事件 `EventScreenShareStateChanged`；在 `*service.App` 上暴露高频零拷贝 `SubscribeScreenFrames` |
| `internal/gui/{store/screenshare.go,components/screen_stage.go}` 及 [vlan_strip.go](../internal/gui/components/vlan_strip.go)、[channel_tree.go](../internal/gui/components/channel_tree.go)、[chat_stage.go](../internal/gui/components/chat_stage.go) | 新增/微改 | 接入共享弹窗、频道提醒条入口、成员行徽标、可折叠舞台区、`ui.Bitmap.UpdateYUV` 三缓冲渲染与 `mygo.NewWindow` 独立弹出窗口（移动端通过 build tag 隐藏） |
| `internal/ts3mock/` | 扩展 | 已有 `plugincmd` 与 `VoiceWhisper(NP=0)` 定向转发能力，补充多节点 `wespeak.screen.v1` + `WVS1` 离线端到端集成测试 |
| [cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go) & [service/contract_test.go](../service/contract_test.go) | 扩展 | 新增 `TestMobileDoesNotImportScreenSharePackage`；将 `&ScreenShareService{}` 与 `ScreenShareStateChangedEvent{}` 纳入反射契约测试 |

### 6.3 编译与契约门禁清单
1. **`CGO_ENABLED=0` 全局铁律**：所有新增代码与 Windows Media Foundation / D3D11 / `purego` 封装均保持零 CGO。
2. **移动端零污染门禁**：`GOOS=android GOARCH=arm64` 与 `GOOS=ios GOARCH=arm64` 下绝不编译或传递引入 `internal/screenshare` 及 `mygo/plugins/screencapture`。
3. **GUI 仅依赖 `service` 门禁**：`TestGUIConsumesOnlyServicePackage` 保障 `internal/gui` 绝不直接 import `internal/screenshare`、`internal/vlan` 或 `client`。
4. **JSON 绑定与零内部类型泄漏门禁**：`TestMyGoBindingContractAndZeroInternalTypeLeak` 验证 `ScreenShareService` 全部导出方法与 DTO 均为纯 camelCase JSON 结构体，无 `time.Duration`、无内部包类型。
5. **无技术黑话与确定性 UI 渲染门禁**：`TestNoTechnicalJargonInUserFacingUI` 与 `TestNoUnorderedMapIterationInUIViews` 全绿，且扩展黑话检查覆盖视频编解码术语。

---

## 7. 安全、隐私与风险清单

| 风险类别 | 具体风险描述 | 强制缓解与防护策略 |
| :--- | :--- | :--- |
| **越权窃听与跨频道注入** | 恶意客户端跨频道伪造 `watch_start` 或发送伪造 `WVS1` 帧干扰渲染 | ① 全部控制信令强制核对 `Book` 当前 `_vlan` 频道归属并验 `prime256v1` ECDSA 签名；② `WVS1` 仅接收已完成 `FEAT-029` 握手的同频道白名单成员，AES-256-GCM 密文与 14 B AAD 双重认证 |
| **重放与密钥生命周期** | 录包重放旧视频帧导致画面倒退或干扰解码器；离开频道后密钥滞留内存 | ① 独立 HKDF `screenGroupKey` + `purpose=0x05` Nonce + 256-bit 滑窗（先预检、验签后再提交）；② 离房、切频道、断线、停用 VLAN 立即 `clear(...)` 擦除密钥并清空重组表 |
| **未观看带宽浪费与官方客户端干扰** | 发起共享后若广播给全频道会浪费带宽，且若误将非 VLAN/官方客户端填入 `VoiceWhisper` 会引发爆音 | ① `SendRawToTargets` 严格仅将主动发来合法 `watch_start` 且在当前白名单内的观看者写入 `VoiceWhisper(NP=0)`；② **`len(viewers) == 0` 时编码器待机、0 发包** |
| **畸形码流 OOM / 拒绝服务** | 恶意或损坏对端宣称超大帧、超大分辨率或洪水式发片耗尽接收端内存/CPU | ① 重组器硬限制：`FragCnt <= 255`、单帧总长 `<= 512 KiB`、在途帧 `<= 4`、总缓冲 `<= 2 MiB`；② 解码器在 `MF_E_TRANSFORM_STREAM_CHANGE` 后拒绝接受 `> 3840×2160` 分辨率；③ 单流 `req_idr` 与 `viewer_stats` 双向限频 |
| **并发共享拥塞** | 同频道多人同时共享挤爆 `Whisper` 带宽与观看端解码器 | ① 观看端同时仅解码观看 **1 路**画面（切换观看他人时自动 `watch_stop` 前一路）；② `Whisper` 通道下默认同频道软限制同时最多 **1 人**共享（发起时若已有共享者给出明确提示），`FEAT-031` P2P 直连下可放宽至最多 **2 人** |
| **闭源 `ts3server` 静音与无硬件静默丢包** | ① 已验证 `client_input_muted=1` / `client_output_muted=1` 时 `ts3server` 丢弃 `VoiceWhisper`；② **2026-12-29 `FEAT-031` Phase 0 `hw-probe` 实服 10/10 矩阵已实锤**：发送端 `client_input_hardware=0` 或接收端 `client_output_hardware=0` 时 `ts3server` 同样 **100% 丢弃 `VoiceWhisper`**（另一侧标志为 `0` 不影响） | **已落地（`FEAT-031` Phase 1）**：`client/vlan.go` 的 `serverMuteDeferred` 与 `client/voice.go` 上报/重连同步已扩展覆盖 `client_input_hardware=1` / `client_output_hardware=1`（离开 `_vlan` 恢复真实硬件状态） |
| **Windows GPU 驱动崩溃与硬解异常** | 老旧/不稳定显卡驱动导致 `DXGI_ERROR_DEVICE_REMOVED`、编码挂起或硬解花屏 | ① 编码与解码均隔离在独立 `LockOSThread` 协程中，内置输出超时（`> 2 s`）与连续错误计数（`>= 3`）看门狗；② 编码端及观看端 `自动` 模式静默回退微软内置软件 MFT；手动 `硬解` 失败时清晰提示并提供一键切回 `软解` |
| **隐私与误共享风险** | 切入 `_vlan` 频道时意外泄露桌面隐私，或用户忘记仍在共享 | ① 永不随进入 `_vlan` 自动开始共享，必须每次显式点击「共享屏幕」并选择屏幕/窗口；② 顶部与频道条常驻醒目「共享中」标识与一键「停止共享」；③ 切频道/断线/关窗自动停播；④ Windows WGC 黄色捕获边框提供额外系统级提醒 |
| **Windows N/KN 缺媒体包与 `openh264` 供应链安全** | Windows N/KN 版缺少 Media Feature Pack 导致系统 H.264 MFT 注册失败；若随意加载外部 DLL 存在劫持风险 | ① 检测到 `REGDB_E_CLASSNOTREG` 时清晰指引安装 Windows Media Feature Pack 或指定本地官方 `openh264` DLL；② 强制 `WinVerifyTrustEx` Authenticode + SHA-256 钉扎 + 安全 DLL 搜索标志加载，绝不自动下载、绝不入库第三方二进制 |

---

## 8. 分阶段开发、测试与验收计划

### 8.1 总体路线与里程碑

| 阶段 | 工期估算 | 核心交付物 | 量化验收 / Go-No-Go 标准 |
| :--- | :---: | :--- | :--- |
| **Phase 0：编解码与实服可行性原型** | 2–3 天 | ① Windows 独立 CLI/测试基准：验证 `mygo/plugins/screencapture` → 融合缩放 RGBA→NV12 → MF 硬件/软件 H.264 MFT 编码 → D3D11VA/纯软解 MFT 解码 → `ui.Bitmap.UpdateYUV` 全链路；② 自建 TS3 实服验证 `Whisper` 持续视频流 + 开麦语音共存 + `client_*_hardware=0` 边界探针 | **已完成（2026-12-30，`03a6e03`）**：RTX 5080 NVENC `720p@15fps` `avg=1.78ms` / `1080p@30fps` `avg=2.64ms`；`CMSH264EncoderMFT` 软编 `0.88ms` / `1.80ms`；D3D11VA 硬解 `1.27ms`（`PDH=8.0–8.2%`）vs 纯软解 `1.44–1.53ms`（`PDH=0.0%`）；1080p `coded=1920×1088` 裁切无绿边；原生 D3D11 窗口 `1080p@15fps` 长跑 `600.04s / 9000` 帧（`droppedOld=0`、`heapInUse` 稳态 `25.15–25.18 MiB`）；5 分钟自建服 Whisper `750 kbps` + 双向语音共存（`videoFlood524=0`、`decryptErrs=0`、服务端无告警）。边界：无显示器 Intel QuickSync 副卡未发 `METransformNeedInput`（已加 `NO_WAIT` + 超时回退软编，暂缓补测）；AMD AMF 与缺 Media Feature Pack 待后续补测。 |
| **Phase 1：Windows 桌面端 MVP（`Whisper` 定向组播）** | 5–7 天 | ① `internal/screenshare/` 完整协议、加密、`WVS1` 分片重组、Pacer、AIMD、Windows MF 软/硬编解码与可选 `openh264` 校验辅助；② `internal/vlan` `SendToTargets`/`SendRawToTargets` 与 `client/` 魔数分流；③ `service/` 契约与 `SubscribeScreenFrames`；④ 桌面 GUI 极简三档预设（`低/中/高`）、`自动/硬解/软解` 热切换、内嵌可折叠舞台 + 独立窗口、动态放宽 `GOMEMLIMIT=256 MiB`；⑤ 单测、契约守卫与交叉编译 | **已完成并随 [PR #43](https://github.com/dplcz/wespeak/pull/43)（`e9ce643` / `c8888cc`）合入 `main`（2026-12-30）**：修复首版 `UpdateYUV` 空指针、预设按钮高亮与窗口列表滚动问题；本地 `vet`/`test`/`build` 与 `linux/darwin/windows(arm64)/android/ios` 交叉编译全绿；`TestMobileDoesNotImportScreenSharePackage` 与视频黑话守卫通过；`openh264_windows.go` 已落地签名钉扎校验（解码 C ABI 待有官方 DLL 时补齐）；Linux CI `-race` 已纳入 `.github/workflows/ci.yml`。 |
| **Phase 2：对接 `FEAT-031` P2P 直连（高画质解锁）** | 2–3 天 | ① `HybridScreenTransport` 实现，对接 [EXPERIMENTAL_VLAN_P2P.md](EXPERIMENTAL_VLAN_P2P.md) 单 UDP 套接字 `"WVS1"` 多路复用与 `OnPathChanged` 回调；② P2P 直连自动解锁 `1920×1080 @ 30 fps / 3.5 Mbps`（`UsePeakVBR`）高档位与混合拓扑分片；③ 保持宽高比渲染缩放与直连提示收敛 | **已完成双机 LAN P2P 实测并随 [PR #43](https://github.com/dplcz/wespeak/pull/43)（`c8888cc`）合入 `main`（2026-12-30）**：`HybridScreenTransport` 接入 `Client.VLANDirectTransport()` 并注册 `"WVS1"` 魔数收包与路径变更自动重算预设/重发 `quality_hint`；开启 `UsePeakVBR: true` 并修复画布宽高比缩放；用户实机验证 LAN P2P 画质与基础功能通过。待补充 3 节点混合拓扑（1 人 P2P + 1 人 Whisper）10 分钟稳态与运行期断链回退验证。 |
| **弱网加固、NACK 与监控/缩放修复（PR #44）** | 已合入 `main` | ① `WVS1MediaNACK` 选择性重传 + 自适应超时 + 保序暂存；② 短 GOP / Whisper CBR / 异步 pacing worker / `awaitingIDR` 主动重试 / 2s 窗口丢包率 / `2 MiB / 1 MiB` UDP 缓冲；③ 合法 `WVS1`/控制包刷新 `TouchPeer`（不污染 `vlan.Manager.stats`）、`OpPing` 失败短退避、限速单播 `OpHello` 自愈、关键信令解耦、`Manager`+`AppStore` 双层串行化 `StartWatch`/`StopWatch`、`3 s` 静默续订；④ `WVS1` 独立统计并入监控合并值与分项行，独立窗口按 `ui.Contain`/`ui.ScaleDown` 等比缩放 | **已合入 `main`（2026-12-31，`9bad7f9`）**：离线 0% 丢包 `18/18`、30% 双向独立丢包 `45/45`（`idrReqs=0`、`dropped=0`）；修复 Windows CI 测试静默等待竞态（`323270f`），[PR #44 CI 52908033166](https://github.com/dplcz/wespeak/actions/runs/52908033166) 7/7 通过（含 Linux `-race`）；待真实弱网实测验收。 |
| **二期规划：系统音频共享与跨桌面端扩展** | 独立排期 | ① **系统音频共享**：接入 `mygo/plugins/audiocapture`（`SystemAudio: true`）+ 现有 `gopus` 编码，封装至 `WVS1` `MediaType=2 (AudioOpus)` 与视频同 `TimestampMs` 对齐；Windows 10 20348+ 补充 `AUDIOCLIENT_PROCESS_LOOPBACK_PARAMS`（`PROCESS_LOOPBACK_MODE_EXCLUDE_TARGET_PROCESS_TREE`）排除 WeSpeak 自身进程树，避免将频道队友语音二次回传产生回声；② **macOS / Linux 后端**：macOS `ScreenCaptureKit` + `VideoToolbox`（`ExcludePIDs` 原生支持），Linux `xdg-desktop-portal`/`PipeWire` + VA-API / 钉扎 `openh264` | 另行制定专项验收基准（重点验收系统音频零回声与音画唇音同步 `< 60 ms`） |

### 8.2 Phase 0 必须先行的实测验证清单
在投入 Phase 1 全量编码前，Phase 0 需用最小原型逐项给出实测结论（Go/No-Go 门禁）：
1. **MF 硬件编码器实机兼容矩阵**：分别在至少 1 台 NVIDIA（NVENC）与 1 台 Intel/AMD 核显机器上验证 `MFT_ENUM_FLAG_HARDWARE` 异步事件循环、`CODECAPI_AVLowLatencyMode`、`ForceKeyFrame` 及 `CMSH264EncoderMFT` 软件回退。
2. **D3D11VA 硬解 vs 纯软解隔离验证**：验证 `CMSH264DecoderMFT` 在 `CODECAPI_AVDecVideoAcceleration_H264 = 0` 且不传 `IMFDXGIDeviceManager` 时确系纯 CPU 解码（GPU Video Decode 引擎占用为 0%），且开启 `IMFDXGIDeviceManager` 时 GPU Video Decode 引擎正常接管。
3. **`4K / 200% DPI` 采集开销实测**：验证 `mygo/plugins/screencapture.Record()` + 融合 RGBA→NV12 在 1080p 与 4K 主屏下 `15 fps` / `30 fps` 的 CPU 与 GC 分配压力，决定是否将 D3D11 零拷贝采集提前至 Phase 2。
4. **TS3 实服 `client_*_hardware=0` 与持续视频流压力测试**：确认无麦/无扬声器客户端能否正常收发 `WVS1` `VoiceWhisper(NP=0)`，并确认 `Whisper` 持续 100–250 pps 突发下自建服 CPU、延迟与语音主观听感达标。
