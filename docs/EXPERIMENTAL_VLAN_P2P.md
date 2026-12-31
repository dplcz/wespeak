# 实验性“基于 TS3 信令调度的 VLAN P2P UDP 打洞穿透”设计与开发方案

> **关联追踪**：`FEAT-031`（见 [ISSUE_TRACKER.md](ISSUE_TRACKER.md)）  
> **前置基础**：`FEAT-029` 实验性频道虚拟局域网（见 [EXPERIMENTAL_CHANNEL_VLAN.md](EXPERIMENTAL_CHANNEL_VLAN.md)）  
> **协同特性**：`FEAT-030` `_vlan` 频道屏幕共享（见 [EXPERIMENTAL_SCREEN_SHARE.md](EXPERIMENTAL_SCREEN_SHARE.md)）  
> **状态**：Phase 0–2B 已合入 `main`（[PR #42](https://github.com/dplcz/wespeak/pull/42)，`8708e7a`）；Phase 3 `WVS1` 直连已合入 `main`（[PR #43](https://github.com/dplcz/wespeak/pull/43)，`c8888cc`）并通过双机 LAN P2P 实测；弱网保活自愈（`TouchPeer` / 短退避 `OpPing` / 单播 `OpHello` 自愈）与 `2 MiB / 1 MiB` UDP 缓冲调优已随 [PR #44](https://github.com/dplcz/wespeak/pull/44)（`9bad7f9`）合入 `main`（[CI 52908033166](https://github.com/dplcz/wespeak/actions/runs/52908033166) 7/7 通过，含 Linux `-race`）；异网 `cone↔cone` / 真 sequential `cone↔sym` / 公网 UPnP、3 节点混合拓扑及运行期 PMTU 黑洞降级待补测/加固  
> **适用范围**：**桌面/CLI 平台（排除 Android / iOS，优先打通 Windows 桌面端）** · **仅在 `_vlan` 频道生效** · **零独立中继服务器（无 TURN）** · **默认关闭**

> [!WARNING]
> 1. **真实 IP 地址暴露风险**：开启 P2P 直连后，客户端会将本机公网及局域网 IPv4/IPv6 地址与端口作为候选地址发送给同一 `_vlan` 频道内同为白名单的成员。该功能**默认关闭**，开启前必须弹出独立隐私风险确认框，请仅在受信任的好友频道中使用。
> 2. **无中继穿透现实边界**：TS3 服务端仅充当信令协调器，**无法替代 STUN/TURN**。在局域网、公网 IPv6 与双锥形 NAT 组合下直连成功率高；但在**双侧对称 NAT 或运营商 IPv4 CGNAT 严格映射**下无中继时必然可能打洞失败，系统**必须保留 `WhisperDataPlane` 自动平滑回退**，绝不承诺 100% 穿透成功。

---

## 1. 范围、目标与明确非目标

### 1.1 设计目标
- **复用现有 TS3 服务端作轻量调度面，零独立中继运维**：仅依托现有 TS3 官方/自建服务端的 `plugincmd`（`wespeak.p2p.v1`）完成候选地址交换、身份鉴权与打洞同步触发，不部署独立的信令服务器、不引入 TURN 中继服务器。
- **在 `FEAT-029` 之上无感升级传输性能**：为同 `_vlan` 频道内双向开启 P2P 的 2–4 人（硬上限 `HardMaxNodes = 8`，即最多 `7` 个远端 Peer）建立直连 UDP 通道，突破 `WhisperDataPlane` 的 `200–320 KB/s` 吞吐限制、500 B 3 分片开销以及仅限自建服的非官方 `-jumbo` 依赖，并大幅降低端到端延迟。
- **单 UDP 套接字多路复用，同时承载 `WVL1` 与 `WVS1`**：每个客户端仅绑定 **1 个 UDP 套接字**，按前 4 字节魔数统一分发 P2P 探测保活帧（`"WVP1"`）、`FEAT-029` VLAN 加密帧（`"WVL1"`）与 `FEAT-030` 屏幕共享加密媒体帧（`"WVS1"`）。
- **无感自动回退与业务不断连**：通过 `HybridDataPlane` 实现现有 `internal/vlan.DataPlane` 接口；建链前、打洞失败或运行中直连断链时自动保持或毫秒级回退至 `WhisperDataPlane`，确保 Wintun L3 TUN 网卡、游戏联机 TCP/UDP 会话与屏幕共享订阅不断开。
- **最小依赖与平台边界**：严格遵循 `CGO_ENABLED=0`；纯 Go 标准库实现 STUN（RFC 5389 Binding）/ UPnP IGD / NAT-PMP 最小子集（零或极少新增第三方依赖）；通过 `//go:build !android && !ios` 完全隔离移动端，优先打通 **Windows 桌面端**。
- **极简用户交互**：设置项默认关闭、需显式隐私告知确认，对外仅暴露极简总开关；自定义 STUN 等高阶选项默认折叠或保持安全内置默认值，节点监控面板仅使用非术语标签。

### 1.2 明确非目标与无中继现实边界
- **不引入 TURN 或任何独立 UDP/QUIC 中继服务器**：若未来需要覆盖双侧对称 NAT 的高码率场景，应另立独立中继提案，不在 `FEAT-031` 内夹带任何外置中继部署。
- **不复用 TS3 UDP `9987` 主信道套接字做 P2P 收发**：保持 `transport/` 核心语音与命令通路零侵入（详见第 3.2 节技术剖析）。
- **不支持 Android / iOS**：移动端仍沿用 `client/vlan_stub.go` 零开销空实现，并继续由 `TestMobileDoesNotImportVLANPackage` 编译边界门禁守护。
- **不引入完整 ICE（RFC 8445）/ WebRTC（`pion/ice` + DTLS-SRTP）重型协议栈**：避免拉入数十个间接依赖与复杂状态机；仅吸取 ICE 精简思想（候选收集、优先级配对、双向连通性校验、路径提名与保活）。

#### 无中继条件下各类网络拓扑穿透率诚实评估

| 双方网络组合（A ↔ B） | 预期直连结果 | 技术说明与策略 |
| :--- | :---: | :--- |
| 同局域网（LAN IPv4 / 同一路由或交换机） | **极高（~99%）** | 局域网 `host_v4` 直连，绕过 NAT 与公网；仅受本机防火墙策略影响 |
| 双方均有公网 IPv6 单播（无 NAT，家用光猫默认带状态防火墙） | **极高（~95%+）** | 经 `p2p_go` 同步双向发包穿过双方 RFC 6092 状态防火墙，天然绕开运营商 IPv4 CGNAT |
| 任一方 UPnP / NAT-PMP 成功打开公网 IPv4 映射 | **极高（~95%）** | 映射方等价于开放端口，另一方即使在对称 NAT / CGNAT 下主动出站亦可直连 |
| 双锥形 NAT（Full Cone / Restricted / Port-Restricted 任意组合） | **高（~85–95%）** | STUN 反射地址稳定（Endpoint-Independent Mapping），同步打洞命中率高 |
| 单侧锥形 NAT ↔ 单侧对称 NAT（递增步长端口分配） | **中低（~30–60%）** | 仅允许在极严风控上限内做有限端口预测（≤ 32 端口 / ≤ 64 包），未命中即退回 Whisper |
| 双侧对称 NAT / 运营商严格 IPv4 CGNAT（随机映射且无 IPv6） | **极低（≈ 0%）** | **无中继理论无解**；检测到双 `sym` 后跳过广域网盲猜，仅试 LAN/IPv6/UPnP，失败即秒退 `WhisperDataPlane` |

### 1.3 与 `FEAT-029` / `FEAT-030` 跨文档协同契约

| 特性编号 | `plugincmd` 命名空间 | 数据面魔数 | 身份鉴权与 E2EE 模型 | 与 `FEAT-031` 的接口关系 |
| :--- | :--- | :---: | :--- | :--- |
| `FEAT-029`（频道 VLAN） | `"wespeak.vlan.v1"` | `"WVL1"` | `prime256v1` 控制面签名 + X25519/HKDF + AES-256-GCM（`PairKeys` / `GroupKeyState`） | 提供频道白名单、`PairKeys` 共享密钥、虚拟 IP 与 `DataPlane` 抽象；`FEAT-031` 通过 `HybridDataPlane` 实现其 `DataPlane` 接口并回调 `ConsumeFrame` |
| **`FEAT-031`（P2P 打洞）** | **`"wespeak.p2p.v1"`** | **`"WVP1"`** | 复用 `FEAT-029` `prime256v1` 签名 + `Book` 同频道校验；`WVP1` 探针采用由 `PairKeys` 派生的 `HMAC-SHA256-16` | 单 UDP 套接字拥有者；按 4 字节魔数分发 `WVP1` / `WVL1` / `WVS1`；向 `FEAT-030` 暴露 `DirectTransport` 直连通道接口 |
| `FEAT-030`（屏幕共享） | `"wespeak.screen.v1"` | `"WVS1"` | 复用 `_vlan` 白名单与独立媒体会话密钥（详见 [EXPERIMENTAL_SCREEN_SHARE.md](EXPERIMENTAL_SCREEN_SHARE.md)） | 通过 `DirectTransport` 查询对端 P2P 路径状态与可用 MTU，直接发送/接收 `"WVS1"` 帧；未建链目标由 `FEAT-030` 走 `WhisperDataPlane` 回退 |

---

## 2. 总体架构

```mermaid
flowchart TB
    subgraph Upper["上层业务模块 (仅 _vlan 频道)"]
        TUN["FEAT-029: Wintun L3 TUN / AppRelay / DataPing"]
        SCR["FEAT-030: internal/screenshare (WVS1 H.264 媒体流)"]
    end

    subgraph VLANCore["FEAT-029: internal/vlan 核心层"]
        VMGR["vlan.Manager (白名单 / X25519 PairKeys / WVL1 加解密 / ConsumeFrame)"]
        DP["HybridDataPlane (实现 DataPlane 接口: 路径选路 + 分路限速)"]
    end

    subgraph P2PLayer["FEAT-031: P2P 穿透与多路复用层 (internal/vlan/p2p_*.go)"]
        GATH["Gatherer 候选收集 (LAN IPv4 / 公网 IPv6 / UPnP-NATPMP / 可选 STUN)"]
        PMGR["P2PManager (每 Peer 状态机 / 同步打洞 / PLPMTUD / 保活 / 退避)"]
        DBUS["DirectTransport 接口 (向 FEAT-030 透传 WVS1 + 路径变更通知)"]
        SOCK["单 UDP 套接字多路复用器 P2PSocket (双栈 udp 1 端口)"]
    end

    subgraph TS3["现有 ts3client 挂载点 (零修改 UDP 9987 套接字)"]
        PCMD["TS3 plugincmd 信令路由 (wespeak.vlan.v1 / wespeak.p2p.v1 / wespeak.screen.v1)"]
        WDP["WhisperDataPlane (TS3 VoiceWhisper NP=0 回退通道)"]
    end

    TUN <--> VMGR
    VMGR <--> DP
    SCR <-->|"SendDirect / OnWVS1 / OnPathChanged"| DBUS
    SCR -.未直连对端回退.-> WDP

    DP -->|"Peer 已建链 P2P"| SOCK
    DP -->|"未建链 / 断链自动回退"| WDP
    DBUS <--> PMGR
    PMGR <--> GATH
    PMGR <-->|"wespeak.p2p.v1 (签名 JSON <= 1 KiB)"| PCMD
    PMGR <-->|"WVP1 探针 / 保活 / PMTUD"| SOCK

    SOCK -->|"Magic == WVP1"| PMGR
    SOCK -->|"Magic == WVL1 (认证映射至 fromID)"| VMGR
    SOCK -->|"Magic == WVS1 (认证映射至 fromID)"| DBUS
    SOCK -.STUN Cookie 0x2112A442.-> GATH

    VMGR <-->|"wespeak.vlan.v1"| PCMD
    WDP -->|"handleVoicePacket 前置分流"| VMGR
```

### 2.1 单 UDP 套接字多路复用与 Windows 防火墙权衡

每个客户端在 `_vlan` 且 P2P 开启期间，对接最多 `HardMaxNodes - 1 = 7` 个远端 Peer，**严禁为每个 Peer 分别创建 UDP 套接字**，设计取舍如下：

| 方案 | 端口占用 | STUN / UPnP 成本 | Windows 防火墙影响 | 选型结论 |
| :--- | :---: | :--- | :--- | :---: |
| **A. 单双栈套接字（推荐默认）**：`net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv6unspecified, Port: 0})` | 仅 **1** 个随机 UDP 端口（Windows Vista+ 下 Go 默认 `IPV6_V6ONLY=0`，自动双栈收发 IPv4-mapped 与 IPv6） | 仅需 **1 次** STUN 探测与 **1 条** UPnP/NAT-PMP 映射即可服务全部 Peer | 首次启动触发最多 **1 次**“Windows Defender 防火墙”按程序路径放行提示；所有出站打洞包自动建立状态回程表项 | **默认采用** |
| **B. 降级双套接字（回退兼容）**：分别绑定 1 个 `udp4` + 1 个 `udp6` 套接字 | **2** 个随机端口（各自独立收发 IPv4 / IPv6） | IPv4 套接字做 STUN/UPnP，IPv6 套接字仅直连公网 IPv6 | 仍按可执行文件路径授权，不增加官方防火墙弹窗，但在极少数禁用了双栈或装有严格第三方 HIPS 的 Windows 上兼容性更好 | **仅在方案 A 绑定/双栈收发报错时透明降级** |
| **C. 每 Peer 独立套接字（否决）** | `N` 个端口（最多 7 个） | 每个 Peer 均须重新发 STUN 与申请 UPnP 映射，极易耗尽路由器映射表与触发公共 STUN 限流 | 频繁创建销毁端口易触发安全软件异常行为告警 | **明确否决** |

> [!TIP]
> **Windows 防火墙实务细节**：
> - Windows Defender 防火墙按 **可执行文件路径 + 传输层协议（UDP）** 授权，不会因为单次切换随机端口反复弹窗。
> - 当用户将网卡设为“公用网络（Public）”且未点击允许入站时，未经请求的入站 UDP 会被拦截，但**只要客户端主动向对端发出过 `WVP1` `PROBE` 出站包，Windows 状态防火墙会自动放行匹配 5 元组的回程 UDP 包**。因此同步打洞机制天然兼容默认公用网络防火墙配置；仅在单方纯被动接收场景需要放行规则。
> - 若系统完全禁用 IPv6（如精简版系统或网卡取消勾选 TCP/IPv6），监听 `udp` 失败时自动回退至单一 `net.ListenUDP("udp4", ":0")`。

### 2.2 面向 `FEAT-030` 的 `DirectTransport` 协同接口

为使 `FEAT-030`（`internal/screenshare`）无需耦合 `internal/vlan` 内部状态机即可共享单 UDP 套接字的 `"WVS1"` 直连通路，在 `internal/vlan` 定义并导出轻量协同接口（与 `client` 层暴露给 `internal/screenshare` 的桥接适配保持一致）：

```go
// internal/vlan/p2p_transport.go (//go:build !android && !ios)

type PathMode uint8

const (
    PathWhisper  PathMode = 0 // 默认或回退：TS3 VoiceWhisper(NP=0)
    PathP2PLAN   PathMode = 1 // 局域网 IPv4 直连
    PathP2PV6    PathMode = 2 // 公网 IPv6 直连
    PathP2PUDP   PathMode = 3 // 跨网 NAT 打洞 / UPnP UDP 直连
)

// PeerPathInfo 描述单个同频道白名单节点当前的直连状态与可用单包净荷上限。
type PeerPathInfo struct {
    ClientID       protocol.ClientId
    Mode           PathMode
    MaxPayload     int           // 单 UDP 数据报可用净荷上限（如 1200 或 1306；Whisper 下为 0）
    DirectRTT      time.Duration // 最近一次 WVP1 保活/探测 RTT
}

// DirectTransport 为 FEAT-030 (WVS1) 等同频道模块提供单套接字 UDP 直连复用的最小接口。
type DirectTransport interface {
    // PeerDirectReady 查询 target 是否已建立 P2P 直连及其单帧安全净荷上限。
    PeerDirectReady(target protocol.ClientId) (maxPayload int, mode PathMode, ok bool)

    // SendDirect 向 targets 中所有已建链 P2P 的节点直接发送带 magic 前缀的已加密帧（如 "WVS1"）。
    // 未建立 P2P 直连的节点不会被静默丢弃，而是原样返回在 fallback 切片中，
    // 由调用方（FEAT-030）立即经 WhisperDataPlane 回退发送。
    SendDirect(targets []protocol.ClientId, magic [4]byte, frame []byte) (sent []protocol.ClientId, fallback []protocol.ClientId, err error)

    // RegisterMagicHandler 注册特定 4 字节魔数（如 [4]byte{'W','V','S','1'}）的入站回调。
    // 仅当源地址已通过 WVP1 认证并映射到当前频道白名单 Peer 时才会触发回调。
    RegisterMagicHandler(magic [4]byte, fn func(from protocol.ClientId, frame []byte, receivedAt time.Time)) (unregister func())

    // OnPeerPathChanged 订阅节点路径在 Whisper 与 P2P 之间切换的通知（供 FEAT-030 平滑调整码率/分辨率档位）。
    OnPeerPathChanged(fn func(info PeerPathInfo)) (unregister func())
}
```

> [!IMPORTANT]
> **与 `FEAT-030` `ScreenTransport` 的对接映射**：`FEAT-030`（[EXPERIMENTAL_SCREEN_SHARE.md](EXPERIMENTAL_SCREEN_SHARE.md)）在应用侧定义 `ScreenTransport`，二期由 `HybridScreenTransport` 组合本节的 `DirectTransport` 与 `WhisperDataPlane` 实现：
> - `PeerDirectReady` → 映射为 `ScreenTransport.PeerInfo`（`PathP2PDirect`，为 `WVS1` 提供安全地板 `<= 1200 B` 完整帧预算，对应 `1160 B` 视频切片净荷）；
> - `SendDirect` → 将 `p2pGroup` 观看者经单 UDP 套接字直发，未直连的 `whisperGroup` 由 `HybridScreenTransport` 合并走 1 次 `WhisperDataPlane` 定向组播；
> - `OnPeerPathChanged` → 驱动 `ScreenTransport.OnPathChanged`，实现全员直连时自动解除码率钳制、任一观看者回退时平滑降档无黑屏；
> - **安全职责切分**：`P2PSocket` 收到 `"WVS1"` 包后，先通过已认证的 `remoteAddr -> ClientID` 活跃会话表验证来源合法性（拦截任意公网扫描包），再将原始帧交给 `FEAT-030` 回调；**`WVS1` 载荷自身的端到端加密（HKDF `screenGroupKey`）、256-bit 防重放与解包仍由 `FEAT-030` 内部独立完成**，形成“网络层会话归属 + 载荷层 AEAD”双保险。

---

## 3. 为什么 TS3 服务端只能做信令调度器，而不能做 STUN/TURN

### 3.1 `notifyconnectioninfo` 与 `b_client_remoteaddress_view` 实证分析

经核查仓库协议定义与客户端实现，TS3 服务端确实存在返回客户端外网地址的命令，但**无法替代 STUN，更无法替代 TURN**：

1. **协议字段核查**：
   - S2C 通知 `notifyconnectioninfo` 对应 [protocol/messages_gen.go](../protocol/messages_gen.go#L832-L840) 中的 `ClientConnectionInfo` 结构体，包含可选字段 `Ip *string`（TS3 字段 `connection_client_ip`）与 `Port *uint16`（TS3 字段 `connection_client_port`）。
   - 客户端可通过 `getconnectioninfo`（[protocol/messages_gen.go](../protocol/messages_gen.go#L9854-L9871)）触发查询，仓库中 `client.FetchClientConnectionInfo`（[client/actions.go](../client/actions.go#L992-L1085)）已封装该流程。
2. **权限门槛阻断普通用户**：
   - TS3 服务端仅在请求者拥有 `b_client_remoteaddress_view`（[protocol/permissions_gen.go](../protocol/permissions_gen.go#L203)）权限时才会下发 `connection_client_ip` 和 `connection_client_port`。
   - 绝大多数官方及自建服务器的普通成员/访客组默认**关闭**此权限，查询结果中这两个字段恒为 `nil`，无法作为通用候选来源。
3. **套接字映射错位（最根本的技术障碍）**：
   - 即便在自建服授予了 `b_client_remoteaddress_view`，`notifyconnectioninfo` 返回的也仅仅是客户端**连接 TS3 主服 UDP `9987` 套接字**的公网 NAT 映射 `(extIP_9987, extPort_9987)`。
   - 客户端为 P2P 新建的独立 UDP 套接字绑定了不同的本地端口 `localPort_p2p`。在任意 NAT 网关上，不同的本地源端口必然映射为不同的公网端口 `extPort_p2p != extPort_9987`。因此 `connection_client_port` 对独立 P2P 套接字**毫无意义**；而 `connection_client_ip` 甚至在用户开启分流代理/双线宽带时也会与 P2P 真实出口 IP 不一致。
4. **无通用 UDP 转发能力（不能作 TURN）**：
   - 闭源 `ts3server` 未开放任意二进制 UDP 中继接口；唯一可借道的现成通道只有 `FEAT-029` 已验证的 `VoiceWhisper(NP=0)`，受限于 `500 B` 官方上限、`200–320 KB/s` 带宽天花板与 `client_*_muted=1` 静默丢包特性。
   - 因此，**TS3 服务端的准确角色只能是“可信频道成员鉴权 + `plugincmd` 信令协调器 + `WhisperDataPlane` 兜底回退通道”**。

### 3.2 为什么不推荐复用 TS3 UDP `9987` 主连接套接字做 P2P

有人可能直觉地想：“既然 `notifyconnectioninfo` 能拿到 `9987` 套接字的映射端口，能否直接复用 TS3 主连接 UDP 套接字来打洞？”经结合仓库代码深入分析，**明确否决该方案**，理由如下：

| 维度 | 复用 TS3 UDP `9987` 套接字的缺陷 | 独立单 P2P UDP 套接字的优势 |
| :--- | :--- | :--- |
| **Socket API 限制** | 核查 [transport/client.go](../transport/client.go#L208)，主传输层采用 `net.DialUDP("udp", nil, raddr)` 创建**已连接（connected）** `*net.UDPConn`。OS 内核会直接丢弃非 TS3 服务端 IP 发来的所有包，且禁止调用 `WriteToUDP` 发往其他 Peer。强行改成无连接 `ListenUDP` 需重写核心读写循环与断线重连状态机。 | 零修改 `transport/client.go` 与 `transport/` 包，保持已充分验证的核心语音与 TS3 协议栈零回归。 |
| **主语音与保活稳定性** | 高码率 P2P 流量（如游戏高峰期 1000+ pps 或 `FEAT-030` 屏幕共享 4–8 Mbps）与 TS3 语音/Ping 共用同一个内核 Socket 接收缓冲与 `readLoop` 协程，一旦突发拥塞将直接导致 **TS3 Ping 超时断线或真语音卡顿爆音**。 | P2P 套接字与 TS3 主连接内核缓冲完全隔离，即便 P2P 满载或遭遇公网扫描包攻击，也**零影响**主语音与文字聊天。 |
| **对称 NAT 下依然无效** | 在对称 NAT（Endpoint-Dependent Mapping）下，即使复用同一本地源端口，发往 `ts3server:9987` 与发往 `peerB:portB` 依然会被分配**完全不同**的公网端口，`connection_client_port` 依旧无法用于打洞。 | 在锥形 NAT 下，独立套接字只需向 STUN 发 1 个 20 B 请求（~15 ms）即可获取精确 `(extIP, extPort_p2p)`，简洁且不依赖服务器 `b_client_remoteaddress_view` 权限。 |
| **协议头与安全隔离** | TS3 协议包头无固定魔数（前 8 字节为加密 MAC），若共用端口只能靠源 IP 猜测分流，在 NAT 回环或同机测试时易发生误路由。 | 独立套接字只接受显式 4 字节魔数（`WVP1`/`WVL1`/`WVS1`）与 STUN Magic Cookie，非匹配包直接静默丢弃。 |

---

## 4. 协议设计

### 4.1 控制面：`plugincmd`（`wespeak.p2p.v1`）

复用 TS3 官方 `PluginCommandRequest`（[messages_gen.go](../protocol/messages_gen.go#L8886-L8911)）与 `PluginCommand`（[messages_gen.go](../protocol/messages_gen.go#L3069-L3078)）：
- **`name`**：固定为 `"wespeak.p2p.v1"`。
- **单条长度硬上限**：严格 **≤ `1024 B`（`1 KiB`）**（与 `FEAT-029` 的 `MaxControlJSONBytes = 1024` 保持一致）。
- **前置白名单条件**：仅当 `vlan.Manager` 处于启用状态，且对端已完成 `FEAT-029` `hello`/`hello_ack` 握手、拥有有效 `PairKeys` 并仍在当前 `_vlan` 频道时，才允许发送或接收该对端的 `wespeak.p2p.v1` 消息。
- **强制四重安全校验**：
  1. **自回显过滤**：若 `invokerid == ownID || invokeruid == ownUID`，直接丢弃并计入自回环计数（沿用 Phase 0 实证结论）。
  2. **同频道 `Book` 校验**：调用 `PeerInCurrentChannel(invID)` 核验对端仍在同一频道且 `bookUID == invokeruid`，拦截跨频道与伪造身份注入。
  3. **`prime256v1` ECDSA 身份签名**：强制校验 `omega` 派生的 UID 与 `invokeruid` 一致，并对规范化摘要 `P2PSignDigest` 验签（复用 [internal/vlan/crypto.go](../internal/vlan/crypto.go#L70-L143) 的 `SignControlMessage` / `VerifyControlSignature` 原语）。签名摘要域分离前缀为 `"wespeak-p2p-v1|ctrl-sig"`，严格绑定 `cid`、`uid`、`op`、`psid`、`vsid`（关联的 `FEAT-029` 会话 ID）、`epk_fp`（前 8 字节 X25519 公钥指纹）、`cid32`（32-bit `ConnID`）、`nat`、`c`（候选数组）、`go_ms`、`ts`（并检查 `|now - ts| <= 30 s` 防跨会话重放）。
  4. **服务器不可篡改候选**：因为候选列表 `c` 与 `cid32` 均在 `prime256v1` 签名覆盖范围内，即使不可信第三方 TS3 服务端尝试篡改候选 IP 实施流量重定向或 DDoS 反射，客户端验签也会直接拒绝。

#### 跨模块 `plugincmd` 总频控预算分配

TS3 默认防刷屏参数为 `virtualserver_antiflood_points_needed_command_block = 150`、`tick_reduce = 5`（Phase 0 实测突发 `8 × 1024 B` `plugincmd` 触发 `flood524 = 0`）。当 `FEAT-029`、`FEAT-031`、`FEAT-030` 同时运行时，必须在 `client` 层建立统一的频控守卫：

| 模块 / 命名空间 | 独立令牌桶配额 | 典型稳态频次（4 人频道） | 突发场景峰值 | `524` 退避策略 |
| :--- | :---: | :---: | :---: | :--- |
| `wespeak.vlan.v1`（`FEAT-029`） | `rate=2.0/s, burst=6` | `~0.15/s`（每 20s 保活 3 Peer） | 进频道首秒 4 条（`hello` + 3 `hello_ack`） | 读取 `tsErr.FloodRetryAfter()`（兜底 `1.5 s`、封顶 `3 s`），最多重试 2 次 |
| **`wespeak.p2p.v1`（`FEAT-031`）** | **`rate=1.5/s, burst=4`** | **`0/s`**（建链后全走 UDP `WVP1` 保活，零 `plugincmd` 消耗） | 新建链每 Peer 2–3 条（`offer`/`answer`/`go`），3 Peer 错峰共 6–9 条 | 遇 `524` 立即退避 `max(FloodRetryAfter, 2s)` 并触发全模块 3 s 静默冷却 |
| `wespeak.screen.v1`（`FEAT-030`） | `rate=2.0/s, burst=4` | `~0.5–1.0/s`（观看中每 2 s 1 条 `viewer_stats` + 按需 `req_idr`） | 开播宣告 1 条 + 订阅 1–3 条 | 同上，优先级最低（可延迟重试） |
| **`client` 共享总闸门** | **`rate=4.0/s, burst=8`** | **`< 1.5/s`**（三插件稳态合并） | **硬性封顶 ≤ 4 条/秒** | 优先级仲裁：`vlan > p2p > screen`，确保叠加后远低于 `command_block=150` |

#### `wespeak.p2p.v1` 消息类型与紧凑载荷定义

所有打洞信令**一律使用单播 `PluginTargetModeClient (2)`**（仅在确实需要通知全频道主动断开时 `p2p_close` 才可选用 `CurrentChannel (0)`），避免无关成员收到候选 IP。

| `op` | `targetmode` | 核心字段 | 说明 |
| :--- | :---: | :--- | :--- |
| `p2p_offer` | `Client (2)` | `v`, `psid`, `vsid`, `epk_fp`, `cid32`, `nat`, `delta`, `c`, `ts`, `omega`, `sig` | 由 UID 字典序较小的一方（Initiator）在收集完候选后单播发送，携带自身 `ConnID`、NAT 类型提示与最多 6 条候选 |
| `p2p_answer` | `Client (2)` | 同上 | Responder 校验通过后立即收集/复用自身候选并单播回复 |
| `p2p_cand` | `Client (2)` | `v`, `psid`, `c`（最多 2 条）, `ts`, `omega`, `sig` | **可选增量补充（Trickle）**：若 UPnP/STUN 晚于初始 400 ms 快速收集窗口返回，最多允许补发 1 条，严禁逐条刷屏 |
| `p2p_go` | `Client (2)` | `v`, `psid`, `go_ms`, `ts`, `omega`, `sig` | Initiator 收到 `p2p_answer` 后发出同步触发指令；`go_ms` 为建议同步等待/对齐时长提示，双方据此同时开启爆发打洞 |
| `p2p_close` | `Client (2)` | `v`, `psid`, `reason`, `ts`, `omega`, `sig` | 主动关闭 P2P、切频道或降级彻底放弃时通知对端清理 P2P 会话与路由表（不销毁 `FEAT-029` VLAN 会话） |

#### 紧凑候选编码与 `≤ 1 KiB` 字节预算核算

候选数组 `c` 采用竖线分隔短字符串：`<type>|<ip>|<port>|<prio>`，其中 `<type>` 为单字符代码：
- `"6"`：公网单播 IPv6（`host_v6`）
- `"h"`：局域网私有 IPv4（`host_v4`）
- `"u"`：UPnP IGD / NAT-PMP 映射公网 IPv4（`upnp`）
- `"s"`：STUN 反射地址（`srflx`）
- `"v"`：其他虚拟组网接口 IPv4（`vpn_v4`，低优先级）

**最坏情况（6 条满载候选，含 2 条完整 IPv6 地址）JSON 示例与字节核算**：
```json
{
  "op": "p2p_offer",
  "v": 1,
  "psid": "a1b2c3d4e5f60708",
  "vsid": "9f8e7d6c5b4a3210",
  "epk_fp": "1a2b3c4d5e6f7081",
  "cid32": 305419896,
  "nat": "cone",
  "delta": 0,
  "c": [
    "6|240e:3b4:1234:5678:abcd:ef01:2345:6789|54321|120",
    "h|192.168.1.23|54321|110",
    "u|114.242.198.12|54321|95",
    "s|114.242.198.12|61234|85",
    "s|240e:3b4:1234:5678:1122:3344:5566:7788|54321|80",
    "v|100.64.12.34|54321|40"
  ],
  "ts": 1798536750123,
  "omega": "<~100 B base64 ASN.1 DER>",
  "sig": "<86 B base64url P-256 r||s>"
}
```
- 紧凑序列化（无缩进空格）实测大小：固定字段 ~155 B + 6 条满载候选（含两条全展开 IPv6）~260 B + `omega` (~100 B) + `sig` (~86 B) ≈ **`601 B` ≤ `1024 B`**，留有超过 **400 B** 的绝对安全余量（含 TS3 命令转义开销亦远在协议安全范围内）。

---

### 4.2 候选地址模型、过滤规则与优先级排序

| 优先级 | 类型代码 | 候选来源 | 过滤与采集规则 | 单节点配额 |
| :---: | :---: | :--- | :--- | :---: |
| **120** | `"6"` | 公网单播 IPv6（`host_v6`） | `ip.Is6() && ip.IsGlobalUnicast() && !ip.IsPrivate()`；排除 `fe80::/10` 链路本地、`fc00::/7` ULA、`2001:0::/32` Teredo、`2002::/16` 6to4、已弃用临时地址（Windows `PreferredLifetime == 0`）；同时存在时优先 `random_temp` 隐私地址 | 最多 2 条 |
| **110** | `"h"` | 局域网私有 IPv4（`host_v4`） | 仅限 RFC 1918 活动网卡物理/Wi-Fi 地址，优先默认路由所在出口接口 | 最多 2 条 |
| **95** | `"u"` | UPnP IGD / NAT-PMP（`upnp`） | 路由器返回的公网 IPv4 + 映射外网端口；若路由器处于运营商双层 NAT（返回 `100.64.0.0/10` 或私网 IP）则直接丢弃该无效映射 | 最多 1 条 |
| **85** | `"s"` | STUN 反射地址（`srflx`） | 从同一 P2P 套接字经 STUN Binding 获取的公网 IPv4（必要时含 IPv6）；若与 `"u"` 或 `"6"` 完全重复则去重保留高优先级项 | 最多 2 条 |
| **40** | `"v"` | 外部虚拟组网接口（`vpn_v4`） | 如 Tailscale/ZeroTier `100.64.0.0/10` 等非本地桥接地址，作为低优先级兜底 | 最多 1 条 |

> [!CAUTION]
> **必须硬编码排除的接口与地址（防路由自环风暴）**：
> 1. **自身 `WeSpeakVLAN` 虚拟网卡与 `10.244.0.0/16` 子网**：严禁采集！否则 P2P 打洞包与 `WVL1` 封装包会被 OS 路由回灌至 Wintun TUN 网卡，瞬间制造无限递归封装风暴。
> 2. **环回与链路本地地址**：`127.0.0.0/8`、`::1`、`169.254.0.0/16`、`fe80::/10`、`0.0.0.0`、`::`、组播地址。
> | **3. 本机虚拟化桥接与 IPv6 过渡隧道网卡**：按网卡名与特征过滤或排除 `vEthernet (WSL)`、`vEthernet (Default Switch)`、`DockerNAT`、`VMware Network Adapter VMnet*`、`VirtualBox Host-Only*`、`Npcap Loopback*`、`Teredo*`、`ISATAP*`、`6to4*` 等不可靠或不可跨机路由的适配器。 |
> 4. **总候选数硬上限**：去重排序后严格截断为 **最多 `6` 条**；双端仅做同协议族配对（IPv4 ↔ IPv4、IPv6 ↔ IPv6），且**单 Peer 探测对上限为 `16` 对**，按 `pairPrio = min(localPrio, remotePrio)*256 + max(localPrio, remotePrio)` 降序排列（同 `/24` 局域网 IPv4 对额外加权至最高，确保局域网好友优先走 1 ms 内网直连而非绕公网 Hairpin NAT）。

---

### 4.3 同步打洞与每 Peer 状态机

#### 状态流转图

```mermaid
stateDiagram-v2
    [*] --> Idle: VLAN 已启用但 P2P 未触发
    Idle --> Gathering: Peer 完成 FEAT-029 握手且开启 P2P
    Gathering --> Signaling: 候选就绪 (<= 1.2s)
    Signaling --> ReadyWait: Offer/Answer 交换完毕
    ReadyWait --> Punching: 收到 p2p_go 或 OWD 延时到期
    Punching --> Verifying: 收到合法 WVP1 PROBE_ACK
    Verifying --> Established: 双向探针闭环 + NOMINATE 确认
    Punching --> Fallback: 3.0s 窗口超时或双 sym 快速放弃
    Established --> Rebinding: 来源 AddrPort 变化 (需二次探针验证)
    Rebinding --> Established: 新地址探针验证通过
    Rebinding --> Fallback: 新地址验证失败且原路断链
    Established --> Fallback: 连续 3 次保活超时 (~4.5s) 或硬发送错误
    Fallback --> Gathering: 指数退避到期 (30s→60s→120s→300s, <=4次) 或手动重试
    Established --> Closed: 离开频道 / 对端离开 / 停用 P2P
    Fallback --> Closed: 离开频道 / 对端离开 / 停用 P2P
    Closed --> [*]
```

#### 同步打洞时序图（无碰撞防 Glare + RTT 补偿）

```mermaid
sequenceDiagram
    participant A as Node A (Initiator: UID 较小)
    participant TS as TS3 服务端 (plugincmd 调度)
    participant B as Node B (Responder: UID 较大)

    Note over A,B: 前置条件: 已完成 FEAT-029 hello/hello_ack，共享 PairKeys，暂走 WhisperDataPlane
    par 并行收集候选 (<= 1.2s)
        A->>A: 采集 LAN/IPv6 + UPnP + 可选 STUN (测 NAT 类型)
        B->>B: 采集 LAN/IPv6 + UPnP + 可选 STUN (测 NAT 类型)
    end

    A->>TS: plugincmd wespeak.p2p.v1 op=p2p_offer (签名 + 候选 + cid32_A + nat_A)
    TS->>B: notifyplugincmd p2p_offer
    B->>B: 校验自回显 + Book 同频道 + prime256v1 签名
    B->>TS: plugincmd wespeak.p2p.v1 op=p2p_answer (签名 + 候选 + cid32_B + nat_B)
    TS->>A: notifyplugincmd p2p_answer

    Note over A: 估算单程信令延迟 OWD = RTT_ts3 / 2 (取 [40ms, 250ms])
    A->>TS: plugincmd wespeak.p2p.v1 op=p2p_go (go_ms=OWD)
    TS->>B: notifyplugincmd p2p_go
    Note over A: 等待 OWD 后同步发包
    Note over B: 收到 p2p_go 立即发包

    rect rgb(235, 248, 255)
        Note over A,B: 同步爆发打洞窗口 (3.0s: 前 500ms 每 50ms 一轮，随后每 200ms 一轮)
        A-->>B: UDP WVP1 PROBE (HMAC 鉴权, dst=B 候选)
        B-->>A: UDP WVP1 PROBE (HMAC 鉴权, dst=A 候选)
        B-->>A: UDP WVP1 PROBE_ACK (回显 Nonce + ObservedAddr_A)
        A-->>B: UDP WVP1 PROBE_ACK (回显 Nonce + ObservedAddr_B)
    end

    A->>B: UDP WVP1 NOMINATE (锁定最优低延迟路径)
    B->>A: UDP WVP1 KEEPALIVE_ACK / 确认切换
    Note over A,B: HybridDataPlane 切换至 P2PDataPlane，异步运行 PLPMTUD (1200B → 1320B)
    loop 每 15s 保活 (业务空闲时发送)
        A->>B: UDP WVP1 KEEPALIVE
        B->>A: UDP WVP1 KEEPALIVE_ACK
    end
```

#### 关键状态机规则说明
1. **防信令碰撞（No-Glare）**：沿用 `FEAT-029` 的 `CompareUIDPriority(myUID, peerUID) < 0` 规则，UID 字典序较小的一方固定为 **Initiator**（发 `p2p_offer`、`p2p_go`、`NOMINATE`），较大的一方固定为 **Responder**（发 `p2p_answer`）。彻底消除双端同时发起 Offer 的竞争与额外 `plugincmd` 浪费。
2. **RTT 补偿同步触发**：对于 Port-Restricted NAT 与 IPv6 状态防火墙，首轮包若早到 300 ms 会被对端网关直接丢弃（甚至触发部分网关的 ICMP Port Unreachable 或短时黑名单）。通过 `p2p_go` + `OWD = clamp(RTT_ts3 / 2, 40ms, 250ms)` 延时补偿，双方首轮 `PROBE` 几乎同时击穿各自 NAT，极大提升首轮命中率。
3. **Peer-Reflexive（`prflx`）地址自学习**：当 A 收到来自未知源 `AddrPort` 的合法（HMAC 验证通过）`WVP1 PROBE` 时，立即将该源 `AddrPort` 记为临时 `prflx` 候选并原路回复 `PROBE_ACK`（携带 `ObservedAddr`）。这样即便 STUN 未开启或被部分拦截，只要一端可达，另一端即可自学习真实映射完成双向闭环。
4. **不同 NAT 组合的差异化打洞策略**：
   - **LAN / IPv6 / 双锥形 NAT**：按优先级队列对候选对发射 `WVP1 PROBE`；一旦高优先级路径（如 LAN 或 IPv6）完成双向确认，静默等待 150 ms 选优窗口后由 Initiator 发送 `NOMINATE` 锁定最低 RTT 路径，停止其余探测包。
   - **单侧锥形（`cone`）↔ 单侧对称（`sym`）受限端口预测**：
     - 仅当明确满足“一侧 `nat == cone`、另一侧 `nat == sym` 且测得稳定端口步长 `delta`（如 `+1..+8`）”时启用。
     - `sym` 侧向 `cone` 侧已稳定映射的公网 `(ip, port)` 发包；`cone` 侧在 `srflx_port + delta` 附近小窗口发送探测包（**硬风控上限：最多尝试 `32` 个预测端口、总发包上限 `64` 包、速率限制 `≤ 50 pps`**）。
     - **严禁**大范围盲扫数百/数千端口（避免触发家用路由 IPS 或运营商防火墙封禁本地出口 IP）。3 秒未命中即立刻放弃并切入 `Fallback`。
   - **双侧对称（`sym` ↔ `sym`）**：跳过所有广域网 IPv4 端口猜测，仅快速尝试同网段 LAN IPv4 / 公网 IPv6 / UPnP（如有），若无命中则在 **1.0 s 内快速收敛至 `Fallback`**，绝不空耗资源。
5. **保活、快速断链检测与退避重试**：
   - **稳态保活**：每 **`15 s`** 发送 1 次 `WVP1 KEEPALIVE`（远低于家用路由器常见的 30–60 s UDP NAT 映射超时，保证映射持续存活）；若最近 15 s 内已有双向 `WVL1`/`WVS1` 业务包确认，仍可适当降低冗余但保证每 15 s 至少有一次反向报文印证存活。
   - **快速断链判定**：一旦超过 `15 s` 未收到该 Peer 的任何合法 P2P 入站包，立刻进入快速探活模式——以 `1.0 s` 间隔连续发送 `3` 次 `KEEPALIVE`（总检测窗口 `~3.0–4.5 s`）；全部无回包则立即宣告直连断开并切回 `WhisperDataPlane`。
   - **指数退避防刷屏**：进入 `Fallback` 后，退避间隔依次为 **`30 s → 60 s → 120 s → 300 s`**（附加 `±20%` 随机抖动），单次频道会话内**连续失败 `4` 次后锁定 `Fallback`** 不再自动发起打洞，除非：① 检测到本机网卡/出口 IP 发生变化；② 用户在监控浮层点击「重新尝试直连」；③ 重新进入频道或重连 TS3。彻底杜绝双对称 NAT 环境下死循环刷 `plugincmd`！

---

### 4.4 数据面单套接字魔数分发与 `WVP1` 字节级报文布局

#### 单 UDP 套接字入站魔数分发规则（O(1) 零分配判断）

| 首字节 / 4 字节特征 | 协议归属 | 分发与安全策略 |
| :--- | :--- | :--- |
| `pkt[0] & 0xC0 == 0x00` 且 `len >= 20` 且 `pkt[4:8] == 0x2112A442` | **STUN（RFC 5389）** | 严格匹配正在途中的 `Transaction ID`（12 B），交由 `Gatherer` 解析 `XOR-MAPPED-ADDRESS`；未知 `TxID` 静默丢弃 |
| `pkt[0:4] == "WVP1"`（`0x57 0x56 0x50 0x31`）且 `len >= 34` | **P2P 控制面（`FEAT-031`）** | 按 `ConnID(4B)` 查找目标 Peer → 限速检查 → 常量时间校验尾部 `HMAC-SHA256-16` → 进入状态机处理 |
| `pkt[0:4] == "WVL1"`（`0x57 0x56 0x4C 0x31`）且 `len >= 26` | **VLAN 数据面（`FEAT-029`）** | 仅接受来自已建立 P2P 会话 `activeAddr` 的包，映射出 `fromID` 后直接调用 `vlan.Manager.ConsumeFrame(fromID, pkt, now)` 执行 AES-256-GCM 验签解密 |
| `pkt[0:4] == "WVS1"`（`0x57 0x56 0x53 0x31`）且 `len >= 40` | **屏幕共享媒体面（`FEAT-030`）** | 最小合法包长 `40 B`（`14 B` AAD + `10 B` 内头 + `16 B` GCM Tag）；仅接受来自已建立 P2P 会话 `activeAddr` 的包，映射出 `fromID` 后透传给 `DirectTransport` 注册的 `"WVS1"` 回调 |
| 其他任意数据报 | 未知 / 扫描 / 垃圾包 | **静默丢弃（0 字节响应、不写高频日志）** |

> [!NOTE]
> **与 STUN 的天然无歧义正交性**：ASCII `'W'` 的二进制为 `0101_0111`（高两位 `01`），而 RFC 5389/7983 规定所有 STUN 报文首字节高两位必须为 `00` 且偏移 `4..7` 固定为 Magic Cookie `0x2112A442`。因此同一 UDP 套接字上 STUN 与 `WVP1`/`WVL1`/`WVS1` 在字节层完全正交，零误判风险。

#### `WVP1` 字节级报文结构（Big-Endian，最小 `34 B`）

```text
 0   1   2   3   4   5   6   7   8   9  10  11  12  13  14  15  16  17
+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+
| W | V | P | 1 |TYP|FLG|    ConnID     |           Nonce/Seq           |
+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+---+
|                     Body (0 .. N bytes, 按 TYP 定义)                   |
+-----------------------------------------------------------------------+
|                       HMAC-SHA256-16 (16 bytes)                       |
+-----------------------------------------------------------------------+
```

| 字段 | 偏移 | 长度 | 说明 |
| :--- | :---: | :---: | :--- |
| `Magic` | `0..3` | `4 B` | 固定 `"WVP1"`（`0x57 0x56 0x50 0x31`） |
| `TYP` | `4` | `1 B` | `0x01=PROBE`, `0x02=PROBE_ACK`, `0x03=NOMINATE`, `0x04=KEEPALIVE`, `0x05=KEEPALIVE_ACK`, `0x06=PMTUD_PROBE`, `0x07=PMTUD_ACK`, `0x08=CLOSE` |
| `FLG` | `5` | `1 B` | `bit 0..1`：版本号（当前 `0x01`）；`bit 2`：`UseCandidate`（仅 Initiator 可置 1）；`bit 3..7`：保留须为 0 |
| `ConnID` | `6..9` | `4 B` | **接收方**在 `p2p_offer`/`p2p_answer` 声明的随机 32-bit 目标连接 ID；用于 O(1) 会话路由与 NAT 重绑定后的身份定位 |
| `Nonce/Seq` | `10..17` | `8 B` | `PROBE` 填密码学随机 64-bit 挑战值，`PROBE_ACK` 原样回显；`NOMINATE`/`KEEPALIVE`/`KEEPALIVE_ACK`/`PMTUD_*`/`CLOSE` 填严格单调递增的 64-bit 序号（带 64-bit 防重放滑窗） |
| `Body` | `18..18+N-1` | `N B` | 见下表各类型载荷布局 |
| `HMAC` | 末尾 16 B | `16 B` | `Truncate128(HMAC-SHA256(probeMACKey, pkt[0 : len-16]))`；`probeMACKey` 由 `FEAT-029` X25519 共享密钥经 `HKDF-SHA256` 域分离派生：`info = "wespeak-p2p-v1|probe-mac|" + cid + "|" + loUID + "|" + hiUID + "|" + psid + "|" + dir`（收发双方向独立密钥） |

#### 各 `TYP` 的 `Body` 布局与响应尺寸上限

| `TYP` | 名称 | `Body` 布局 | 总包长 | 安全 / 防放大约束 |
| :---: | :--- | :--- | :---: | :--- |
| `0x01` | `PROBE` | `cand_prio(4B) + tx_ms(4B)` | `42 B` | 验签通过才响应，Per-Source 响应限速 `≤ 10 pps` |
| `0x02` | `PROBE_ACK` | `echo_tx_ms(4B) + addr_fam(1B: 4\|6) + obs_port(2B) + obs_ip(4B\|16B)` | `45 B`（v4）或 `57 B`（v6） | 仅响应已通过 HMAC 的 `PROBE`，供发送方学习 `prflx` 地址与计算 RTT |
| `0x03` | `NOMINATE` | `path_gen(4B) + base_mtu(2B)` | `40 B` | 仅 Initiator 发送，确认双端锁定路径 |
| `0x04` | `KEEPALIVE` | `tx_ms(4B)` | `38 B` | 每 15 s 发 1 次，保活 NAT 映射并测直连 RTT |
| `0x05` | `KEEPALIVE_ACK` | `echo_tx_ms(4B)` | `38 B` | 1:1 响应（1.0× 放大上限） |
| `0x06` | `PMTUD_PROBE` | `probe_size(2B) + zero_padding(probe_size - 36)` | `1200 B` 或 `1320 B` | 仅在 `Established` 后异步发 2–3 次探测，置 `DF` 标志 |
| `0x07` | `PMTUD_ACK` | `acked_size(2B)` | **`36 B`** | **绝不回显大包！** 对 `1320 B` 探测仅回 `36 B`（`< 0.03×`），彻底杜绝反射放大 |
| `0x08` | `CLOSE` | `reason(1B)` | `35 B` | 通知对端立即回退 `WhisperDataPlane` 并释放映射 |

#### 防反射放大、地址迁移校验与路径 MTU 探测（PLPMTUD）
1. **零未认证放大**：任意未命中有效 `ConnID` 或 `HMAC-SHA256-16` 校验失败的 UDP 包直接丢弃，绝不回包（放大系数 = **`0×`**）。
2. **NAT 重绑定 / 地址迁移验证**：若已处于 `Established` 的 Peer 突然从新源地址 `newAddr` 发来合法的 `WVP1`/`WVL1` 包（例如移动热点/光猫 NAT 端口重映射），**严禁直接把发送目标改成 `newAddr`**（防伪造源 IP 劫持会话）。必须先向 `newAddr` 发送 1 条带新随机 `Nonce` 的 `WVP1 PROBE`，仅当收到来自 `newAddr` 且回显匹配 `Nonce` 的 `PROBE_ACK` 后，才原子更新 `activeAddr = newAddr`。
3. **两档路径 MTU 探测（RFC 8899 精简 PLPMTUD）**：
   - **安全初始地板：`1200 B` UDP 载荷**（同时避开 IPv6 最小 MTU `1280 B - 48 B = 1232 B` 与主流 VPN/PPPoE/CGNAT 隧道封装，永不触发 IP 层分片）。此时 `WVL1` 单帧净荷上限为 `1200 - 10 - 16 = 1174 B`。
   - **升级探测：`1320 B` UDP 载荷**（在 Windows 上通过 `IP_DONTFRAGMENT` / `IPV6_DONTFRAG` 套接字选项发送 2–3 次 `PMTUD_PROBE`）：
     - 若探测成功收到 `PMTUD_ACK(1320)`（95%+ 的以太网/PPPoE/标准 IPv6 链路均支持）：将该 Peer 的 `MaxPayload` 动态提升至 **`1306 B`**。由于 `FEAT-029` Windows Wintun TUN 固定 `MTU = 1280 B`，加上 `WVL1` 头（`10 B`）和 GCM Tag（`16 B`）恰好为 **`1306 B`**，从而实现**全尺寸 `1280 B` IPv4 数据包 100% 单包零分片传输，彻底摆脱 3 分片与非官方 `-jumbo` 依赖**！
     - 若 `1320 B` 探测失败（遇到小 MTU 隧道或 IPv6 `1280 B` 瓶颈）：稳态保持 `1200 B` 地板（绝大多数游戏控制包 `< 1174 B` 仍零分片，满尺寸 `1280 B` TCP 段拆为 2 片，依然显著优于 Whisper 的 3 分片）。
   - **黑洞降级保护**：若已升级至 `1306 B` 后出现“大包（`> 1200 B`）持续丢包但 `38 B` `KEEPALIVE` 正常”的 PMTU 黑洞迹象（如上层 `WVL1` 探测或大包无响应），自动回退至 `1200 B` 地板。

---

## 5. 双通道仲裁与平滑回退机制（`HybridDataPlane`）

### 5.1 实现 `internal/vlan.DataPlane` 接口

核查 [internal/vlan/dataplane.go](../internal/vlan/dataplane.go#L25-L33)，现有接口为：
```go
type DataPlane interface {
    MaxPayload(targets []protocol.ClientId) int
    Send(targets []protocol.ClientId, frame []byte) error
    Close() error
}
```

`HybridDataPlane` 包装既有的 `*WhisperDataPlane` 与新增的 `*P2PManager`（内部维护无锁 `atomic.Pointer` 路由快照表），无缝插入 `vlan.Manager`：

1. **`MaxPayload(targets []protocol.ClientId) int`**：
   - 单播（`len(targets) == 1`）：若目标 Peer 为 P2P `Established`，返回该 Peer 当前有效 P2P 净荷上限（`1200` 或 `1306`）；否则返回 `whisper.MaxPayload(targets)`（标准 `480 B` 或 `-jumbo 1380 B`）。
   - 组播/广播（`len(targets) > 1`）：返回全部目标中 **`min(perPeerMaxPayload)`**。例如 3 个 Peer 中有 2 个走 P2P（`1306 B`）、1 个因对称 NAT 回退 Whisper（`476 B`），则本次群发广播按 `476 B` 切片/封装，确保一次组播加密对所有目标均合法可发，绝不触发 `ErrPayloadTooLarge`。
2. **`Send(targets []protocol.ClientId, frame []byte) error`**：
   - 热路径按目标拆分：所有 `Established` 的目标直接经单 UDP 套接字 `WriteToUDPAddrPort(frame, peer.activeAddr)` 发出；其余未建链目标收集至 `whisperTargets`，合并为 **1 次** `whisper.Send(whisperTargets, frame)` 调用发出。
   - 若某 P2P 目标发送时遇到内核硬错误（如 `WSAEHOSTUNREACH` / `WSAENETUNREACH`），立即触发异步断链检查；若 `len(frame) <= whisper.MaxPayload([]ClientId{id})`，当帧直接顺延回退至 `whisper.Send` 发出，避免不必要的单帧丢失；若超长（例如 `1306 B` 帧），则丢弃该帧并瞬间将该 Peer 切回 `PathWhisper`，下一帧起 `Manager` 即自动按 Whisper MTU 分片重传。
3. **可选扩展接口 `PathAwareDataPlane`**：
   - 在不破坏现有 `DataPlane` 签名的前提下，新增可选断言接口 `IsDirect(targets []protocol.ClientId) bool`（或将限速逻辑拆为路径感知），使 `Manager` 知道本次发送是走 P2P 还是走 TS3 Whisper。

### 5.2 代码级核实：零 `epoch` 冲突、防重放滑窗与分路流控

经逐行核查 [internal/vlan/manager.go](../internal/vlan/manager.go#L1254-L1620)、[internal/vlan/crypto.go](../internal/vlan/crypto.go#L412-L482)、[internal/vlan/limiter.go](../internal/vlan/limiter.go) 与 [client/vlan.go](../client/vlan.go#L368-L405)，发现并解决以下 **5 个关键工程边界问题**：

| 核查发现 | 问题根因 | `FEAT-031` 解决方案 |
| :--- | :--- | :--- |
| **1. RX 入口耦合 TS3 5 字节语音头** | `Manager.TryConsumeWhisper`（[manager.go](../internal/vlan/manager.go#L1254)）硬编码先剥离 `vproto.S2CVoiceHeaderSize (5 B)` 再读取 `fromID` 与 `WVL1`；P2P UDP 包无此 5 字节头。 | 抽离公共内部方法 `Manager.ConsumeFrame(fromID protocol.ClientId, data []byte, receivedAt time.Time) bool`。`TryConsumeWhisper` 剥离 5 字节头后调用之；`P2PSocket` 收到 `"WVL1"` 并经会话地址表校验映射出 `fromID` 后，直接调用同一个 `ConsumeFrame`。 |
| **2. 密钥 `epoch` 与 Nonce 唯一性** | 若双路径各自维护加密状态，切换瞬间极易出现 `epoch` 错位或 Nonce 复用。 | **双路径严格共享同一套 `PairKeys` 与 `GroupKeyState`**！`Seq` 在 `Manager` 加密层单一单调递增，与底层的 `HybridDataPlane` 选路完全解耦，**从数学上杜绝 `epoch` 冲突与 AES-GCM Nonce 复用**。 |
| **3. 切换瞬间快慢路径乱序撞穿 `64-bit` 防重放滑窗** | 现有 `ReplayWindow`（[crypto.go](../internal/vlan/crypto.go#L412)）仅 `64-bit`。当路径从慢速 `Whisper`（如 60 ms RTT）切至高速 `P2P`（如 10 ms RTT、1000+ pps）时，25 ms 差分单程延迟内新路径可能抢先到达 `> 64` 帧，导致最后几帧在途 Whisper 尾包（含分片尾片）被误判重放丢弃。 | ① 将 `ReplayWindow` 无痛扩容为 **`256-bit`（4 × `uint64` 位图，仅 32 B，零分配）**，从容吸收高带宽路径切换乱序；② 路径切换增加**滞回（Hysteresis）**：升级需 `PROBE` 闭环 + `NOMINATE` 确认；降级回退 Whisper 后至少冷静 `15 s` 不抖动切回。 |
| **4. 全局 `250 pps / 200 KB/s` 令牌桶锁死 P2P 带宽** | `Manager.SendUnicast`（[manager.go](../internal/vlan/manager.go#L1430)）在调用 `dp.Send` 前统一扣除 `250 pps / 200 KB/s` 令牌桶（原为保护 TS3 主服防刷屏），若不区分路径，打通 P2P 后速度仍被锁死在 `200 KB/s`！ | 改造为**路径感知限速**：走 `Whisper` 路径的流量继续受 `250 pps / 200–320 KB/s` 及 `YieldToVoice` 约束；走 `P2P` 直连的流量使用独立高带宽安全保护桶（默认 **`3000 pps / 8 MB/s`**，仅防本地环路/缓冲区膨胀，且**不触发 `YieldToVoice`**）。 |
| **5. 静音/闭麦与无音频硬件时的瞬时回退黑洞** | 核查 [client/vlan.go](../client/vlan.go#L368) 与 Phase 0 `hw-probe` 实服 10/10 矩阵：闭源 `ts3server` 在 `client_input_muted=1`、`client_output_muted=1`、发送端 `client_input_hardware=0` 或接收端 `client_output_hardware=0` 时均 100% 静默丢弃 `VoiceWhisper`。 | **已在 Phase 1 落地**：即使全员已升级 P2P 直连，`_vlan` 激活期间仍保持本机静音/闭麦与服务端硬件标志为 `1`（`serverInputHWDeferred` / `serverOutputHWDeferred`，同步覆盖 `client/voice.go` 硬件上报与重连对齐），退出/离房后恢复真实状态。 |

---

## 6. 候选收集纯 Go 实现要点（`CGO_ENABLED=0`）

### 6.1 依赖策略与选型取舍

当前 [go.mod](../go.mod) 为 Go `1.27.4`，坚持 `CGO_ENABLED=0`。对比自研最小子集与引入外部第三方库：

| 能力模块 | 纯 Go 标准库自实现（推荐方案） | 引入第三方库（备选参考） | 选型取舍说明 |
| :--- | :--- | :--- | :--- |
| **STUN RFC 5389 Binding** | ~180 行纯 Go（`encoding/binary` + `crypto/rand` + `net/netip`） | `github.com/pion/stun/v3` | 我们只需 20 字节 Binding Request 与解析 `XOR-MAPPED-ADDRESS (0x0020)` / `MAPPED-ADDRESS (0x0001)`，无需 TURN/ICE-TCP/TLS/长凭证，**零新依赖**即可完成且完全复用同一 `P2PSocket` 读循环。 |
| **NAT-PMP (RFC 6886)** | ~140 行纯 Go（向网关 UDP `5351` 发送 2 B/12 B 二进制包） | `github.com/jackpal/go-nat-pmp` | 协议极其简单固定，自研易控超时与退出清理。 |
| **UPnP IGD 端口映射** | ~250 行纯 Go（SSDP `M-SEARCH` 组播 + `net/http` + `encoding/xml` SOAP `AddPortMapping`/`DeletePortMapping`/`GetExternalIPAddress`） | `github.com/huin/goupnp` | `goupnp` 体积偏大且拉入多层代码生成；自研覆盖 95%+ 常见 `WANIPConnection:1/:2` 与 `WANPPPConnection:1` 路由器，并可内置严格 SSRF 防护。仅当后续实测发现大量冷门路由器 XML 方言时再评估按需替换。 |

**结论**：`FEAT-031` Phase 1–2 **新增零第三方依赖**，保持 `go.mod` 与构建产物极度精简，零 CGO 风险。

### 6.2 STUN（RFC 5389）最小实现与双服务器 NAT 探测
- **报文格式**：仅构造 20 B `Binding Request`（Type `0x0001`, Length `0x0000`, Magic Cookie `0x2112A442`, 随机 12 B `TransactionID`），经由主 `P2PSocket` 发出，避免映射端口不一致。
- **双服务器 NAT 映射行为判定**：
  - 内置高可用公共 STUN（Phase 0 实测双栈全通：`stun.cloudflare.com:3478`、`stun.nextcloud.com:3478`；IPv4-only 可用：`global.stun.twilio.com:3478`；国内多台 STUN 在 PC1 网络超时，故 IPv6 探测默认使用 `DefaultIPv6STUNServers` 跳过无 AAAA 记录的 Twilio），同时允许用户在折叠高阶区自定义 `host:port` 列表。
  - 候选收集时向其中 **2 个不同公网 IP 的 STUN 服务器**各自发 1 次请求（单次超时 `1.2 s`，总并行收集不阻塞超过 `1.5 s`）：
    - 两台返回完全相同的 `(extIP, extPort)` → 判定 **`nat = "cone"`**（Endpoint-Independent Mapping，双锥形打洞主力场景）。
    - `extIP` 相同但 `extPort` 不同 → 判定 **`nat = "sym"`**（Endpoint-Dependent Mapping），记录 `delta = port2 - port1`（若 `|delta| <= 16` 记为递增型对称 NAT 提示）。
    - 仅 1 台响应 → 判定 **`nat = "unknown"`**（仍上报该 `srflx` 尝试常规打洞）。
- **跨端口分桶（假 `sequential`）检测**：实测发现部分企业/校园/运营商 NAT 在 `dstPort=3478` 上呈现规整递增（如 PC1：`3825→3836→3847`，`+11`），但在非 `3478` 目标端口（如 `443`→`27882`、`80`→`27926` 或对端高端口）会跳入完全无关的端口池。因此在判定为 `cone` 或小步长 `sym`（`|delta| <= 16`）后，`nat-probe` 与 `liveSTUNProber` 会复用同一 socket 追加 1 次非 `3478` STUN 探测（`DefaultNon3478STUNServers`：`stun.nextcloud.com:443`、`stun.relay.metered.ca:80`）；若跳出阈值（`diff > max(64, 4×|delta|)`），立即标记 `port_bucketed`（`liveSTUNProber` 将 `delta` 清零），直接跳过无效的 64 包预测并更快回退 `WhisperDataPlane`。
- **隐私保护与完全关闭 STUN 模式**：
  - 提供独立配置开关 `P2PEnableSTUN`（允许用户关闭）。
  - **当 `P2PEnableSTUN == false` 时**：客户端**绝对不向任何第三方公网 STUN 服务器发出任何 DNS/UDP 请求**，自动运行于「纯内网 / 公网 IPv6 / 本地路由器 UPnP 模式」，彻底满足极致隐私或离线内网环境诉求。
  - 开启时实施结果缓存与冷却（至少 `30 s` 内不重复探测同一本地端口），绝不高频刷公共 STUN 服务。

### 6.3 UPnP IGD 与 NAT-PMP 最小实现、SSRF 防护与退出清理
- **发现与映射**：
  1. 通过本地默认网关所在接口发 1 次 SSDP `M-SEARCH`（`239.255.255.250:1900`，`MX: 1`，目标 `urn:schemas-upnp-org:device:InternetGatewayDevice:1` 与 `:2`，总超时 `800 ms`），同时向默认网关 UDP `5351` 试探 NAT-PMP。
  2. **严格 SSRF 校验**：解析 SSDP 响应头 `LOCATION` URL 时，强制校验其 Host 必须是合法 IPv4 私有网段地址且与本机默认网关处于同一子网（拒绝任何公网 IP、域名重定向、`127.0.0.1` 或非 `http` 协议），并将 XML 响应体限制在 `≤ 64 KiB`、HTTP 超时 `≤ 1.0 s`。
  3. 仅当路由器返回的 `ExternalIPAddress` 为真实公网单播 IP（非 RFC 1918 私网且非 `100.64.0.0/10` CGNAT）时，才发起 UDP `AddPortMapping`（优先申请 `ExternalPort == LocalPort`，租约 **`300 s`**，描述 `"WeSpeak P2P"`）并将结果加入 `"u"` 候选。
- **租约续期与退出清理**：
  - 活跃期间每 **`180 s`**（租约 60%）后台静默续期一次。
  - 关闭 P2P、离开 `_vlan` 频道、切频道、断开服务器或进程优雅退出时，立即发送 `DeletePortMapping`（或 NAT-PMP `lifetime = 0`）释放端口映射（设 `500 ms` 退出清理超时，不阻塞关机）。即便进程异常崩溃，短租约 `300 s` 也会在 5 分钟内由路由器自动回收。

### 6.4 IPv6 公网单播、临时隐私地址与状态防火墙
- 现代中国宽带与移动网络已广泛分配公网 `/64` IPv6 地址，**IPv6 是绕开运营商 IPv4 CGNAT 最有效的零中继手段**。
- Windows 默认启用 RFC 4941 临时隐私地址（Temporary IPv6 Address），网卡上常同时存在多个状态不同的 IPv6 地址（`Preferred` / `Deprecated` / `Tentative`）。候选收集器应：
  1. 在 Windows 上优先通过 `iphlpapi!GetAdaptersAddresses`（复用仓库已有 `golang.org/x/sys/windows`，零 CGO）筛选 `DadState == IpDadStatePreferred` 且 `PreferredLifetime > 0` 的全局单播地址，优先选当前活跃出站地址（最多取 2 条）；
  2. 忽略链路本地（`fe80::/10`）与本地唯一地址 ULA（`fc00::/7`）；
  3. 依赖第 4.3 节 `p2p_go` 同步双发 `WVP1 PROBE`，双向穿透家用光猫默认开启的 IPv6 入站状态防火墙（RFC 6092）。

---

## 7. 极简 UI 与隐私告知设计

严格遵循现有 `VLANSettings` 卡片（[internal/gui/views/vlan_section_desktop.go](../internal/gui/views/vlan_section_desktop.go)）、频道监控条/浮层（[internal/gui/components/vlan_strip.go](../internal/gui/components/vlan_strip.go)）以及 `TestNoTechnicalJargonInUserFacingUI`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L149-L202)）的文案规范：**用户可见界面全部使用通俗中文，不泄露 `STUN`、`ICE`、`NAT`、`UDP`、`WVP1`、`Symmetric`、`Cone`、`UPnP`、`MTU`、`NP=0` 等底层网络/协议术语**。

### 7.1 设置页极简控件布局（嵌入「实验性虚拟局域网」折叠卡片）

1. **核心开关（唯一常显项，默认关闭）**：
   - 标题：`优先点对点直连（实验性）`
   - 副标题：`在 _vlan 频道内尝试与好友建立直连通道，以降低延迟并提升游戏联机与屏幕共享流畅度；无法直连时自动回退服务器转发。`
2. **首次开启独立隐私风险弹窗（持久化 `P2PAcceptedPrivacyRisk`）**：
   - 标题：`开启点对点直连？`
   - 正文（人话透明告知）：
     - `• IP 地址可见性：开启后，您的公网和局域网 IP 地址会告知同一 _vlan 频道内同样开启此功能的成员，以便尝试建立直连。请仅在信任的好友频道中使用。`
     - `• 并非所有网络均可直连：受宽带运营商与路由器环境限制，部分网络下直连可能失败，届时会自动回退到服务器转发，不影响正常通话与联机。`
     - `• 仅保存在本机：此开关不会写入服务器；关闭开关或离开 _vlan 频道后立即断开直连。`
   - 按钮：`取消` / `已知晓风险并开启`
3. **默认收起的「高级连接选项」子折叠区（面向进阶用户，普通用户无需关心）**：
   - 开关：`允许使用公网地址探测服务`（默认开；关闭后仅尝试局域网与 IPv6 直连，不访问任何外部探测服务器）
   - 开关：`允许路由器自动端口映射`（默认开）
   - 文本输入框：`自定义探测服务器地址`（占位符：`留空使用内置默认，多个地址用逗号分隔`）

### 7.2 频道条与 330 px 监控浮层展示（含防主播泄密设计）

- **单 Peer 路径状态徽章**（位于监控浮层对端列表每行右侧，替代底层模式细节）：
  - `局域网直连`（绿色徽标，对应 `PathP2PLAN`）
  - `直连`（绿色徽标，对应 `PathP2PV6` / `PathP2PUDP`）
  - `连接尝试中`（蓝色徽标，打洞窗口内，流量暂走兼容转发）
  - `兼容转发`（中性灰/琥珀色徽标，已自动回退 `WhisperDataPlane`）
- **频道条摘要增强**：当全部或部分对端已直连时，在延迟旁轻量化显示 `直连` 或 `混合转发` 小圆点标签，不增加条带拥挤度。
- **操作与隐私防泄密**：
  - 当存在处于 `兼容转发` 的节点且已开启直连开关时，监控浮层底部提供轻量按钮：`重新尝试直连`（调用 `RetryP2P` 重置退避计数）。
  - **严格脱敏展示**：监控浮层与设置页**默认不显示任何对端或本机的原始公网 IP 地址**，仅展示路径类型、RTT、丢包与收发速率，防止用户在屏幕共享（`FEAT-030`）或直播/截图时意外泄露自己或好友的真实公网 IP！

---

## 8. 仓库集成方案与编译/契约边界

### 8.1 最小侵入文件变更清单

| 文件 / 包路径 | 变更性质 | 具体改动与职责 |
| :--- | :---: | :--- |
| `internal/vlan/p2p_protocol.go` | 新增 | `//go:build !android && !ios`；`wespeak.p2p.v1` JSON 消息定义、`P2PSignDigest` 签名/验签、紧凑候选编解码（`≤ 1024 B`） |
| `internal/vlan/p2p_wire.go` | 新增 | `WVP1` 字节级编解码、HKDF 探针密钥派生、`HMAC-SHA256-16` 鉴权、防放大/防重放规则与 4 字节魔数分发常量 |
| `internal/vlan/p2p_stun.go` | 新增 | 纯 Go RFC 5389 STUN Binding Request/Response 编解码与双服务器 NAT 类型（`cone`/`sym`/`delta`）探测 |
| `internal/vlan/p2p_upnp.go` | 新增 | 纯 Go UPnP IGD（SSDP + SOAP + SSRF 校验）与 NAT-PMP 最小端口映射、180 s 续期与退出清理 |
| `internal/vlan/p2p_gather.go` | 新增 | 本地网卡 IPv4/IPv6 采集、`WeSpeakVLAN`（`10.244.0.0/16`）与虚拟桥接网卡硬排除、候选去重排序 |
| `internal/vlan/p2p_socket.go` | 新增 | 单双栈 UDP 套接字（失败降级 `udp4`/`udp6`）、入站 STUN/`WVP1`/`WVL1`/`WVS1` 零分配分发、Windows `DF` 选项封装 |
| `internal/vlan/p2p_manager.go` | 新增 | 每 Peer 状态机、无碰撞 Offer/Answer、`p2p_go` RTT 补偿同步触发、受限 `cone↔sym` 预测、15 s 保活、地址迁移验证、PLPMTUD、退避重试与 `DirectTransport` 实现 |
| `internal/vlan/p2p_dataplane.go` | 新增 | `HybridDataPlane` 实现 `DataPlane` + 路径感知限速（Whisper `250 pps` vs P2P `3000 pps / 8 MB/s`）与零感回退 |
| `internal/vlan/p2p_nat_mock_test.go` | 新增 | 离线可编程 NAT 转发器测试框架（Full Cone / Restricted / Port-Restricted / Symmetric / IPv6 Stateful FW + 损伤注入） |
| [internal/vlan/manager.go](../internal/vlan/manager.go) | 微改 | ① 抽离 `ConsumeFrame(fromID, data, at)` 供 `Whisper` 与 `P2P` 共享；② 暴露 `DeriveP2PProbeKey` 与路径感知限速钩子；③ 对端离开/过期/切频道/停用同步回调 `P2PManager` |
| [internal/vlan/crypto.go](../internal/vlan/crypto.go) | 微改 | 将 `ReplayWindow` 从 `64-bit` 扩展为 `256-bit`（4×`uint64`），保留全部原有方法签名 |
| [internal/vlan/dataplane.go](../internal/vlan/dataplane.go) | 微改 | 保留原有 `DataPlane` 不变，追加可选 `PathAwareDataPlane` 辅助接口 |
| [client/client.go](../client/client.go) | 微改 | `case *protocol.PluginCommand:`（L1031）继续交由 `c.handleVLANPluginCommand`（内部按 `m.Name` 路由至 `vlan.Manager` 或 `p2pManager`）；在 `SendPluginCmd` 路径增加跨模块总频控保护（`≤ 4/s, burst 8`） |
| [client/vlan.go](../client/vlan.go) & [client/vlan_stub.go](../client/vlan_stub.go) | 微改 | `VLANConfig` 增设 `P2P` 子配置；`VLANPeerInfo` 增设 `PathMode`/`P2PState`/`P2PMTU`/`DirectRTTMs`；暴露 `RetryVLANP2P` 与 `VLANDirectTransport()`（供 `FEAT-030` 调用）；`vlan_stub.go` 保持移动端零导入空实现 |
| [storage/settings.go](../storage/settings.go) | 微改 | `VLANSettings`（L90）新增 `P2PAcceptedPrivacyRisk`、`P2PEnabled`、`P2PEnableSTUN`（默认 true）、`P2PEnableUPnP`（默认 true）、`P2PCustomSTUNServers` 及 `Validate()` 校验 |
| [service/vlan_service.go](../service/vlan_service.go) | 微改 | 扩展 `VLANUpdateConfigReq`/`VLANConfigResp`/`VLANPeerDTO`/`VLANStatusResp`（纯 JSON camelCase 字段、无 `time.Duration`、零内部类型泄漏）；新增 `RetryP2P(ctx, VLANRetryP2PReq) (VLANStatusResp, error)` |
| [internal/gui/views/vlan_section_desktop.go](../internal/gui/views/vlan_section_desktop.go) & [internal/gui/components/vlan_strip.go](../internal/gui/components/vlan_strip.go) | 微改 | 设置页隐私弹窗、主开关、折叠高阶连接选项；监控浮层节点路径标签与「重新尝试直连」按钮 |
| `cmd/ts3vlan/` | 微改 | 新增 `-p2p`、`-p2p-no-stun`、`-p2p-no-upnp`、`-p2p-stun` 实验 CLI 参数与 P2P 路径/PLPMTUD 诊断输出 |

### 8.2 编译与契约门禁清单

每次迭代合入前必须全绿通过以下验证门禁：
1. **核心与竞态测试**：`CGO_ENABLED=0 go test -race ./internal/vlan/... ./client/... ./service/...`
2. **移动端零导入隔离**：`TestMobileDoesNotImportVLANPackage`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L112-L147)）及真实交叉编译 `GOOS=android GOARCH=arm64 CGO_ENABLED=0 go build ./cmd/ts3android`
3. **GUI 分层与无术语守卫**：
   - `TestGUIConsumesOnlyServicePackage`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L31-L68)）
   - `TestAndroidDoesNotImportDesktopPackage`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L72-L108)）
   - `TestNoTechnicalJargonInUserFacingUI`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L149-L202)，建议同步将 `STUN`、`WVP1`、`WVS1`、`Symmetric NAT` 等新增内部术语加入禁用列表）
   - `TestNoUnorderedMapIterationInUIViews`（[cmd/ts3gui/contract_test.go](../cmd/ts3gui/contract_test.go#L540-L595)）
4. **Service 绑定零泄漏契约**：`TestMyGoBindingContractAndZeroInternalTypeLeak`（[service/contract_test.go](../service/contract_test.go#L22-L212)）——新增 DTO 严格使用 `camelCase` JSON tag、毫秒数值字段（不用 `time.Duration`）、零内部包类型引用。
5. **CLI 边界守卫**：`TestCLIConsumesOnlyServicePackage`（[cmd/ts3cli/commands_test.go](../cmd/ts3cli/commands_test.go#L21)）不受影响（实验 CLI 入口继续保留在 `cmd/ts3vlan/`）。

---

## 9. 安全与风险清单

| 风险项 | 潜在危害 | 工程缓解措施与硬性红线 |
| :--- | :--- | :--- |
| **1. 真实公网/内网 IP 暴露** | 恶意同频道陌生人定位用户地理位置或实施 DDoS 攻击；主播截图/共享屏幕时意外露 IP | ① **默认关闭** + 独立隐私风险确认弹窗；② 仅向同 `_vlan` 白名单成员单播交换候选；③ UI 监控浮层默认完全隐藏原始公网 IP 仅展示路径类型 |
| **2. 公网端口扫描 / 伪造源地址 / 反射放大（DDoS）** | 监听的 UDP 端口被公网扫描器利用作放大器，或攻击者伪造源 IP 劫持会话 | ① 单 UDP 端口 + 首 4 字节魔数过滤；② `WVP1` 强制 `HMAC-SHA256-16` 校验，未通过**零字节响应（0× 放大）**；③ `PMTUD_ACK` 固定 `36 B`（`< 0.03×`）；④ Per-Source 限速 `≤ 10 pps`；⑤ 地址迁移须经新地址 `PROBE`/`PROBE_ACK` 二次挑战确认 |
| **3. 控制面信令伪造或服务端篡改候选** | 恶意的第三方或被劫持服务端伪造候选将流量导向蜜罐或第三方受害者 | 复用 `prime256v1` ECDSA 签名覆盖 `cid`、`uid`、`psid`、`cid32`、全部候选列表 `c` 与 `ts`，叠加 `Book` 同频道实时校验与自回显过滤 |
| **4. UPnP 路由器兼容性、SSRF 与端口残留** | 伪造 SSDP 响应诱导客户端请求内网敏感服务；异常退出后路由器残留永久端口映射 | 严格限制 `LOCATION` 必须为本机默认网关同网段私网 IP 且 XML `≤ 64 KiB`；映射租约固定 `300 s` + 180 s 续期 + 优雅退出 `DeletePortMapping`；UPnP 异常完全静默降级不阻塞打洞 |
| **5. 运营商 IPv4 CGNAT / 双侧对称 NAT** | 广域网 IPv4 无中继无法穿透；若无限制重试将引发 `plugincmd` 刷屏或被 IPS 封禁 | 双 `sym` 跳过广域网盲猜直接快速收敛回退；`cone↔sym` 端口猜测硬上限 `32 端口 / 64 包 / 50 pps`；失败指数退避 `30s→60s→120s→300s` 且连续 4 次后锁定 `Fallback` |
| **6. Windows 防火墙与第三方安全软件拦截** | 入站探测被阻断导致打洞失败或频繁弹出拦截警告 | 采用单双栈套接字最小化系统交互；利用双端同步出站打洞自动在 Windows 状态防火墙建立放行表项；诊断日志明确区分“未收到任何入站（可能被本机防火墙拦截）”与“单向可达” |
| **7. 多网卡、VPN 分流与 Wintun 自环选路** | 采集到 `WeSpeakVLAN` TUN IP 导致包自环死循环；或选错 Docker/WSL 虚拟网卡 | 硬排除自身 `WeSpeakVLAN` 适配器及 `10.244.0.0/16` 子网；排除回环/链路本地/WSL/Docker/VMware 内部桥接网卡；同 `/24` LAN 与公网 IPv6 优先排序 |
| **8. `client_*_hardware=0` 回退边界已证实** | `FEAT-029` 已确认 `client_*_muted=1` 会导致闭源 `ts3server` 丢弃 `VoiceWhisper`；2026-12-29 Phase 0 `hw-probe` 10/10 实服矩阵进一步**实锤**：发送端 `client_input_hardware=0` 或接收端 `client_output_hardware=0` 同样导致 **100% 丢包**（另一侧标志为 `0` 不影响） | **已在 Phase 1 落实缓解**：扩展 `client/vlan.go` 的 `serverMuteDeferred` 覆盖 `serverInputHWDeferred` / `serverOutputHWDeferred`，并在 `client/voice.go` 上报循环与重连同步中拦截；退出 `_vlan` 时恢复真实硬件标志 |
| **9. 多模块 `plugincmd` 叠加触发 `524` 防刷屏** | `vlan` + `p2p` + `screen` 同时发信令可能突破 TS3 `command_block=150` | 三模块独立令牌桶 + `client` 共享总闸门（`≤ 4/s, burst 8`）+ 优先级队列 + 统一 `524` 退避冷却；稳态 P2P 保活全走 UDP `WVP1`，`plugincmd` 消耗归零 |
| **10. 运行时 PMTU 骤降形成黑洞** | 升级至 `1306 B` 后若中间链路切换至小 MTU 隧道，大包静默丢失而 `38 B` 保活正常 | 初始以 `1200 B` 地板建链，PLPMTUD 验证通过后才升至 `1306 B`；运行中若检测到大包连续无响应但保活正常，自动降级回 `1200 B` 地板 |

---

## 10. 分阶段开发、离线 Mock 测试与真实跨网验收计划

### 10.1 离线可编程 NAT 模拟器单元测试方案（核心验证设施）

为避免将 NAT 打洞状态机与边界逻辑完全寄托在脆弱的真机跨网手工测试上，Phase 1 在 `internal/vlan/p2p_nat_mock_test.go` 中构建纯 Go 内存/环回（`127.0.0.1`）可编程 NAT 转发器 `mockNATRouter`，支持在 `CGO_ENABLED=0 go test -race ./internal/vlan/...` 下秒级全自动执行：

```mermaid
flowchart LR
    NA["Node A (vlan.Manager + P2PManager + HybridDataPlane)"] <-->|"127.0.0.1 内网口"| NATA["mockNATRouter A (可配置 FullCone / Restricted / PortRestricted / Symmetric / IPv6FW)"]
    NATA <-->|"模拟公网 (延迟 / 抖动 / 丢包 / MTU 截断)"| WAN["模拟公网交换 + mockSTUN1 / mockSTUN2"]
    WAN <-->|"模拟公网"| NATB["mockNATRouter B (独立配置 NAT 类型与步长)"]
    NATB <-->|"127.0.0.1 内网口"| NB["Node B (vlan.Manager + P2PManager + HybridDataPlane)"]
    NA <-->|"plugincmd + Whisper 回退"| TS3M["internal/ts3mock.Server"]
    NB <-->|"plugincmd + Whisper 回退"| TS3M
```

#### 模拟器支持的 5 种行为模型与损伤注入
1. **`FullConeNAT`**：同一 `(srcIP, srcPort)` 固定映射到同一外网端口，任意外部 IP/端口发来的包均放行。
2. **`AddressRestrictedNAT`**：固定端口映射，仅放行本端曾发过包的目标公网 IP 回包。
3. **`PortRestrictedNAT`**：固定端口映射，仅放行本端曾发过包的精确 `(dstIP, dstPort)` 回包（核心打洞同步测试场景）。
4. **`SymmetricNAT`**：按 `(srcIP, srcPort, dstIP, dstPort)` 分配不同外网端口，支持配置 `mode=sequential(delta=+1/+2)` 与 `mode=random`。
5. **`IPv6StatefulFirewall`**：不改写地址端口，但丢弃所有未先由内向外建立 5 元组状态表项的入站包。
6. **可编程损伤引擎**：单向/双向固定延迟与抖动、指定概率丢包、**MTU 硬截断**（如丢弃 `> 1240 B` UDP 载荷以验证 PLPMTUD 回退 `1200 B`）、运行中**一键触发 NAT 端口重映射**（验证地址迁移二次校验）以及**一键阻断全量 P2P UDP**（验证 `≤ 5 s` 回退 `WhisperDataPlane`）。

#### 离线自动化必测矩阵

| 用例编号 | 拓扑 / 故障场景 | 预期验收断言 |
| :--- | :--- | :--- |
| `T-NAT-01` | `PortRestricted ↔ PortRestricted`（含 40 ms 延迟） | 同步打洞在 `< 1.5 s` 内 `Established`；`1280 B` WVL1 零分片直通；`ctrlFlood524 == 0` |
| `T-NAT-02` | `FullCone ↔ Symmetric(delta=+1)` | 受限端口预测命中并建链；总预测探测端口 `≤ 32`、总发包 `≤ 64` |
| `T-NAT-03` | `Symmetric(random) ↔ Symmetric(random)` | 检测到双 `sym` 后 `< 1.2 s` 快速回退 `WhisperDataPlane`；业务 `DataPing` 持续可达；后续按指数退避最多重试 4 次后静默锁定，不刷 `plugincmd` |
| `T-NAT-04` | `IPv6StatefulFirewall ↔ IPv6StatefulFirewall`（关闭 STUN） | 零 STUN 发包，经同步打洞建链 `PathP2PV6` 并稳定传输 |
| `T-MTU-01` | 公网链路硬截断 `> 1240 B` UDP | 建链以 `1200 B` 运行，`1320 B` `PMTUD_PROBE` 失败后稳态保持 `1200 B`；不截断时自动升至 `1306 B` 实现 `1280 B` 零分片 |
| `T-FAIL-01` | 稳态运行 1000 pps 流量中突然阻断全部 P2P UDP | `≤ 5 s` 自动回退 `WhisperDataPlane`，业务连通恢复，无 `epoch` 错位、无 `DecryptErrors`、256-bit 滑窗无误杀 |
| `T-REBIND-01` | 运行中 NAT 切换映射端口 + 同步注入伪造源 IP 攻击包 | 伪造源 IP 包被 `PROBE` 二次校验拒绝（不劫持路径）；真实 NAT 重映射在完成探针校验后无缝切换新 `activeAddr` |
| `T-SEC-01` | 公网垃圾扫描包、篡改候选 IP 的伪造 `p2p_offer`、放大探测包 | 垃圾包 0 字节回复；伪造签名被 `SigErrors++` 拒绝；`1320 B` `PMTUD_PROBE` 响应严格 `36 B` |
| `T-MUX-01` | 3 节点混合拓扑（A↔B 为 P2P，A↔C 为 Whisper）同时传 `WVL1` + 模拟 `WVS1` | `DirectTransport.SendDirect([B, C], "WVS1", ...)` 返回 `sent=[B], fallback=[C]`；A↔B 零分片直连，A↔C 自动走 Whisper 且广播 `WVL1` 均达 |
| `T-HAIRPIN-01` | 同路由双 LAN 节点（禁用 `host_v4`）分别启用/阻断 Hairpin | 开启 Hairpin 时直连建链成功；阻断 Hairpin 时自动收敛至 `Fallback` |

> [!NOTE]
> **Phase 1 自动化与环境备注**：全部 10 组 `mockNATRouter` 用例已在 `CGO_ENABLED=0 go test -count=3` 下 **30/30 通过**；最坏 6 条满载候选（含双展开 IPv6）签名 `p2p_offer` JSON 实测 **`584 B` ≤ `1024 B`**。Windows 实测 `ts3vlan -ctl` 若遇 `17777`/`17778` 报 `WSAEACCES`（落入 Hyper-V/WSL2 `17761–17860` 保留端口段），请改用 `27777`/`27778`。另本机 MinGW-W64 `8.1.0` 编译 `-race` 二进制启动报 `0xc0000139`（旧版 DLL 不兼容 Go `1.27.5`），Linux CI `linux-core-test` 已补充 `./internal/vlan/... ./internal/screenshare/... ./client/...` 的 `-race` 检查。

---

### 10.2 分阶段研发与真实跨网验收计划

| 阶段 | 工期估算 | 核心交付内容 | 验收标准（Go / No-Go） |
| :--- | :---: | :--- | :--- |
| **Phase 0：NAT 探针与边界实测** | 0.5–1 天 | ① 纯 Go STUN/UPnP/IPv6 独立探针（实测不同宽带与手机热点的 NAT 类型及步长）；② **在闭源自建 `ts3server` 上实测 `client_input_hardware=0` / `client_output_hardware=0` 下的 `VoiceWhisper` 回退行为** | **已完成（2026-12-29）**：① PC1（有线 `10.149.49.11/24`）为 IPv4 对称 NAT（`constant_delta=+11`，无 IPv6/UPnP）；PC2（手机热点 `192.168.43.4/24`）为 IPv4 随机对称 NAT + 原生公网 IPv6（`2409:895a:*`、`STUN IPv6=cone`），并发现须硬排除 Windows Teredo（`2001:0::/32`）/ 6to4 / ISATAP；STUN 双栈实测 `stun.cloudflare.com:3478` 与 `stun.nextcloud.com:3478` 全通（`global.stun.twilio.com:3478` 仅 IPv4），多家国内 STUN 在 PC1 网络超时。② 10/10 实服 `hw-probe` **证实闭源 `ts3server` 在发送端 `client_input_hardware=0` 或接收端 `client_output_hardware=0` 时 100% 丢弃 `VoiceWhisper`**（与静音一致，须复用 `serverMuteDeferred` 模式在 `_vlan` 激活期间保持服务端硬件标志为 `1`）。 |
| **Phase 1：核心协议栈 + 离线 Mock 全绿 + LAN/IPv6 打洞** | 3–4 天 | 实现 `p2p_protocol.go`、`p2p_wire.go`、`p2p_gather.go`、`p2p_socket.go`、`p2p_manager.go`、`p2p_dataplane.go`、`ConsumeFrame` 抽离、`256-bit` 防重放升级、`client_*_hardware=1` 回退保护、`cmd/ts3vlan -p2p`、`bench.go` 实际 `p2p_mtu` 分片计算及完整 `mockNATRouter` 测试集 | **已完成（2026-12-29，`feat/vlan-p2p-phase1`）**：① 离线 10 组矩阵用例 `-count=3` **30/30 PASS**，`internal/vlan`/`client`/`service`/`cmd/ts3vlan`/`cmd/ts3gui`/`cmd/ts3cli` 全绿；② **双机公网 IPv6 实测**：`path=p2p_v6`、`p2p_mtu=1306`、`440B/1280B` 各 `50/50`（0% 丢包、`P50=106.53/110.31 ms`、保活 `drtt=150 ms`），`tx/rx=100(88600B)` 且 `Data: tx=0 rx=0`；③ **双机 LAN 实测**：`path=p2p_lan`、`p2p_mtu=1306`、`440B/1280B` `-count=200 -interval=5ms` 均 `200/200`（`0.0%` 丢包、`0` 乱序/重复、`440B P50=0.54 ms / P95=0.90 ms / 159.58 KB/s`，`1280B P50=0.54 ms / P95=0.87 ms / 465.44 KB/s` vs TS3 `ping≈12.4–13.1 ms`），累计 `tx/rx=600(531600B)` 且 `Data: tx=0 rx=0`，全部错误与 `524` 计数为 `0`。 |
| **Phase 2：STUN/UPnP 跨网打洞 + 自动回退 + 桌面 GUI 集成** | 3–4 天 | 实现 `p2p_stun.go`、`p2p_upnp.go`、受限 `cone↔sym` 预测、指数退避与 `RetryP2P`；完成 `storage` / `service` / 极简桌面 UI（隐私弹窗、主开关、折叠高阶项、节点路径徽章与 IP 脱敏） | **代码与离线验证已完成（Phase 2A `de214a6` + Phase 2B，`feat/vlan-p2p-phase1`），真实 `cone↔cone` / UPnP 待异网复核**：① **Phase 2A**：接入共享套接字 `liveSTUNProber`、`liveUPnPManager`、`plugincmd` 总闸门（`4/s, burst 8`）、非 `3478` 跨端口跳变检测（`port_bucketed`）、Trickle 候选与 `ts3vlan retry`；双机实测发现 PC1（`221.5.*.*`）属“假 sequential”端口分桶对称型（`3478` 恒定 `+11`，`443`/`80` 跳池），PC2（`111.9.*.*`）经 4/4 服务器（含 `19302`）确认为 `p2p_direct_cone`；两者联调验证信令（`ctrlErr=0`、`flood524=0`、`sigErr=0`）、受限预测（`pred=32/64`）与无感回退 `whisper`。② **Phase 2B**：完成 `service/vlan_service.go`（P2P DTO 严格无公网 IP、隐私门控映射、`*bool` 保留默认值、自定义探测地址校验、`RetryP2P`）、`internal/gui/store/vlan.go`（隐私弹窗与高级连接选项动作、`RetryVLANP2P`、`FixedMTU != 0` 防覆盖）、`vlan_section_desktop.go` 与 `vlan_strip.go`（默认关闭开关、首次隐私确认弹窗、折叠「高级连接选项」、`局域网直连`/`直连`/`连接尝试中`/`兼容转发` 徽章、`直连`/`混合转发` 摘要、「重新尝试直连」按钮、严格隐藏原始公网 IP），并扩展 `TestNoTechnicalJargonInUserFacingUI`（追加 `STUN`/`WVP1`/`WVS1`/`Symmetric NAT`/`NAT-PMP`/`UPnP`）；全部相关单测、契约测试与 Linux `go vet` 通过（待真机补充 IPv4 `cone↔cone`、真 sequential `cone↔sym` 与公网 IPv4 UPnP 验收）。 |
| **Phase 3：对接 `FEAT-030` `WVS1` 直连与三机综合联调** | 2–3 天 | 将 `FEAT-030`（[EXPERIMENTAL_SCREEN_SHARE.md](EXPERIMENTAL_SCREEN_SHARE.md)）的 `HybridScreenTransport` 接入 `DirectTransport`，完成 `WVP1`/`WVL1`/`WVS1` 单套接字同频复用联调 | **已合入 `main`（[PR #43](https://github.com/dplcz/wespeak/pull/43) `c8888cc` + [PR #44](https://github.com/dplcz/wespeak/pull/44) `9bad7f9`）并通过双机 LAN P2P 实测**：`HybridScreenTransport` 已接入 `Client.VLANDirectTransport()` 并注册 `"WVS1"` 魔数分发；PR #44 补齐解密验签后的 `P2PManager.TouchPeer` / `vlan.Manager.TouchPeer`、`OpPing` 失败短退避、限速单播 `OpHello` 自愈与 `2 MiB / 1 MiB` UDP 缓冲，[CI 52908033166](https://github.com/dplcz/wespeak/actions/runs/52908033166) 7/7 通过（含 Linux `-race`）。待补充 3 节点混合拓扑（A↔B P2P 直连 + A↔C Whisper 回退）10 分钟稳态与运行期断链回退验证。 |
