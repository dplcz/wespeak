# 实验性“频道虚拟局域网”设计与开发方案（自建可控 TS3 小服）

> **关联追踪**：`FEAT-029`（见 [ISSUE_TRACKER.md](ISSUE_TRACKER.md)）  
> **状态**：Phase 0–4 已合并（[PR #32](https://github.com/dplcz/wespeak/pull/32)，`4ae4182`），桌面端 GUI 接入已合入 `main`（[PR #33](https://github.com/dplcz/wespeak/pull/33)，`a085e59`），Windows 发行版自 `v0.2.3`（`97b88de`）起默认内置官方签名 Wintun `0.14.1`（默认关闭），并补充提权重启（`0f45134`）与未启动网卡提示态（[PR #35](https://github.com/dplcz/wespeak/pull/35)，`c7cdd1e`）；后续已在此基础上合入 P2P UDP 打洞直连（`FEAT-031`，[PR #42](https://github.com/dplcz/wespeak/pull/42)–[#44](https://github.com/dplcz/wespeak/pull/44)）、`_vlan` 频道屏幕共享（`FEAT-030`，[PR #43](https://github.com/dplcz/wespeak/pull/43)–[#44](https://github.com/dplcz/wespeak/pull/44)）及 `TouchPeer` / 短退避 `OpPing` / 单播 `OpHello` 自愈保活（[PR #44](https://github.com/dplcz/wespeak/pull/44)，`9bad7f9`）  
> **适用范围**：**自建可控 TS3 测试服务器** · **2–4 人小规模局域网** · 默认关闭、实验性验证（PoC）

> [!WARNING]
> 本方案利用 `VoiceWhisper(NP=0)` 透传加密二进制载荷属于**非官方协议用法**，闭源 `ts3server` 未承诺长期兼容性，请勿在未获授权的第三方公网服务器上启用。

---

## 1. 已确认范围与边界

### 1.1 目标
- **零新增服务端进程/端口**：仅依赖自建可控 TS3 主信道（UDP `9987`），将同一频道（`cid`）内**显式开启该实验功能的 2–4 个客户端**组成虚拟局域网。
- **不干扰正常语音与官方客户端**：未开启该功能或使用官方 TS3 客户端的同频道成员不会收到任何非音频包；开启该功能的节点仍可正常语音通话。
- **端到端安全**：即使频道处于 `ForcedOff` 或 `PerChannel` 明文模式，虚拟局域网载荷依然全程端到端加密（E2EE）并具备防重放保护。
- **先无驱动、后 Windows TUN**：Phase 2 先通过无驱动的应用层端口转发与 Ping 基准快速验证真实延迟、丢包与语音共存；验收达标后再在 Phase 3 优先打通 **Windows L3 TUN**。
- **可平滑演进**：通过抽象 `DataPlane` 接口解耦传输层；若实测表明 `VoiceWhisper` 不满足吞吐/抖动/语音共存要求，可直接切换为独立轻量 UDP/QUIC 中继，保留控制面与上层代码。

### 1.2 非目标
- 不支持 P2P / NAT 打洞。
- 不支持 L2 以太网（TAP）与原生 ARP/ICMPv6 NDP 广播风暴；Phase 3 仅做 **L3（TUN）** + 受控应用层广播复制。
- 不追求高吞吐（不承诺跑满数 Mbps 乃至大文件/视频流）；实验期硬限速默认 **单节点 50–100 pps / 几十~数百 kbps**。
- 不污染现有默认构建与手机端编译边界：实验 VLAN 仅面向桌面/命令行平台（`//go:build !android && !ios`，手机端使用 `client/vlan_stub.go` 零开销空实现并由 `TestMobileDoesNotImportVLANPackage` 守护）；默认构建不引入 `Wintun` 等驱动依赖，保持仓库 `CGO_ENABLED=0` 约束。

---

## 2. 总体架构

```mermaid
flowchart TB
    subgraph App["应用与接入层"]
        CLI["cmd/ts3cli (实验命令 /vlan)"]
        FWD["Phase 2: 无驱动本地 TCP/UDP 端口转发 & Ping 基准"]
        TUN["Phase 3: Windows L3 TUN (build tag: windows && experimental_vlan)"]
    end

    subgraph VLAN["新增包: internal/vlan (纯 Go, 无 CGO)"]
        CTL["控制面: Peer 状态机 / 能力白名单 / IP 租约 / X25519 密钥协商"]
        CRYPTO["封装与安全层: WVL1 帧头 / AES-256-GCM / 64-bit 防重放 / 分片重组"]
        LIMIT["流控层: 全局 + Per-Peer 令牌桶限速 / 语音让路"]
        IFACE["DataPlane 接口 (MaxPayload / Send / Close)"]
    end

    subgraph TS3["现有 ts3client 挂载点"]
        PC["client/: SendPluginCommand & notifyplugincmd 分发"]
        WH["client/voice.go: handleVoicePacket 前置魔数分流"]
        TR["transport/client.go: SendVoiceWhisper(NP=0)"]
        VE["voice.Engine (真语音路径, 零改动)"]
    end

    CLI --> FWD
    CLI -.达标后接入.-> TUN
    FWD --> CRYPTO
    TUN -.达标后接入.-> CRYPTO
    CTL <--> PC
    CRYPTO <--> LIMIT
    LIMIT <--> IFACE
    IFACE <-->|"当前实验实现"| WH
    IFACE <-->|"当前实验实现"| TR
    IFACE -.->|"未来平滑替换"| RELAY["独立轻量 UDP/QUIC 中继"]
    WH -->|"非 WVL1 或非白名单"| VE
```

### 2.1 可插拔 `DataPlane` 接口

```go
// internal/vlan/dataplane.go
type DataPlane interface {
    // MaxPayload 返回给定目标节点集合下，单帧可用于 WVL1 密文封装的最大字节数。
    MaxPayload(targets []protocol.ClientId) int
    // Send 将封装后的裸字节发送给指定白名单目标（len(targets) >= 1）。
    Send(targets []protocol.ClientId, frame []byte) error
    // Close 释放底层资源。
    Close() error
}
```

- 实验期实现 `whisperDataPlane`（封装 `transport.Client.SendVoiceWhisper`）。
- 未来若要脱离 `ts3server` 限制，仅需新增 `relayDataPlane` 替换数据面，控制面、加解密、分片与端口转发/TUN 上层代码零改动。

### 2.2 零新依赖密码学选型
当前 `go.mod` 为 Go `1.27.4` 且未引入 `golang.org/x/crypto`。标准库已提供全部所需原语，**无需新增任何第三方依赖**：
- 密钥交换：`crypto/ecdh`（`ecdh.X25519()`）
- 密钥派生：`crypto/hkdf` + `crypto/sha256`
- AEAD 加密：`crypto/aes` + `crypto/cipher.NewGCM`（AES-256-GCM）
- 身份绑定：将 `X25519` 公钥与 `notifyplugincmd` 的服务端字段 `invokeruid` 强绑定，后续可按需叠加 TS3 `prime256v1` 身份私钥签名。

---

## 3. 协议设计

### 3.1 控制面：`plugincmd`（`wespeak.vlan.v1`）

复用 TS3 官方 `PluginCommandRequest`（C2S `plugincmd`）和 `PluginCommand`（S2C `notifyplugincmd`），见 [messages_gen.go](../protocol/messages_gen.go)：
- **`name`**：固定为 `"wespeak.vlan.v1"`
- **`data`**：精简 JSON 字符串（单条严格控制在 **≤ 1 KiB**，避免触及 TS3 命令缓冲区与多字节膨胀风险）
- **控制面频控**：独立令牌桶（例如 ≤ 4 条/秒，突发 ≤ 8），远低于默认 TS3 `command_block=150` / `tick_reduce=5` 阈值；遇到错误码 `524`（`ErrClientIsFlooding`）时按指数退避重试。
- **人数上限**：实验默认 `maxNodes = 4`（含本机，即最多 `M = 3` 个远端 peer）；超出时拒绝接入并打印明确提示（配置结构保留后续扩至 8 的能力）。

#### 消息类型

| `op` | `targetmode` | 核心字段 | 说明 |
| :--- | :--- | :--- | :--- |
| `hello` | `CurrentChannel (0)` | `sid`（频道会话随机 ID）, `epk`（Base64 X25519 公钥）, `vip`（期望虚拟 IP）, `cap`（支持的 MTU/模式）, `codec`（协商提示）, `ts` | 节点启用 VLAN 或切入新频道时广播 |
| `hello_ack` | `Client (2)` | 同上 + `epoch` + `gk_env`（用对方 pairwise key 加密的自身发送组密钥） | 单播回应，完成双边发现、白名单准入与组密钥下发 |
| `ip_conflict` | `CurrentChannel (0)` | `vip`, `prio`（UID 字典序）, `new_vip` | 冲突仲裁：低优先级节点自动重选 |
| `rekey` | `Client (2)` | `epoch`, `epk` / `gk_env` | 定时（如 1 小时）或 `Seq >= 2^31` 时轮换密钥 |
| `ping` | `Client (2)` | `seq`, `t0` | 控制面保活（如每 10s，可选）与能力探活 |
| `leave` | `CurrentChannel (0)` | `sid` | 主动关闭 VLAN 时通知对端立即移除白名单与密钥 |

> [!IMPORTANT]
> **身份一致性与频道隔离**：接收端处理 `notifyplugincmd` 时，必须校对 `invokerid` 与 `invokeruid` 是否确系当前自身所在频道（`Book` 镜像）的成员；非本频道成员的消息直接丢弃。若 `notifyclientleftview` 或 `notifyclientmoved` 显示对端离开当前频道，或自身切换频道/重连，立即擦除对应对端的白名单、会话密钥和路由表项。

#### 虚拟 IP 分配策略（无中心 DHCP）
- 选用私有地址池 `10.244.<cid%250>.<host>/24`（实验期可固定 `10.244.0.0/24` 或按 `cid` 派生子网，避免与常见 `192.168.0/1.x`、`10.0.x.x` 冲突）。
- 初始候选 `host = 1 + (fnv1a32(uid) % 253)`（避开 `.0` / `.254` / `.255`）。
- 收到 `hello` 发现冲突时按 UID 字典序决定保留方，败方 `+1` 顺延并广播新 `hello`。

---

### 3.2 数据面：`VoiceWhisper(NP=0)` 载荷封装（`WVL1`）

#### 字节预算核算（基于 [packet.go](../internal/packet/packet.go) 与 [voice/protocol/packet.go](../voice/protocol/packet.go)）

| 层级 | 字节数 | 说明 |
| :--- | :---: | :--- |
| TS3 UDP 总包长硬上限 | **500** | 协议硬约束 |
| TS3 C2S Header | 13 | `MAC(8) + PId(2) + CId(2) + PT(1)`，载荷上限 **487 B** |
| `VoiceWhisper(NP=0)` 路由头 | `5 + 2×M` | `VId(2) + Codec(1) + N(1=0) + M(1) + ClientId[M]` |
| → 单播（`M=1`）可用 `Data` | **480** | `487 - 7` |
| → 4 人局域网广播（`M=3`）可用 `Data` | **476** | `487 - 11` |
| `WVL1` 明文 AAD 头 | 10 | `Magic(4) + Flags(1) + KeyID(1) + Seq(4)` |
| AES-256-GCM Tag | 16 | 完整性与认证 |
| **单包净载荷上限（不分片）** | **454**（`M=1`）/ **450**（`M=3`） | S2C 头部仅 11+5=16 B，故 C2S 始终是瓶颈 |
| **分片模式子头（在密文内）** | +4 | `MsgID(2) + FragIdx(1) + FragCnt(1)` → 单片净载荷 **450 B**（`M=1`）/ **446 B**（`M=3`） |

> [!NOTE]
> - 4 人局域网下，低 MTU **`440 B`** 可在**单播和群发广播**下均做到单包直达、零外层分片（留有 10 B 余量）。
> - 分片模式下，`1280 B` 包在 `M=3` 广播下恰好拆为 **3 片**（`446 × 3 = 1338 ≥ 1280`）。
> - 即使内层载荷为 0 字节（如数据面探测 Ping），加上 `WVL1` 头（10 B）与 GCM Tag（16 B）后也有 **26 B**，**永远不会发出空 `VoiceWhisper` 载荷**，因此不会误触发 TS3 §4.6 的语音结束帧（End-of-Stream）。

#### 外层明文 AAD 头布局（Big-Endian，10 B）

```text
 0   1   2   3   4   5   6   7   8   9
+---+---+---+---+---+---+---+---+---+---+
| W | V | L | 1 |FLG|KID|      Seq      |
+---+---+---+---+---+---+---+---+---+---+
```
- `Magic` (4 B)：固定 `"WVL1"`（`0x57 0x56 0x4C 0x31`）。
- `FLG` (1 B)：
  - `bit 0..1`：版本号（当前 `0x01`）
  - `bit 2..3`：载荷类型（`0=IPv4`, `1=AppRelay`, `2=DataPing`, `3=DataPong`）
  - `bit 4`：`IsFrag`（1 表示密文前 4 字节为分片子头）
  - `bit 5`：`IsGroup`（0=单播对偶密钥，1=发送方组密钥）
  - `bit 6..7`：保留，须为 0
- `KID` (1 B)：`epoch & 0xFF`（用于在密钥轮换瞬间快速选对 key）。
- `Seq` (4 B)：该 `(sender, key)` 下的严格单调递增 `uint32` 序号。

#### 密钥与 Nonce 唯一性保证
- **单播密钥**：`shared = X25519(myPriv, peerPub)`，用 `HKDF-SHA256(shared, salt=cid||minEpoch, info="wespeak-vlan-v1|unicast|" + minUID + "|" + maxUID + "|" + dir)` 派生两个方向的独立 AES-256 密钥（`A->B` 与 `B->A` 不同密钥）。
- **组密钥（用于受控广播）**：每个发送方在每个 `epoch` 生成随机 32 字节 `groupKey`，仅通过单播密钥加密后在 `hello_ack`/`rekey` 中下发给同频道白名单成员（广播 3 人只做 1 次加密和 1 次上行）。
- **GCM 12 B Nonce**：`[purpose(1B), 0x00, 0x00, 0x00, epoch(4B), Seq(4B)]`，其中 `purpose` 为 `0x01`（单播 `lo->hi`）、`0x02`（单播 `hi->lo`）、`0x03`（组播）。每次会话生成临时 X25519 密钥、每个 `epoch` 更换新密钥且 `Seq` 在内存中严格递增（`>= 2^31` 或满 1 小时强制 `rekey`），**Nonce 绝不复用**。
- **防重放**：每个 `(senderUID, IsGroup, epoch)` 维护 **64-bit 滑动窗口**；先做快速窗口预检，GCM 验签通过后再原子提交窗口状态。

#### 分片与重组
- 同时支持并实测对比两种模式：
  - **低 MTU 不分片模式**：IPv4 MTU = **`440 B`**（TCP MSS Clamp 到 `400 B`），避免“丢 1 片整包作废”。
  - **外层分片模式**：MTU = **`1280 B`**（拆 3 片），重组表设硬上限（每 peer 最多 16 个在途消息、超时 **250 ms** 淘汰）。

#### `Codec` 字段策略与真语音隔离
- **默认基线**：填入当前频道实际 `ch.Codec`（通常 `OpusVoice = 4` 或 `OpusMusic = 5`），降低闭源 `ts3server` 因未知 `Codec` 丢包的概率。
- **Phase 0 探针项**：在自建服上测试 `codec_type = 6` / `0xFE` 是否被透传。
- **接收端防误混音**：在 [client/voice.go](../client/voice.go) 的 `handleVoicePacket` 入口处，满足以下全部条件时立即分流并 `return`：
  1. `pkt.Type == packet.TypeVoiceWhisper`
  2. 解码 `S2CVoicePacket` 成功且 `len(Data) >= 26`
  3. `Data[0:4] == "WVL1"` 且 `FromClientID` 在当前频道 VLAN 白名单内
  - 不进入 `voice.Engine`、不触发 `IsWhispering` 指示灯、不污染 Opus 解码器。
  - 真 Opus 语音前 4 字节偶发撞上 `"WVL1"` 的概率约 `2^-32`；即便撞上也会因 GCM 验签失败静默丢弃 1 帧（20 ms），无爆音风险。
- **发送端流控与语音让路**：
  - 双层令牌桶：每节点全局上限（默认 `60 pps` / `32 KB/s`，实验档位可测 `100 / 250 pps`）+ 单目标 peer 上限；
  - 本机正在实时说话时可按策略降权/延后 `VLAN` 发送，优先保障语音不卡顿；
  - 队列满时优先丢弃过期非关键帧，防止 Bufferbloat。

---

## 4. 仓库集成方案（最小侵入）

| 文件/包 | 变更性质 | 具体改动 |
| :--- | :---: | :--- |
| `internal/vlan/`（新包） | 新增 | `protocol.go`（控制面 JSON）、`frame.go`（WVL1 编解码/分片重组）、`crypto.go`（X25519/HKDF/AES-GCM/防重放）、`limiter.go`（令牌桶）、`dataplane.go`（`DataPlane` 与 `WhisperDataPlane`）、`manager.go`（状态机、IP 仲裁、统计指标）、`bench.go`（Phase 2 `DataPing` 440 B vs 1280 B 基准）、`relay_app.go`（Phase 2 默认拒绝的 TCP SACK 选择重传与 UDP 端口转发） |
| `internal/vlan/tun.go`（Phase 3） | 新增 | 跨平台纯 Go L3 桥接：`TUNDevice` 接口、IPv4 校验、RFC 1624 TCP MSS Clamping（预留 60 B IP+TCP 选项余量：`440 B -> 380` / `1280 B -> 1220`）、默认拒绝的受控 UDP 局域网发现广播白名单与限速、双向防伪造源/目的 IP 检查与频道切换 VIP 自动同步 |
| `internal/vlan/limiter.go` / `manager.go`（Phase 3–4 加固） | 增强 | `AllowDataBatch` 原子整包令牌预留；实验 `AllowJumbo` 与 `Capabilities.Jumbo` 协商告警；`Maintain` 周期任务（`OpPing` 保活、`75s` 幽灵节点淘汰与 `OnPeerExpired` 清理、自动 `auto-rekey`）；`prime256v1` 控制面签名（绑定 `omega`/`invokeruid`/`epk`/`cap`/`epoch`/`gk_env`） |
| `internal/vlan/tun_windows.go` / `wintun_windows.go`（Phase 3） | 新增 | `//go:build windows && experimental_vlan && (amd64 || arm64)` 隔离；纯 Go（`golang.org/x/sys/windows`，**零 CGO**）管理员提权校验、`WinVerifyTrustEx` Authenticode 验签与可选 SHA-256 哈希钉扎、`LoadLibraryEx` 安全加载 `wintun.dll`、经 `iphlpapi.dll` 直接配置 `10.244.x.y/24` + MTU（自动钳制 OS `NlMtu >= 576` 并告警 `<576`）+ 低优先级 Metric (`256`)、`ntdll!RtlMoveMemory` 零 `unsafeptr` 告警复制与 `Close()` 全链路资源清理 |
| `internal/vlan/tun_stub.go`（Phase 3） | 新增 | 默认构建、32 位、非 Windows 构建的空实现（排除 Android/iOS），返回 `ErrTUNUnsupported`，确保零驱动依赖与手机端隔离门禁不受影响 |
| [client/client.go](../client/client.go) | 微改 | ① 新增 `SendPluginCommand(...)` 发送 `PluginCommandRequest`；② 捕获 `*protocol.PluginCommand` 分发给 `c.vlan`（校验本频道归属）；③ 在 `ClientLeftEvent` / `ClientMovedEvent` / 重连 / `Close` 通知 `c.vlan` 清理或重播 `hello` |
| [client/voice.go](../client/voice.go) | 微改 | 在 `handleVoicePacket` 进入 `v.HandleIncomingVoice` 前置 `c.vlan.TryConsumeWhisper(...)` 分流 |
| `client/vlan.go` | 新增 | 封装启用/停用/状态查询/统计快照 API 与事件 |
| `internal/ts3mock/` | 扩展 | 支持 `plugincmd -> notifyplugincmd` 路由与 `VoiceWhisper(NP=0)` 按 `ClientIds` 定向转发，支撑离线端到端测试 |
| `cmd/ts3vlan/`（Phase 0–3 决策已确认） | 新增 | 独立实验入口（避免提前将实验 DTO 固化进 `service/` 契约，并严格遵守 `cmd/ts3cli` `TestCLIConsumesOnlyServicePackage` 门禁）；提供 `on|off|status|ping|bench|fwd ...` 子命令及 Phase 3 `-tun` 开关（`-wintun` / `-wintun-sha256` / `-bcast-ports` / `-tun-mtu` / `-tun-mss` / 默认关闭的实验 `-jumbo`）；非 `-debug` 模式下亦向 `stderr` 输出 `WARNING:` 告警 |
| `internal/vlan/wintun_embed_*.go` & `scripts/build-ts3gui-vlan.ps1` | 新增 | `windows && experimental_vlan && embed_wintun && (amd64 || arm64)` 可选内嵌官方签名 `wintun.dll`（不入库）；打包脚本校验 PE 架构与 Authenticode 并通过 `-ldflags` 钉扎 SHA-256，编译后清理暂存副本；运行时原子释放至 `<configDir>/WeSpeak/wintun/<sha256[:12]>/wintun.dll` |
| `storage/settings.go` / `service/vlan_service.go` | 新增/微改 | 持久化 `VLANSettings`（风险确认、自动启用、高吞吐、广播端口、外部 `wintun.dll` 路径与校验选项），向桌面端暴露受契约测试守护的 `VLANService` 与 `EventVLANStateChanged`（移动端零内部类型泄漏） |
| `internal/gui/{store/vlan.go,views/vlan_section_*.go,components/vlan_strip.go}` | 新增/微改 | 沿用 desktop/mobile build tag 拆分：设置页实验卡片（默认折叠 + 风险弹窗）、频道树 `_vlan` 角标、顶栏徽标、频道内提醒条与 330 px 质量监控浮层 |

> [!TIP]
> 实验功能默认关闭（`Config.VLAN.Enabled == false`），未开启时 `handleVoicePacket` 仅多一次 `c.vlan != nil` 指针判断，**零热路径开销、零行为回归**。

---

## 5. 自建可控 TS3 小服部署与实验观测

### 5.1 部署建议
- 使用自建可控 TS3 服务端（可参考仓库已有联调基线 `3.13.7`），单独启动测试虚拟服或独立实验频道 `vlan-lab`（设密码隔离普通/官方客户端）。
- 分别测试 `channel_codec_is_unencrypted=1`（验证内层 E2EE）与 `=0`（验证双层加密下 CPU 与包开销）。

### 5.2 关键服务器参数与权限

| 参数 / 权限 | 实验初始建议 | 目的 |
| :--- | :--- | :--- |
| `virtualserver_codec_encryption_mode` | `0`（PerChannel）与 `1`（ForcedOff）轮测 | 验证是否受外层语音加密状态影响 |
| `virtualserver_antiflood_points_needed_plugin_block` | 先保持 `0`（默认 `150`）实测，必要时调至 `300` | 验证控制面能否兼容默认防刷屏阈值 |
| `i_client_whisper_power` / `i_client_needed_whisper_power` | 实验组统一设为相同值（如 `50`） | 保证同频道实验节点可双向 `VoiceWhisper` |
| `b_client_ignore_antiflood` | **默认不给普通实验账号授予** | 避免掩盖真实防刷屏行为 |
| 宿主机 `nftables` / `iptables` UDP `9987` 限速 | 先放行观测，再阶梯测试 `100 / 200 / 400 pps` | 观测防火墙限速阈值下何时丢包 |

### 5.3 实验观测指标
- **服务端**：`ts3server` 进程 CPU/内存、日志告警（重点关注 `packet dropped because max packet cache size reached`）、UDP 收发 pps 与丢包计数、`serverconnectioninfo`。
- **客户端**：`WVL1` 发/收包数、GCM 解密失败数、防重放丢弃数、分片超时数、限速丢弃数、RTT（P50/P95/P99）、单向吞吐、**同时持续说话时的语音主观听感与丢包/Jitter 变化**。

---

## 6. 分阶段开发与验收计划

| 阶段 | 工期估算 | 交付内容 | 验收 / Go-No-Go 标准 |
| :--- | :---: | :--- | :--- |
| **Phase 0：黑盒协议探针** | 0.5–1 天 | `-tags=live` 探针直连自建服，验证 `plugincmd` 与 `VoiceWhisper(NP=0)` | **已通过（`GO_WHISPER`）**：2026-12-25 在自建服完成 4 轮实测（明文/加密频道各 2 轮），详见下文实测摘要 |
| **Phase 1：核心包 + 离线全测** | 2–3 天 | `internal/vlan`（控制面/密码学/防重放/分片/限速/`WhisperDataPlane`）、`client/` 挂载、`internal/ts3mock` 扩展 | ① `CGO_ENABLED=0 go test -race ./internal/vlan/... ./client/...` 全绿；② 覆盖伪造 `invokeruid`、跨频道消息、重放、密钥轮换、`epoch` 错位、分片乱序/丢失超时、切频道销毁密钥、真语音+VLAN 并发零串音 |
| **Phase 2：无驱动应用层 POC** | 1–2 天 | 独立 `cmd/ts3vlan`（不改动 `service/` 契约与 `cmd/ts3cli` 门禁），提供 `DataPing` 基准测试与**本地 TCP/UDP 端口转发**（`127.0.0.1:L -> peerVIP:R`） | 在自建服上 **2–4 台节点**实测：① 双向 Ping 与吞吐基准（对比 440B vs 1280B 分片）；② 同时开麦通话 ≥ 5 分钟无明显卡顿/爆音；③ 真实低速应用（如 SSH 或小型 UDP 联机协议）可用；④ 无防刷屏误杀、无服务端告警 |
| **Phase 3：Windows L3 TUN** | 3–5 天 | 在 `windows && experimental_vlan && (amd64 || arm64)` 下动态加载 `wintun.dll` 创建 L3 TUN、自动配 IP/MTU、TCP MSS Clamping、受控 UDP 局域网发现广播复制；补充管理员权限检测、`WinVerifyTrustEx`/SHA-256 校验、原子整包限速、退出清理与默认关闭的实验 `-jumbo` 对比开关 | **实机联调通过**：双机 Windows Minecraft 联机 + 双向开麦验收达标；确认退出后无残留网卡/路由且 `ts3server` 日志无异常告警；默认构建及 Android 编译边界不受影响 |
| **Phase 4：评估与演进决策** | 0.5 天 | 汇总真实指标报告，执行 Go / No-Go | **已拍板 `Go — 路线 A`**：保留 `WhisperDataPlane`（零新增服务端端口）；已完成 `auto-rekey`、`OpPing`/幽灵节点超时清理、`Capabilities.Jumbo` 协商告警与 `prime256v1` 控制面身份签名加固。人工复核 `-tun` 切频道迁 IP 通过、其他软件局域网发现通过（Minecraft `4445` 暂未复现发现）；进入 PR 合并并规划桌面端 `cmd/ts3gui` 接入 |

### 6.1 Phase 0 实测摘要（2026-12-25，4 轮：明文与加密各 2 轮）

| 探测项 | 明文频道（`encrypted=false`，2 轮） | 加密频道（`encrypted=true`，2 轮） | 设计印证 |
| :--- | :--- | :--- | :--- |
| `plugincmd`（256–1200 B，`Client(2)`/`CurrentChannel(0)`） | 16/16 精确，`13.2–28.3 ms` | 16/16 精确，`13.1–17.1 ms` | `CurrentChannel(0)` **4/4 确认发送端自回显**，Phase 1 必须过滤自回环 |
| `plugincmd` 突发 `8×1024 B` | 16/16 成功，`flood524=0`（`103–108 ms`） | 16/16 成功，`flood524=0`（`112–113 ms`） | 默认防刷屏可兼容，仍保留控制面令牌桶与 `524` 退避 |
| `VoiceWhisper(NP=0)` `480 B`（含 `0x00`/`0xFF`/`\n`/`\r`/`\`） | `40/40` 精确，`Corr=0`，`EOS=0` | `40/40` 精确，`Corr=0`，`EOS=0`，`EncRx=40` | 双层加密（AES-128-EAX + `WVL1`）无损透传 |
| `26 B` 最小帧 | `10/10` 精确，`EOS=0` | `8/10` 精确，`Corr=0`，`EOS=0`（1 轮微抖动丢 2 包） | 不会误触发空帧 EOS；探针判定已将少量 UDP 丢包改为 WARN |
| `Codec` 矩阵（`4,5` vs `6,254,255`） | `4/5` 100% PASS；`6/254/255` 100% DROPPED | `4/5` 100% PASS；`6/254/255` 100% DROPPED | 禁止使用自定义 `Codec`，固定沿用频道合法 `4/5` + `WVL1` 魔数/GCM 隔离 |
| `50 / 100 / 250 / 500 pps`（`480 B`） | 丢包 `1.3–2.6% / 0.0–0.3% / 0.0–0.4% / 0.1–0.3%`，最高 `~234 KB/s` | 丢包 `0.7–1.3% / 0.0% / 0.1–0.4% / 0.8–2.0%`，最高 `~230–233 KB/s`，`GapMs` 最大 `90.8 ms` | `60 pps` / `32 KB/s` 默认限速裕量充足；`440 B` 不分片 MTU、`250 ms` 重组超时与 64-bit 防重放滑窗合理 |
| 控制面健康与保活（每档后） | `PingAft=11.0–13.5 ms`，8/8 `Health=OK` | `PingAft=12.4–13.5 ms`，8/8 `Health=OK` | 500 pps 期间主信道与 Ping 均无明显劣化 |

### 6.2 Phase 2 实服验收步骤（2–4 节点开麦 ≥ 5 分钟）

> **前置**：使用自建可控 TS3 服务器与本地 `.env.local`（切勿提交服务器地址或密码）。`cmd/ts3vlan` 默认关闭真实音频设备，须显式传 `-voice` 进行开麦共存测试；默认拒绝一切入站端口转发，仅放行 `-expose` 白名单端口（支持 `echo` 内建回环或真实 `host:port`）。

1. **单命令 `440 B vs 1280 B` `DataPing` 基准（双 Bot 同机速测）**：
   ```powershell
   go run ./cmd/ts3vlan bench -env .env.local -pair -sizes 440,1280 -count 50 -interval 100ms
   ```
   关注指标：`440 B`（`Frags=1`）与 `1280 B`（`Frags=3`）的丢包率、P50/P95/P99/Max RTT、吞吐、`PingAft` 及 `rl/vy/ft/de/rp/f524` 计数增量。

2. **2–4 节点常驻开麦 + 端口转发（每台节点各开一终端）**：
   - 节点 A（服务端角色，暴露内建 echo 或本地 SSH）：
     ```powershell
     go run ./cmd/ts3vlan on -env .env.local -nick NodeA -voice -report-interval 30s `
       -expose tcp:9000:echo -expose udp:9001:echo -ctl 127.0.0.1:17771
     ```
     （若测 SSH，可追加 `-expose tcp:22:127.0.0.1:22`。）
   - 节点 B（客户端角色，转发到节点 A 的虚拟 IP 或 ClientID）：
     ```powershell
     go run ./cmd/ts3vlan on -env .env.local -nick NodeB -voice -report-interval 30s `
       -fwd tcp:127.0.0.1:19000:<NodeA_VIP>:9000 -fwd udp:127.0.0.1:19001:<NodeA_VIP>:9001 `
       -ctl 127.0.0.1:17772
     ```
   - 节点 C / D（可选，加入同一频道 `-voice -report-interval 30s` 共同开麦形成 3–4 节点网状）。

3. **通话期间并发验证（保持 ≥ 5 分钟）**：
   - 节点 B 对节点 A 跑多轮 `DataPing` 基准：
     ```powershell
     go run ./cmd/ts3vlan bench -ctl 127.0.0.1:17772 -peer <NodeA_VIP> -sizes 440,1280 -count 100 -interval 100ms
     ```
   - 经 `127.0.0.1:19000`（TCP）与 `127.0.0.1:19001`（UDP）跑应用流量（如 `echo` 校验、SSH 会话或小型 UDP 协议）。
   - 检查各终端每 30 秒输出的 `err(dec=0 rp=0 ft=... rl=... vy=... f524=0)` 与 `ts3server` 日志：确认**无明显卡顿/爆音、无防刷屏误杀（`f524=0`）、无服务端异常告警**。
   - 退出/停用：`go run ./cmd/ts3vlan off -ctl 127.0.0.1:17772` 或 `quit`。

### 6.3 Phase 2 实测摘要（2026-12-25，单机 4 节点直连自建服）

| 测试项 | 规模 / 参数 | 实测结果 | 备注 |
| :--- | :--- | :--- | :--- |
| `DataPing` 空闲（`-pair` × 2） | `440 B`（1 帧）vs `1280 B`（3 片），`c=50`，`100 ms` | `440 B`：丢包 `2.0%`，`P50=25.2–25.9 ms`，`7.12 KB/s`；`1280 B`：丢包 `0.0–2.0%`，`P50=25.6–26.0 ms`，`20.7–25.3 KB/s` | `OOO=0`、`Dup=0`、`PingAft=12.3–13.3 ms`，全部 Drops=`0` |
| `DataPing` 4 节点 + 开麦（× 2） | `440 B` vs `1280 B`，`c=100`，`100 ms` | `440 B`：丢包 `3.0–4.0%`，`P50=27.0–27.1 ms`，`7.55–7.63 KB/s`；`1280 B`：丢包 `2.0–3.0%`，`P50=27.2 ms`，`22.2–22.4 KB/s` | 单向 UDP 基线丢包约 `0.8%`（`13/1633`）；`ft=3/2` 回收正常 |
| TCP / UDP 本地端口转发 | `echo`：TCP `6144 B`（含半关闭）+ UDP 往返 | TCP 与 UDP 校验均与期望一致，`relay(rtx=0 drop=0)` | `NodeA` `data=809/815`，`NodeB` `data=824/805` |
| 安全、防刷屏与语音隔离 | 4 节点（`NodeA` `330s`，4 节点同驻 `240s`，`NodeD -voice` `210s` / `speechTX=3578`） | `dec=0 rp=0 mal=0 rl=0 vy=0 f524=0 invalidCtrl=0 crossChan=0`，各节点 `selfLoop=1`；`NodeC`/`NodeD` `data=0/0` | `NodeB` 退出后 `NodeC` 自动回落至 `peers=2` |
| 听感与服务端日志 | 人工确认 | 听感无明显卡顿/爆音；服务端日志基本仅见 `ping timeout`，未见 `max packet cache` / 防刷屏 / 崩溃告警 | 单机测试暂无法覆盖异构设备与跨网抖动；Phase 3 建议保留 `440 B` 与 `1280 B` 双档 MTU |

### 6.4 Phase 3 实机验收步骤（Windows L3 TUN）

> **前置**：在 Windows `amd64`/`arm64` 上使用**管理员终端**运行，并自行准备官方签名的 `wintun.dll`（不自动下载、不提交进仓库）。默认构建不带 `experimental_vlan` 标签时 `-tun` 返回 `ErrTUNUnsupported`。

1. **构建实验版 `ts3vlan.exe`**（`CGO_ENABLED=0`）：
   ```powershell
   $env:CGO_ENABLED = "0"
   go build -tags experimental_vlan -o ts3vlan.exe ./cmd/ts3vlan
   ```
   （如使用 `wintun.dll` 哈希钉扎，先执行 `Get-FileHash .\wintun.dll -Algorithm SHA256`。）

2. **管理员终端启动节点**（2–4 台 Windows 机器加入同一自建服实验频道）：
   ```powershell
   # 推荐：1280 B 合规分片模式（3 片，每片 <= 500 B；按负载调高 -pps/-bps，如 250–400 pps）
   .\ts3vlan.exe on -env .env.local -nick WinNodeA -voice -tun `
     -wintun .\wintun.dll -wintun-sha256 <SHA256> `
     -mtu 1280 -allow-frag=true -pps 250 -bps 204800 -bcast-ports 4445,27015 -report-interval 30s -ctl 127.0.0.1:17771

   # 仅限自建服实验：-jumbo 启用 >500 B 单包巨帧（硬上限 1400 B UDP；常规语音路径不变）
   .\ts3vlan.exe on -env .env.local -nick WinNodeB -voice -tun `
     -wintun .\wintun.dll -wintun-sha256 <SHA256> `
     -mtu 1280 -allow-frag=false -jumbo -pps 250 -bps 327680 -bcast-ports 4445 -report-interval 30s -ctl 127.0.0.1:17772
   ```
   > **注**：`440 B` 零分片模式仅适用于用户态自行切片的 Phase 2 `AppRelay` / `DataPing`；Windows `TCPIP.SYS` 强制 IPv4 `NlMtu >= 576` 且可能忽略 `< 536` 的 TCP MSS，导致 `441..576 B` 报文被 `big` 丢弃，故 Windows L3 TUN 须使用 `MTU >= 576`（推荐 `1280 B`）。

3. **验收清单**：
   - `ipconfig` / `Get-NetIPAddress -InterfaceAlias WeSpeakVLAN` 可见 `10.244.<cid%250>.x/24` 且 `Metric=256`，不劫持默认路由。
   - 节点间 `ping <peer_VIP>` 与低速局域网 TCP/UDP 应用联通；对比 `1280 B` 分片（`mss=1220`）与实验 `-jumbo` 单包的吞吐、`ft` 与延迟。
   - `.\ts3vlan.exe status -ctl 127.0.0.1:17771` 确认 `tun.txMssClamped`/`rxMssClamped` 递增且 `droppedSpoofed*`、`big` 正常。
   - 切换频道后检查虚拟 IP 自动迁移至新子网 `10.244.<newCid%250>.x/24`；执行 `off` 或 `Ctrl+C` 后确认 `WeSpeakVLAN` 网卡与路由无残留（`Get-NetAdapter` / `route print`）。

### 6.5 Phase 3 实测摘要（2026-12-25，双机 Windows L3 TUN + Minecraft 联机）

| 测试项 | 配置 / 规模 | 实测结果 | 关键发现 |
| :--- | :--- | :--- | :--- |
| 首轮基线（修复前） | `1280 B` 分片，默认 `60 pps` + 旧逐片限速 + `mss=1240` | Node A 卡死 `60.0 pps`、`rl=7,952`，Node B `ft=1,423`（~310/30 s），明显卡顿瞬移 | 逐片限速会在第 1/2 片丢尾片，烧光 PPS 并触发 250 ms 超时与 TCP 重传风暴 |
| 修复后复测 | `1280 B` 分片，`-pps 400 -bps 204800` + `AllowDataBatch` + `mss=1220` + 双向开麦 | 进服峰值 `325 pps`、稳态 `158 pps`；`rl=108`（稳态 `+0`）、`err=108/0` 1:1；`ft=31`（`~0.2%`）；双端 `mss=1/0`；A `ping=12.9–14.7 ms` | 体感显著流畅；`dec/rp/mal/vy/f524/big=0` |
| `440 B` 零分片诊断 | `mtu=440 -allow-frag=false`，`mss=380` | `ping` 可通，Minecraft 无法进服；每次连接 `mss` +1 时房主 `big` 稳定 `+6~7` 次重传（空闲亦 `big=15/11`） | Windows `TCPIP.SYS` 强制 `NlMtu >= 576` 并忽略 `< 536` 的对端 TCP MSS；`440 B` 仅适合 `AppRelay` |
| `>500 B` `VoiceWhisper` 探测 | `499–1400 B`，明/密各 5 包（间隔 30 ms） | `140/140` 精确无截断透传，`PingAfter=12.9–13.9 ms`（探针已删除） | 当前闭源 `ts3server` 未严格拦截 `>500 B` `VoiceWhisper`，但仍属未承诺实现细节 |
| `60 pps` 对比（`-jumbo` vs 分片） | 3 段（创造高速跑图 / 跑图+横移 / 不动+横移），默认 `60 pps` | `-jumbo`：`1,800` IP 包/30 s（`1:1`）、`ft=0`、`A→B` 丢包 `0.08%–0.36%`；分片：`1,264` IP 包/30 s（`1.48×`）、`ft=1` | 同等 `60 pps` 下 `-jumbo` 多送 **`+42%`** IP 包；B 退出后 A 正常回落 `peers=0` |
| **`250 pps` 高速跑图正面对决** | `-jumbo`（`210 s`）vs 合规分片（`120 s`），`-pps 250` + B 全程开麦 | **`-jumbo`**：`tun tx=7,446–7,515`/30 s（`1:1`）、末段 `rl=+291`、`ft=0`、`A→B` 丢包 `~0.27%`；**分片**：`tun tx=3,408–4,095`/30 s（`2.04×`）、末段 `rl=+675`、`ft=0`、`A→B` `<0.1%` | 同等 `250 pps` 下 `-jumbo` 有效吞吐 **`~2.04×`**；两模式均 `dec/rp/mal/vy/f524/big=0`、A `ping=12.0–14.8 ms` |
| 退出清理与服务端日志 | 人工确认 | `WeSpeakVLAN` 网卡与路由无残留；`ts3server` 日志无异常告警 | 满足 Phase 3 全部验收条件，具备 Phase 4 决策依据 |

### 6.6 路线 A 加固项实服自动验证（2026-12-25，直连自建服）

| 验证项 | 规模 / 场景 | 实测结果 | 备注 |
| :--- | :--- | :--- | :--- |
| 签名握手 + `jumbo` 失配告警 + `OpPing` + `off` | 2 节点（A `-jumbo` / B 标准） | 双方 `sigErr=0`、`ka=1`；双方日志均触发 `jumbo mismatch` 告警；`DataPing 440 B` `10/10`（`0%`，`P50=26.68 ms`，`decErr=0`）；A 执行 `POST /off` 后 B 立即收 `leave` 并回落 `peers=0` | `selfLoop=1`，`crossChan=0` |
| 4 节点签名网状组网 + 保活 | 4 节点同驻 `cid=1` | 全员 `peers=3`、`sigErr=0`、`ka=3/3/3/3` | 错峰 1.2 s 启动避免单 IP 突发限流 |
| 动态切频道迁子网 + 双频道隔离 | A `1→12` 后 B 跟进 `12`（C/D 留 `1`） | A 迁至 `10.244.12.x`（`peers=0`），B/C/D 降为 `peers=2`；B 入 `12` 后双微网各自签名握手（`A/B` `cid=12`，`C/D` `cid=1`，全员 `sigErr=0`）；并行 `DataPing` 均 `10/10`（`P50=27.36 / 28.06 ms`、`decErr=0`、`rx=tx=10`、`crossChan=0`） | 管理员终端 `-tun` 复核结果见下表 |
| 管理员终端 `-tun` 人工复核（2026-12-26） | 切频道迁 IP + 局域网广播发现 | **`-tun` 切频道迁 IP 通过**；局域网广播发现方面，**Minecraft `4445` 未触发发现，但其他软件局域网发现正常** | 广播复制链路可用，按验收通过收尾；MC `4445` 差异留待后续桌面端接入或按需排查 |

> **Phase 4 决策（`Go — 路线 A`）**：保留 `WhisperDataPlane` 作为 2–4 人自建服轻量联机实验方案。合规 `≤500 B` + `1280 B` 3 分片在原子整包限速下已稳定可用（`250 pps` 下 `ft=0`、约 `123` IP 包/s）；自建服 `-jumbo`（`≤1400 B`）可将有效吞吐翻倍至 `~250` IP 包/s（默认关闭，仅限自建服）。
>
> **好友联调环境检查清单**：
> - TS3 权限：同频道实验成员须具备匹配的 `i_client_whisper_power` / `i_client_needed_whisper_power`（建议统一 `50`）。
> - Windows 防火墙：`WeSpeakVLAN` 默认会被识别为“未识别/公用网络”，若 `ping` 或游戏连接被拦，需在防火墙放行该虚拟接口的 ICMPv4 与目标端口。
> - 限速推荐：常规/低速 TCP/UDP 保持默认 `60 pps / 32 KB/s`；Minecraft 等中低负载联机可设 `-pps 250 -bps 204800`（合规分片）或 `-jumbo -pps 250 -bps 327680`（两端须同时开启 `-jumbo`，不一致会在日志输出告警）。
> - PR 复核结果（2026-12-26）：`-tun` 切频道迁 IP（`10.244.<old>.x` → `10.244.<new>.x`）已通过，`prime256v1` 签名握手已通过；局域网广播发现在其他软件中通过（Minecraft `4445` 暂未触发，后续桌面端阶段按需排查）。

### 6.7 桌面端 GUI 接入与实测（2026-12-26，`feat/vlan-desktop-gui`）

- **双条件自动开关（无手动启停按钮，不持久化到服务端）**：
  - `VLAN 激活 ⟺ 本地启用（已确认风险 && 自动启用） && 当前频道名以 _vlan 结尾（去首尾空白、不区分大小写）`。
  - 默认 `AcceptedRisk=false`、`AutoEnableOnVLANChannel=false`、`AllowJumbo=false`、`BroadcastPorts` 为空（默认拒绝全部广播）。
- **固定最优参数预设（隐藏底层调优参数）**：
  - 公共常量：`MTU=1280`、`TCPMSS=1220`（自动 `MTU-60`）、`250 pps`、`YieldToVoice=false`、`MaxNodes=4`、`BroadcastPPS=5`。
  - 标准模式（默认）：`AllowFrag=true`、`AllowJumbo=false`、`204800 B/s`（`200 KB/s`）。
  - 高吞吐模式（默认关闭，显著告警“仅限自建服对比测试、两端需一致”）：`AllowFrag=false`、`AllowJumbo=true`、`327680 B/s`（`320 KB/s`）。
- **内置 `wintun.dll` 打包与方案 A 释放**：
  - 仅在 `-tags "experimental_vlan,embed_wintun"` 且目标为 `windows/(amd64|arm64)` 时编译内嵌；仓库不提交 `wintun.dll` 或 `internal/vlan/embedded/`。
  - 构建命令：
    ```powershell
    .\scripts\build-ts3gui-vlan.ps1 -WintunPath .\wintun.dll -Arch amd64 -Output .\dist\ts3gui-vlan.exe
    ```
  - 脚本校验 PE 架构与 Authenticode 签名、通过 `-ldflags` 钉扎 SHA-256 并在 `finally` 中删除暂存副本；运行时原子释放至 `<configDir>/WeSpeak/wintun/<sha256[:12]>/wintun.dll`，复用时重校 SHA-256，加载前执行 Authenticode 与 SHA-256 校验；非嵌入构建回退为 exe 同目录 / `System32` / 手动选择。
  - 已接入 `WintunSetLogger` 诊断回调（通过 `kernel32!lstrlenW` 安全拷贝 UTF-16，卸载前注销 `WintunSetLogger(0)`），在创建网卡/会话失败时透出底层日志。
- **频道内提醒与通道质量监控**：
  - 频道树 `_vlan` 徽标、顶栏状态徽标、频道内提醒条及 330 px 监控浮层（每 2 s `DataPing` 探测 RTT/丢包、60 点 RTT 折线图、速率与丢弃增量、`网卡与更多统计` 诊断计数）；首次无探测样本时显示“探测中”，避免刚握手误闪“通道良好”。
- **静音/闭麦 100% 丢包根因与修复**：
  - 现象：双机接入 `_vlan` 后，只要任一方点击关闭麦克风或关闭扬声器/耳麦，即触发双向 `100%` 丢包、`ping` 不通。
  - 根因：闭源 `ts3server` 在 `client_input_muted=1` 或 `client_output_muted=1` 时会静默丢弃 `VoiceWhisper` 帧。
  - 修复：`_vlan` 激活期间将静音与闭麦严格保持在客户端本地 `voice.Engine`（阻断本地采集发送与播放混音），服务端标志维持 `0`，并忽略服务端回显的 `false` 防止误取消静音/闭麦；UI 标注“本机静音”/“本机闭麦”/“本机静音/闭麦”，离开 `_vlan` 或停用后自动恢复服务端标志。
- **验收状态**：双机实测与静音/闭麦回归均已通过；待按需排查项保留至 Batch 2（无麦/无扬声器硬件 `client_input_hardware=0`/`client_output_hardware=0` 行为确认、Minecraft `4445` 广播发现、桌面端端口转发与测速面板）。
- **后续发行与交互打磨（`v0.2.3`–`v0.2.4`）**：
  - `97b88de`（`v0.2.3`）：GitHub Release Windows 构建（`release.yml` + `scripts/build-windows.ps1`）默认内置 `experimental_vlan` 与官方签名 Wintun `0.14.1`（校验 zip/dll SHA-256 与 Authenticode），默认关闭、可在设置页显式启用。
  - `0f45134`（`v0.2.4`）：Windows 桌面端非管理员权限启动虚拟网卡时提供「以管理员权限重启」一键提权入口。
  - `b40f20f` / `c7cdd1e`（PR #35，`v0.2.4`）：设置页 VLAN 卡片并入多级可展开菜单（默认折叠）；当本地已启用 VLAN 且位于 `_vlan` 频道但虚拟网卡未启动时，顶栏显示 `VLAN · 网卡未启动`，频道条与浮层隐藏虚拟 IP、节点数、RTT、丢包、速率及详细统计，改为未启动引导提示并提供提权重启/启动网卡与前往设置按钮。

---

## 7. 安全与风险清单

1. **防误发污染官方客户端**：未完成 `hello`/`hello_ack` 握手且不在当前频道白名单内的 `ClientId`，严禁加入 `VoiceWhisper` 目标列表。
2. **防反射/放大攻击**：实验期硬限制 `maxNodes = 4`（单包广播 `M <= 3`）；禁止转发非本虚拟子网或非白名单端口的广播包。
3. **密钥生命周期**：每次启用 VLAN 生成全新临时 X25519 密钥对，绝不落盘；断线、切频道或收到 `leave` 时立即清零内存中的对端密钥与会话状态。
4. **Windows TUN 权责与清理**：运行 Windows TUN 需管理员权限及可信来源的 `wintun.dll`（校验哈希，不随未签名来源自动下载）；进程异常/正常退出时均需清理会话与路由。
5. **凭据与测试 hygiene**：自建服务器地址、密码、测试账号仅通过环境变量注入（沿用仓库 `live_test` 约定），不硬编码提交。
