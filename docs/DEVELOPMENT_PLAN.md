# Go TeamSpeak 3 客户端开发计划

> 本文档规划了 `ts3client` 项目从当前“真机登录验证通过”阶段到“无界面核心与语音功能完备”，并最终接入 [`egoist/mygo`](https://github.com/egoist/mygo) 构建跨平台桌面图形界面的完整技术路线图。

---

## 1. 项目目标与核心设计原则

### 1.1 总体目标
打造一个自有、跨平台（Windows / macOS / Linux）、轻量且可长期维护的 Go 语言 TeamSpeak 3 客户端：
- **第一阶段（当前主线，无图形界面）**：完成协议层自动代码生成、Book 状态树同步、文本与频道基础交互、本地身份与书签持久化，以及基于 Opus 48kHz 的实时语音通话（含 PTT / VAD / 静音 / 闭麦 / Whisper 密语），并通过无界面 CLI 客户端完成真实服务器全流程验证。
- **第二阶段（基本功能全部完善后）**：基于 [`github.com/egoist/mygo`](https://github.com/egoist/mygo) 设计并开发跨平台桌面图形界面，复用完整无界面核心层。

### 1.2 核心设计原则
1. **跨平台与尽量零 CGO（`CGO_ENABLED=0`）**
   - 协议层、加解密、状态机、存储层 100% 纯 Go 实现。
   - 语音编解码（Opus）与音频设备采集/播放优先采用零 CGO 方案（如 `wazero` / `purego` / 纯 Go 系统调用），避免强依赖本地 C 编译工具链，与 `mygo` 的纯 Go 零 CGO 桌面应用理念保持一致。
2. **协议声明驱动（Spec-Driven）**
   - 以 `tsdeclarations/`（来自 `ReSpeak/tsdeclarations`）作为唯一协议事实源，通过代码生成器 `cmd/tsgen` 生成枚举、错误码、权限常量、命令编解码与 Book 状态映射，减少手写样板和协议偏差。
3. **UI 无关的核心架构（Headless Core + Service Facade）**
   - 所有协议细节、并发状态与音频管线均收敛在核心包内，对外通过 `service/` 门面提供纯结构体（JSON 可序列化 DTO）方法和强类型事件流。
   - 现阶段 CLI 客户端直接消费 `service/`；后期接入 `mygo` 时，只需通过 `mygo.Bind(...)` 绑定服务并通过 `mygo.NewEvent(...)` 桥接事件，核心业务零返工。
4. **分层可测与真机闭环**
   - 每一层均配套离线单元测试或 Mock 服务器集成测试；每个里程碑结束前必须在真实 TS3 服务器上与官方客户端交叉验证。

---

## 2. 当前基线（Milestone 0 ~ Milestone 6 — 已发布 `v0.4.0-rc1`，准备发布 `v0.4.0-rc2` / PR #44）

截至 **`v0.4.0-rc1`**（`5fe8928`，PR #10–#43）及 **`main` 最新合入 [PR #44](https://github.com/dplcz/wespeak/pull/44)**（`9bad7f9`），已完成 M0 握手登录基线、M1 协议代码生成/传输层完备化（含 PR #40 `_ts3._udp` SRV 解析与 PR #41 切网 UDP 无缝迁移）、M2 Book 状态树同步/高层客户端 SDK、M3 本地持久化存储（含 PR #34 可选 `PassphraseProtector` AES-256-GCM 加密与迁移，默认保持明文兼容）、M4 纯 Go 零 CGO 实时语音通话子系统（含纯 Go RNNoise 神经网络降噪、Automatic/Manual VAD、下压式限幅及 PR #28 零分配双滤波 PBFDAF + 回声感知 RES/NLP 桌面软件 AEC）、M5 面向 `egoist/mygo` 的纯 DTO 服务门面层（`service/`，已扩至 11 个服务域含 `ScreenShareService`）与 `cmd/ts3cli` 全面迁移，以及 M6 基于 `github.com/egoist/mygo`（`v1.0.0-beta.16`，PR #38 升级完成）的跨端共享界面（`internal/gui/`）、Windows/macOS/Linux 原生桌面端与 Android 客户端（`cmd/ts3android/`，详见 [`ANDROID_INTEGRATION_PLAN.md`](ANDROID_INTEGRATION_PLAN.md)）。PR #30–#36 完成传输证书链与安全加固（`BUG-009`）、包/加解密热路径零分配优化（`TASK-012`）、实验性频道 VLAN（`FEAT-029`，Windows 发行版自 `v0.2.3` 起默认内置官方签名 Wintun `0.14.1` 并默认关闭）、Android 音频路由快捷切换与磁盘 LRU 图片缓存；PR #42–#44 进一步落地实验性 **VLAN P2P UDP 打洞穿透**（`FEAT-031`，见 [`EXPERIMENTAL_VLAN_P2P.md`](EXPERIMENTAL_VLAN_P2P.md)）、**`_vlan` 频道屏幕共享**（`FEAT-030`，见 [`EXPERIMENTAL_SCREEN_SHARE.md`](EXPERIMENTAL_SCREEN_SHARE.md)）、`WVS1` 数据面选择性 NACK 重传、弱网观看端掉线与重看卡死自愈、`WVS1` 独立监控流量统计与独立窗口等比缩放修复（`CI 52908033166` 7/7 通过，含 Linux `-race`；各项实机验收进度详见 [`ISSUE_TRACKER.md`](ISSUE_TRACKER.md)）。29 个内嵌 `.wav` 提示音已无损压缩为 `.wav.z` 并完整入库。

| 模块 | 路径 | 当前能力 |
|---|---|---|
| 加解密与身份 | `internal/crypto/` | AES-128-EAX（`EAX*To` 池化零逃逸优化，16B/8B Tag）、P-256 身份生成与 LibTomCrypt DER 双向编解码、异步可取消 Hashcash 安全等级提升（带进度回调与单调进度保留）、ECDSA 证明、TS3 `.ini` 身份双向混淆/反混淆（严格对齐 §4.5）、固定官方根公钥的 TS3 3.1+ ECQV License 证书链与有效期嵌套校验（`BUG-009`）、可取消有界 RSA Puzzle 求解、会话密钥缓存（近 3 代 `genID` 自动淘汰）、密码 SHA1+Base64 哈希与 `UIDFromOmega` |
| 压缩算法 | `internal/quicklz/` | QuickLZ 1.5.0 Level 1 压缩与解压（完整兼容 C2S/S2C 压缩标志） |
| 底层封包 | `internal/packet/` | C2S(13B)/S2C(11B) 包头（`EncodeTo`/`ParseS2CTo` 热路径 `0 B/op`）、9 种包类型、标志位（`UE`/`CP`/`NP`/`FR`）、`Init0..4` & `Init127`、命令分片切分 |
| 命令解析 | `internal/command/` | TS3 参数转义/反转义、`|` 多行响应解析、有序命令构造器、`IsLow` 标记、`return_code` 注入、`Command.String()/Bytes()` 往返序列化 |
| 离线测试模拟 | `internal/ts3mock/` | 纯 Go 本地 TS3 3.1+ UDP 协议模拟服务器（支持分片/压缩命令、多会话重连、`notifyconnectioninfo`/`notifyserverconnectioninfo`、`524`/权限错误注入及双向加密语音）与可控模拟音频设备后端，支撑离线并发与恢复压测 |
| 协议代码生成 | `cmd/tsgen/` | 纯 Go 零依赖 TOML+CSV 生成器（支持 `-target protocol` 与 `-target book`，`go generate ./...` 幂等，`TestGeneratorIdempotent` 双向守护） |
| 强类型协议层 | `protocol/` | 自动生成 16 组枚举/Bitflags、196 个错误码（`*TS3Error` 支持 `errors.Is` 与 `524` `FloodRetryAfter()` 解析）、249 个权限常量、228 条 S2C/C2S 消息及统一 `DecodeS2C(cmd)`（兼容负数 `IconId`、`-1` 无符号配额与未知字段跳过） |
| 传输层 | `transport/` | UDP 收发循环、`_ts3._udp` SRV 解析与回退（`BUG-011`）、切网 UDP 无缝迁移（PR #41，`2 MiB / 1 MiB` 缓冲调优）、握手状态机（默认拒绝非官方 `root`、禁用握手后 `FakeKey` 回退、重组/分片上界与日志密码脱敏）、`Command`/`CommandLow` 双通道收发与 ARQ、加密及明文（`SharedMac` 校验）S2C `Ack`/`AckLow` 与 `Ping`/`Pong`、`Voice`/`VoiceWhisper` 独立 `PId`/`GenId` 16-bit 回绕收发与加密/明文自动切换、零分配 60s 滑动窗口上下行码率（1s/1m 分流）、滚动 Ping 抖动（`PingDeviation`）与超时 Ping 清理防泄露、`SetConnectionInfo` 完整指标上报、静默心跳超时检测与 `initserver` 先投递保障 |
| 状态镜像层 | `book/` | 混合式代码生成（11 个实体深拷贝模型 + 29 条 `MessagesToBook` 同步规则）+ 并发安全 `RWMutex` 包装、前驱链表 `Order` 维护与有序频道树构建、频道订阅状态跟踪（§4.8）、语音加密有效状态判定与运行时 `IsTalking`/`IsWhispering` 扩展 |
| 本地持久化层 | `storage/` | 纯 Go 零依赖 JSON 原子落盘（默认便携 `<exe>/data`，`go-build`/只读目录自动回退 `os.UserConfigDir()/gots3client`，支持 `-config-dir` / `TS3CLIENT_CONFIG_DIR` 覆盖）；多身份 CRUD、默认身份、TS3 `.ini` 双向导入导出与 UID 校验、异步可取消安全等级提升；书签与每用户音量/音频/快捷键/日志/VLAN 设置持久化；`SecretProtector` 默认 `PlaintextProtector`，已实现标准库 `PassphraseProtector`（PBKDF2-HMAC-SHA256 + AES-256-GCM）与 `Store.MigrateSecretProtector`（`FEAT-027`，待接入 GUI 入口） |
| 实时语音子系统 | `voice/` | `voice/protocol`（Voice & `NP=0`/`NP=1` Whisper 编解码、加密判定、300ms 说话超时跟踪）；`voice/codec`（纯 Go `github.com/thesyncim/gopus` 封装 `OpusVoice`/`OpusMusic`、品质码率映射、In-Band FEC、PLC 与软限幅）；`voice/pipeline`（16-bit `VId` 回绕自适应 Jitter Buffer、多路立体声混音器、纯 Go RNNoise 降噪、Automatic/Manual VAD、TX 增益与下压限幅/AGC、PTT/持续发送/Whisper 路由）；`voice/audio`（跨平台抽象接口 + 零锁 SPSC 环缓冲/帧池/重采样器 + Windows WASAPI + macOS Core Audio + Linux libpulse）；`voice.Engine` 协调器（受 `wg` 追踪的防重入设备失效自动恢复） |
| 高层客户端 SDK | `client/` | 完整 `Connect` 编排（含 `channellistfinished` + 自身入场等待 + 自动全频道订阅）、频道切换与密码哈希、三类文本聊天与 `Poke`、自身状态与语音硬件/静音联动、按需异步通知等待查询（`FetchClientConnectionInfo`/`FetchServerConnectionInfo`/`FetchChannelDescription`/`FetchClientVariables`/`FetchServerVariables`）、语音生命周期与频道加密/编解码热切换、防抖合并及带 `524` 退避重试的硬件上报、非阻塞多订阅者强类型事件总线、指数退避自动重连与重连后 `Book`/`Voice`/静音状态重建 |
| 服务门面层 | `service/` | 面向 `egoist/mygo` 的纯 Go 零 UI 依赖服务门面：`service.App` 顶层协调器（单会话管理并预留 `SessionID`、支持跨会话反复连断、非阻塞多订阅者事件总线 + 20Hz 音频电平节流 + 背压下挥发事件优先丢弃）+ **11 大纯 JSON `camelCase` DTO 服务**（`Connection`/`Channel`/`Chat`/`Voice`/`Identity`/`Bookmark`/`AudioDevice`/`BluetoothAudio`/`VLAN`/`ScreenShare`/`Update`，含离线试麦、提示音、头像/图标、管理/投诉/临时密码/`logview`/`bandelall`/`SendChatClosed`、`WVS1` 独立监控统计及 `SubscribeScreenFrames` 高频帧回调）+ 统一 `*service.Error` 错误码与 `524` `RetryAfterMs` 映射 + 反射契约门禁测试 |
| 实验性频道 VLAN 与 P2P | `internal/vlan/` & `cmd/ts3vlan/` | 桌面与 CLI 专用（移动端排除，`FEAT-029` / `FEAT-031`）：`prime256v1` 签名 `plugincmd` 控制面 + E2EE `VoiceWhisper`（`X25519` + `HKDF-SHA256` + `AES-256-GCM`、`256-bit` 滑窗）数据面、`TouchPeer` 保活续命与单播 `OpHello` 自愈、原子整包限速、可选单双栈 UDP P2P 打洞直连（LAN/IPv6/UPnP/STUN、失败平滑回退 Whisper），独立 `cmd/ts3vlan`（端口转发与可选 Windows Wintun L3 TUN）；桌面端双条件自动接入、Windows 发行版默认内嵌签名 Wintun `0.14.1`（默认关闭） |
| 实验性 `_vlan` 屏幕共享 | `internal/screenshare/` | Windows 桌面端优先（移动端排除，`FEAT-030`）：零 CGO `mygo/plugins/screencapture` + Media Foundation H.264 软/硬编解码、`HybridScreenTransport`（P2P 直连 + Whisper 定向组播）、`WVS1` 选择性 NACK 重传（`MediaType=3`）、弱网自愈（关键信令解耦、单飞可取消 `req_idr`、静默 `3 s` 续订）及三档极简预设 |
| 交互式终端与调试工具 | `cmd/ts3cli/` & `cmd/ts3login/` | `cmd/ts3cli` 已全面迁移为纯 `service/` 消费端（AST 静态导入单测守护零核心层耦合），覆盖全部离线管理子命令（`devices`/`identity`/`bookmark`/`settings`）、书签/持久化/一次性身份连接与完整在线 REPL（频道树、聊天/戳一戳、改状态、全套语音/RNNoise/VAD/PTT/Whisper 控制，以及新增 `/stats` `/net` 连接统计查询）；保留 `cmd/ts3login` 用于底层排查 |
| 跨端共享 GUI 与入口 | `internal/gui/`、`cmd/ts3gui/` & `cmd/ts3android/` | 基于 `github.com/egoist/mygo`（`v1.0.0-beta.16`，PR #38）的跨端原生 GPU UI（桌面端 `CGO_ENABLED=0`、Linux 升级 GTK 4 + Vulkan，Android 端 `CGO_ENABLED=1`）：含 5 大视图（工作区/书签/身份/音频/设置，音频与通用设置采用多级可展开结构）、未保存变更提示、自绘标题栏/频道树（含头像与图标、断线保留与重连回原频道）/多标签聊天（BBCode 渲染与补全、`HostBanner`/`HostButton`）/屏幕共享舞台与独立等比缩放窗口/三态详情栏/语音底座/GPU 试麦电平条/延迟曲线/`Ctrl+K` 面板、Android 音频路由快捷切换、`<configDir>/cache/` 有界 LRU 磁盘图片缓存、系统托盘、全局快捷键与跨平台 `HoldKeyMonitor`、29 类本地事件提示音、VLAN 频道提示与合并流量监控浮层，以及 AST 边界/文案/无 GPU 渲染契约测试 |

### 2.1 M0~M6 实测结论与避坑记录（后续里程碑须知）
1. **真实 TS3 `3.13.7` 下发明文 `Ack`/`AckLow`**：虽然 `ts3protocol.md` §3.2.3 称 Ack 加密，但实测真实 TS3 `3.13.7` 服务端下发的 S2C `Ack` 带 `FlagUnencrypted (0x80)`、`MAC == SharedMac` 与 2 字节明文 `PId`；`transport/` 已同时兼容加密与 `SharedMac` 校验的明文 Ack（含单测与真机 `len(pending) == 0` 断言）。
2. **`CommandLow` 实测分发**：`channelgetdescription` 返回的 `notifychanneledited`、`notifyclientpoke` 以及 `getconnectioninfo` 返回的 `notifyconnectioninfo` 均经 `PacketTypeCommandLow` 下发；`protocol.DecodeS2C` 依赖 `cmd.IsLow` 自动区分 `*ChannelEditedLow` 与 `*ChannelEdited`。
3. **线协议宽容解析**：服务端会对无符号语义字段下发负数（例如 `IconId` 的负 `int32`、`channel_storage_quota=-1`），以及在未声明扩展字段时附加新键；`protocol/` 与 `book/` 均保持宽容解析。
4. **语音加密测试频道 `"饥"` 实测确认**：已确认测试频道 `"饥"` 为 `OpusVoice`（`quality=6`）、启用语音加密（`channel_codec_is_unencrypted=0` 且服务器 `CodecEncryptionMode=PerChannel`）、无进入密码（`channel_flag_password=0`）；M4/M5 均已完成该频道内真实服务端加密 `Voice` 与 `VoiceWhisper` 实测验证。
5. **TS3 Guest 反刷屏限流（`ErrClientIsFlooding` / 524）与权限差异**：以全新访客身份在极短时间内连续下发十余条写命令会触发服务端反刷屏桶（错误码 `524`，`extra_msg` 含 `retry in <ms>`），且默认访客无 `b_client_modify_own_description`（返回 `ErrPermissionsClientInsufficient` / `2568`）；`service/` 已统一映射 `TS3_FLOODING`（含 `RetryAfterMs`），并对连接统计远端刷新设置默认 3s TTL 防刷屏保护。
6. **`clientupdate` 实测校验规则**：`client_nickname` 强制要求 3~30 字符且 UTF-8 ≤ 30 字节（否则返回 `1541 parameter_invalid_size`）；`client_talk_request=1` 仅允许在 `channel_needed_talk_power > client_talk_power` 且未获授 `client_is_talker` 的受控频道发起，普通频道下发会返回 `1538 parameter_invalid`（`client_talk_request=0` 可正常撤销）。
7. **`github.com/moutend/go-wca v0.3.0` Windows COM 实查避坑**：`v0.3.0` 中 `IMMDeviceEnumerator.GetDevice()` 与 `UnregisterEndpointNotificationCallback()` 返回 `E_NOTIMPL`，`AUDCLNT_E_*` 常量缺少高位 `0x88890000`、`IMMDevice.Activate` 误传 `&ctx`、`IMMDevice.GetId` 在失败分支解引用空指针、`PROPVARIANT.String()` 在空值崩溃且自带 `CoTaskMemFree`；`voice/audio/wasapi_windows.go` 已通过安全 VTable 封装与完整 HRESULT 常量彻底规避。
8. **`ConnectionInfo` 访客权限差异（M5 实测确认）**：在真实 TS3 `3.13.7` 上，默认访客对自身执行 `getconnectioninfo` 可正常收到 `notifyconnectioninfo`（含服务端视角 C2S 丢包率与 `idle_time`），但无权调用 `serverrequestconnectioninfo`（服务端全局统计）；`ConnectionService.GetStats` 已设计为本地实时 `transport` + `voice RX` 指标必返、服务端客户端/全局统计按需 TTL 刷新并优雅降级（不因权限不足导致整体报错）。
9. **`internal/gui/sounds` 嵌入式提示音（`TASK-002` / `TASK-007`）**。仓库跟踪 29 个无损压缩的 `assets/*.wav.z`，播放器在解码缓存未命中时恢复 WAV。运行 `go run ./scripts/pack_sounds.go -unpack internal/gui/sounds/assets build/wav` 导出原音，运行 `go run ./scripts/pack_sounds.go build/wav internal/gui/sounds/assets` 重新打包。修改音源后需复核并更新 `sounds_test.go` 中的参考摘要。

---

## 3. 目标分层架构与目录规划

```text
+-----------------------------------------------------------------------+
|  表现层（UI / 入口）                                                   |
|  - cmd/ts3cli      (M2~M5: 交互式无界面客户端，完整验证所有基本功能)    |
|  - cmd/ts3gui      (M6+: 基于 egoist/mygo 的桌面图形界面 + 前端)       |
+-----------------------------------+-----------------------------------+
                                    |  JSON-safe DTO + 强类型事件流
                                    v  (后期直接 mygo.Bind / mygo.NewEvent)
+-----------------------------------------------------------------------+
|  服务门面层  service/                                                  |
|  ConnectionService / ChannelService / ChatService / VoiceService /    |
|  IdentityService / BookmarkService / AudioDeviceService               |
+-----------------------------------+-----------------------------------+
                                    v
+-----------------------------------------------------------------------+
|  核心客户端协调层  client/                                             |
|  会话生命周期、重连控制、return_code 请求等待、命令编排、事件分发        |
+------------------+----------------------------------+-----------------+
                   |                                  |
                   v                                  v
+------------------------------------+  +-------------------------------+
|  状态镜像层  book/                 |  |  实时语音子系统  voice/        |
|  Server / Channels / Clients /     |  |  - protocol (Voice/Whisper)   |
|  ServerGroups / ChannelGroups      |  |  - codec    (零 CGO Opus)     |
|  并发安全 RWMutex + 树形索引 + 快照 |  |  - audio    (零 CGO 采集/播放)|
+------------------+-----------------+  |  - pipeline (JB/混音/VAD/PTT) |
                   |                    +---------------+---------------+
                   v                                    |
+------------------------------------+                  |
|  强类型协议层  protocol/           |  +-------------------------------+
|  由 cmd/tsgen 从 tsdeclarations    |  |  本地持久化层  storage/        |
|  自动生成 Enums/Errors/Messages    |  |  身份、书签、用户配置 (纯 Go)  |
+------------------+-----------------+  +-------------------------------+
                   |                                    |
                   v                                    |
+-------------------------------------------------------+---------------+
|  可靠传输与加密层  transport/  &  internal/{crypto,packet,quicklz,cmd}|
|  Command / CommandLow / Voice / VoiceWhisper / Ack / AckLow / Ping    |
+-----------------------------------------------------------------------+
```

### 规划目录结构

```text
ts3client/
├── docs/
│   ├── DEVELOPMENT_PLAN.md    # 本文档
│   └── M6_GUI_DESIGN.md       # [M6] 纯 Go mygo 桌面客户端设计方案
├── tsdeclarations/            # 外部协议声明参考仓库（由 .gitignore 排除，供 tsgen 读取）
├── cmd/
│   ├── tsgen/                 # [M1] 从 tsdeclarations 生成 protocol/ 与 book/ 代码
│   ├── ts3login/              # [M0] 最小握手登录调试工具（保留用于底层排查）
│   ├── ts3cli/                # [M2~M5] 完整无界面交互终端（覆盖状态、聊天、语音、书签）
│   ├── ts3vlan/               # [FEAT-029] 实验性频道 VLAN 独立 CLI（探测、基准、转发、Windows TUN）
│   ├── ts3gui/                # [M6] 基于 egoist/mygo 的纯 Go 零 CGO 原生桌面 GUI 入口
│   └── ts3android/            # [M6] 基于 egoist/mygo 的 Android 移动端薄入口
├── internal/
│   ├── gui/                   # [M6] 桌面与 Android 共享视图/组件/状态/主题/提示音
│   ├── androidvoice/          # [M6] Android Kotlin 前台通话保活与扫码插件
│   ├── vlan/                  # [FEAT-029/031] 实验性频道 VLAN 与 P2P 核心包（移动端排除）
│   ├── screenshare/           # [FEAT-030] 实验性 _vlan 频道屏幕共享与 WVS1 NACK（移动端排除）
│   ├── command/               # [M0] TS3 命令行编解码与转义
│   ├── crypto/                # [M0] EAX / P-256 / Hashcash / ECQV License / RSA Puzzle
│   ├── packet/                # [M0] UDP 报文头与包结构
│   ├── quicklz/               # [M0] QuickLZ 1.5.0 Level 1
│   └── ts3mock/               # [M5+] 本地纯 Go TS3 3.1+ 仿真服务端与模拟音频后端
├── transport/                 # [M0+M1+M4] UDP 传输、握手、ARQ、CommandLow、Voice 收发通道
├── protocol/                  # [M1] 自动生成的枚举、错误码、权限与强类型消息
├── book/                      # [M2] 并发安全状态树与 MessagesToBook 自动状态同步引擎
├── storage/                   # [M3] 身份、书签、应用设置的跨平台本地持久化
├── voice/                     # [M4] Voice/Whisper 协议、零 CGO Opus、音频 I/O、JB/混音/VAD/PTT
├── client/                    # [M2~M5] 高层客户端 SDK（连接、操作 API、事件总线、重连）
└── service/                   # [M5] 面向 CLI 与 mygo 的纯 DTO 服务门面层
```

---

## 4. 分阶段开发路线图

### Milestone 1：协议代码生成与传输层完备化（`cmd/tsgen` + `protocol/` + `transport/`）— ✅ 已完成（`4ec1fd6`）

**目标**：告别手写原始命令字符串，用声明文件驱动强类型协议层，并补齐完整客户端必需的传输层机制。

- **核心任务**
  1. **实现代码生成器 `cmd/tsgen`**（纯 Go，支持 `go generate ./...` 幂等生成）：
     - 解析 `tsdeclarations/Enums.toml` → `protocol/enums_gen.go`（14 个枚举 + 2 个 Bitflags，含 `Codec`、`CodecEncryptionMode`、`Reason`、`TextMessageTargetMode`、`ClientType`、`ChannelType` 等）。
     - 解析 `tsdeclarations/Errors.csv` → `protocol/errors_gen.go`（196 个 TS3 错误码及实现 `error` 接口的 `*protocol.TS3Error`）。
     - 解析 `tsdeclarations/Permissions.csv` → `protocol/permissions_gen.go`（249 个权限名常量）。
     - 解析 `tsdeclarations/Messages.toml` → `protocol/messages_gen.go`（强类型 S2C/C2S 消息结构体、序列化与反序列化器，支持多行 `|` 列表与可选字段指针；遇到声明外未知字段默认宽容跳过并打 Debug 日志）。
  2. **增强 `transport/` 传输层**：
     - 补齐 `PacketTypeCommandLow (0x03)` 与 `PacketTypeAckLow (0x07)` 的独立序列号空间、重传队列、乱序重排与分片重组（`notifyconnectioninfo`、`clientgetvariables` 等命令走低优通道）。
     - 实现 `return_code` 请求-响应关联器（`SendCommandAndWait(ctx, cmd)`）：自动注入唯一 `return_code`，异步匹配服务端 `error` 响应并解析为 `*protocol.TS3Error` 或 `nil`。
     - 统一并完善 `GenId` 滚动（`PacketId` 从 `0xFFFF -> 0x0000`）边界处理。
     - 固化真机验证通过的默认握手配置（保留调试选项作为高级配置）。
- **验收结果（已达成）**
  - `go generate ./...` 幂等无抖动（`cmd/tsgen/main_test.go` `TestGeneratorIdempotent` 守护）。
  - 全量 7 个包离线测试通过（含 `GenId` `65534->65535->0->1` 回绕、`CommandLow`、`return_code` 成功/失败与断线解除阻塞、明文 `SharedMac` S2C Ack）。
  - 真机 `go test -tags=live -v ./transport -run TestLiveM1ProtocolAndTransport` 通过（10 类真实 S2C 命令 0 解码错误、0 未确认残留包）。

---

### Milestone 2：Book 状态树同步与高层基础交互（`book/` + `client/` + `cmd/ts3cli` 初版）— ✅ 已完成

**目标**：建立与官方客户端一致的本地世界观（服务器、频道树、在线成员、组信息），并提供高层交互能力。

- **核心任务**
  1. **实现并发安全状态库 `book/`**（参照 `Book.toml` 与 `MessagesToBook.toml`）：
     - 核心实体：`Server`、`Channel`（含 `OptionalChannelData`）、`Client`（含 `OptionalClientData`、`ConnectionClientData`、`IsTalking`/`IsWhispering` 运行时状态）、`ServerGroup`、`ChannelGroup`。
     - 状态同步规则引擎：自动处理 `initserver`、`channellist`、`channellistfinished`、`notifychannelcreated/edited/deleted/moved`、`notifycliententerview/leftview/moved/updated`、`notifyserveredited/updated`、`notifyservergrouplist`、`notifychannelgrouplist`。
     - 频道树构建器：正确依据 `Parent` 与 `Order`（前驱频道链表）生成与官方客户端一致的有序频道树快照。
     - 频道订阅状态跟踪（遵循 `ts3protocol.md` §4.8 订阅规则）。
  2. **实现高层客户端 `client/`**：
     - 完整连接与初始化编排：`Dial` → 收集初始 `channellist` 至 `channellistfinished` → 按配置执行 `channelsubscribeall` → 派发 `Ready` 事件。
     - 频道与视图操作：`JoinChannel(channelID, password)`、`SubscribeChannel`、`SubscribeAll`、`UnsubscribeChannel`。
     - 文本聊天与互动：`SendServerMessage`、`SendChannelMessage`、`SendPrivateMessage`、`PokeClient`。
     - 自身状态修改：`SetNickname`、`SetAway(bool, message)`、`SetInputMuted`、`SetOutputMuted`、`SetDescription`、`RequestTalkPower`。
     - 强类型事件总线（非阻塞派发、支持多订阅者）：连接状态、频道树变更、成员进出/移动/状态变更、收到文本消息、被戳一戳、被踢出/断线原因。
     - 自动重连策略（可配置开关、指数退避、重连后自动清空并重建 `Book` 状态）。
  3. **搭建 `cmd/ts3cli` 初版**：
     - 支持打印实时频道树及成员列表、切换频道、发送服务器/频道/私聊消息、戳一戳、改昵称/静音/离开状态。
- **验收标准**
  - 登录真实 TS3 服务器后，CLI 打印的频道层级、排序与成员分布与官方客户端 100% 一致。
  - 在官方客户端中移动人员、编辑频道、发消息或戳一戳，本客户端事件与状态实时同步；反之亦然。

---

### Milestone 3：本地持久化与配置管理（`storage/` + `cmd/ts3cli`）— ✅ 已完成

**目标**：具备真实客户端的账号身份留存与书签体验，全部纯 Go、零外部数据库依赖。

- **核心任务**
  1. **跨平台便携优先配置目录**：默认落盘至程序同目录 `data/`（已被 `.gitignore` 忽略防误提交），在 `go run`/`go test` 临时构建目录或只读安装目录中自动回退至 `os.UserConfigDir()/gots3client`（刻意避开 Windows 官方客户端 `%AppData%\TS3Client`），并支持 `-config-dir` 参数与 `TS3CLIENT_CONFIG_DIR` 环境变量覆写；全文件采用同目录临时文件 + `Sync` + `Rename` 原子替换写入。
  2. **身份管理 `storage/identity.go` & `storage/identity_ini.go`**：
     - 支持多身份增删改、默认身份标记、后台异步提升 Hashcash 安全等级（带进度回调、定期检查点与取消后保留最佳进度）。
     - 双向兼容官方 TS3 `.ini` 身份导入与导出（严格对齐 `ts3protocol.md` §4.5 异或顺序与 Qt `QSettings` 引号格式，加载时校验 UID 一致性）。
     - 敏感密钥文件 `identities.json` / `bookmarks.json` 限制最小权限（`0600`），预留 `SecretProtector` + `SecretEnvelope` 可选主密码加密扩展点（默认 `PlaintextProtector`）。
  3. **书签管理 `storage/bookmark.go`**：
     - 存储服务器地址、端口、服务器密码、默认频道与频道密码、绑定身份 ID、昵称、默认 Token、自动订阅开关、备注名与最近连接时间。
  4. **应用配置 `storage/settings.go`**：
     - 存储音频输入/输出设备偏好、采集模式（VAD / PTT / 持续发送）、VAD 阈值与尾音延迟、按键映射、主音量/每用户独立音量记忆、日志配置。
- **验收结果（已达成）**
  - 全量 11 个包离线测试通过（含官方 TS3 `.ini` 双向往返与 UID 篡改检测、异步 Hashcash 进度与取消、书签/设置 CRUD 与原子写入、`SecretProtector` 扩展点与便携目录回退测试）。
  - 真机联调 `go test -tags=live -count=1 -v ./cmd/ts3cli -run TestLiveM3PersistentIdentityAndBookmark` 通过：使用隔离临时目录中保存的书签与身份连接真实服务器，导出 `.ini` 并导入到第二隔离目录再次连接，服务端两次识别为完全相同的 `UID` 与 `cldbid`（连接计数递增），且不污染本机目录。

---

### Milestone 4：实时语音通话（`voice/` — 纯 Go 零 CGO）— ✅ 已完成

**目标**：完整实现 TS3 双向实时语音通话、Opus 48kHz 编解码、音频设备采集播放、VAD/PTT、静音/闭麦及 Whisper 密语。

#### 4.1 语音数据包层与加密控制（`transport/` + `voice/protocol/`）
- 按 `ts3protocol.md` §1.8.1 ~ §1.8.2 实现收发封包：
  - `Voice` C2S：`VId(u16) + Codec(u8) + Data`；`Voice` S2C：`VId(u16) + ClientId(u16) + Codec(u8) + Data`
  - `VoiceWhisper` C2S：经典模式（`NP=0`，`ChannelIDs` + `ClientIDs`）与新协议模式（`NP=1`，`GroupWhisperType` + `GroupWhisperTarget` + `TargetId`）；`VoiceWhisper` S2C：`VId(u16) + ClientId(u16) + Codec(u8) + Data`
- 语音加密自动切换：依据 `Server.CodecEncryptionMode`（`PerChannel` / `ForcedOff` / `ForcedOn`）和当前 `Channel.IsUnencrypted`，自动切换 AES-128-EAX 加密或 `FlagUnencrypted (0x80)` + `SharedMac` 明文模式，并与 `transport/` 中 `TypeVoice`/`TypeVoiceWhisper` 独立 `PId`/`GenId` 16-bit 回绕追踪联动。
- 说话结束帧与状态联动：停止说话时自动发送空 `Data` 语音包（§4.6）；收到他人语音包、空结束包或 300ms 超时时同步 `Book` 中 `IsTalking` / `IsWhispering` 状态并派发 `ClientTalkingChangedEvent`。
- 硬件/静音状态同步：通过 `clientinit` 与 `clientupdate` 正确上报 `client_input_hardware`、`client_output_hardware`、`client_input_muted`、`client_output_muted`，并完善 `SetConnectionInfo` 语音包/字节统计。

#### 4.2 纯 Go 零 CGO Opus 编解码实现（`voice/codec/`）
- **最终选型（POC + Benchmark 锁定）**：采用纯 Go 实现的 **`github.com/thesyncim/gopus`（`v0.2.11`）**，全链路 `CGO_ENABLED=0`、原生支持 SILK / Hybrid / CELT 全模式及与官方 `libopus` 双向互通。
- 抽象 `Encoder` / `Decoder` 接口并基于 `gopus` 封装：全管线统一 48kHz 交错 `float32` PCM（20ms = 960 样本/声道），支持 `OpusVoice`（Mono、`ApplicationVoIP`、`SignalVoice`，默认开启 In-Band FEC 3% 丢包预期、`Complexity=8`、关闭 DTX，确保 `Quality=6` 完整保留 20kHz Fullband 不降带宽）与 `OpusMusic`（Stereo、`ApplicationAudio`、`SignalMusic`），按频道 `CodecQuality (0..10)` 动态调整目标码率与最大带宽（`OpusVoice`: `8~80 kbps`，`Quality=6` 为 `40 kbps`；`OpusMusic`: `16~128 kbps`），支持 PLC、In-Band FEC 恢复及状态化 `PCMSoftClip` 软限幅。

#### 4.3 跨平台零 CGO 音频设备采集与播放（`voice/audio/`）
- 平台无关接口 `DeviceManager`、`CaptureStream`、`PlaybackStream` 配合 SPSC `Float32Ring`、`FramePool` 及 PCM 转换器使用。Windows 使用 WASAPI，macOS 通过 `purego` 调用 Core Audio 枚举设备、Audio Queue 采集与播放、AVFoundation 请求麦克风授权。Linux 通过 `libpulse.so.0` 接入 PulseAudio 或 PipeWire 的兼容服务。系统输出监听源仅接受完整 ID 显式选择，默认输入与设备恢复均排除它。
- **Windows 最终选型与深度实现**：采用纯 Go 零 CGO 的 **`github.com/moutend/go-wca`（`v0.3.0`）** 驱动 WASAPI / Core Audio：
  - 独立 `runtime.LockOSThread()` + MTA COM 初始化/释放与可选 MMCSS `"Pro Audio"` 线程优先级提升；
  - 默认角色 `EConsole`、共享模式事件驱动（`EVENTCALLBACK`）+ `WaitForMultipleObjects` 双事件瞬时停止；
  - 播放固定 48kHz Stereo、采集随频道切换 1ch/2ch，共享缓冲 `max(defaultPeriod, 20ms)`；
  - 主路径使用 `AUDCLNT_STREAMFLAGS_AUTOCONVERTPCM | SRC_DEFAULT_QUALITY`，失败自动回退硬件原生 `GetMixFormat()` + 纯 Go 重采样转换；
  - 规避 `go-wca v0.3.0` 的 `GetId`/`Activate`/`PROPVARIANT`/HRESULT 缺陷，设备失效（`0x88890004`）时自动尝试恢复/回退默认设备并同步硬件状态。

#### 4.4 语音处理管线与集成（`voice/pipeline/` + `voice/` + `client/` + `cmd/ts3cli/`）
- **接收端（RX）**：按 `ClientId` 维护支持 16-bit `VId` 回绕的自适应 Jitter Buffer（20~60ms），优先利用下一帧 In-Band FEC 恢复单包丢失、不足时回退 Opus PLC，空闲超时自动回收解码器；多路立体声混音器支持每用户 UID 独立音量（`storage.AudioSettings.UserVolumes`）、主音量、防削波软限幅及对旧 Speex/CELT 编解码器的优雅告警跳过。
- **发送端（TX）**：
  - **纯 Go 神经网络背景降噪（`github.com/VoiceBlender/rnnoise-go`，BSD-3-Clause，零 CGO）**：`OpusVoice` 语音频道默认开启 `medium` 档位（前置 80Hz 巴特沃斯高通 + 48kHz 原生 2×10ms 帧 RNNoise，`-32 dB` 频带底噪门限，热路径零分配，单帧 ~80 µs），持续在说话与 500ms 尾音延迟期实时抑制风扇/电流/环境底噪，切入 `OpusMusic` 音乐频道自动旁路；支持 `/voice ns [off|low|medium|high]` 运行时切换与持久化；
  - **Automatic / Manual 双模式 VAD**：默认 **Automatic VAD**（融合 RNNoise 1 帧对齐神经语音概率 + `gopus.SpeechDetector` 48kHz 语音概率 + 自适应底噪 SNR + 2 帧抗敲击确认）与 **Manual Volume Gate**（双阈值 6dB 滞回），配合 60ms Pre-roll 前导防吃字头、10ms 淡入 / 20ms 尾帧淡出、500ms 帧计数 hangover 与 1.5s 延迟 `enc.Reset()`；
  - **电平平衡与控制**：降噪开启时默认启用下压式温和语音限幅（仅衰减高于 `-24 dBFS` RMS / `-3 dBFS` Peak 的过响麦克风，不抬高静音底噪），配合可持久化 TX 输入增益 `/voice gain <-24..+24 dB>` 与可选双向慢速 AGC（`/voice dsp on`，默认关闭）；支持 PTT、持续发送模式，实时计算 RMS/Peak/NoiseFloor/SpeechProb 并节流派发 `AudioLevelEvent`，Deafen（`OutputMuted`）本地阻断 TX 而不篡改服务端 `client_input_muted`，完整支持 `NP=0`/`NP=1` Whisper 路由与正常/密语切换自动补发 EOS。
- **`client/` & `cmd/ts3cli` 集成**：接入 `storage.AudioSettings`，支持 `-no-audio` / `-input-device` / `-output-device`、`ts3cli devices` 及 `/devices` `/voice`（含实时 `\r` 刷新 `/voice meter`、`/voice ns`、`/voice gain` 与 `/voice dsp`）`/input` `/output` `/mode` `/vad`（支持 `auto`/`manual`）`/ptt` `/vol` `/whisper` 全套 REPL 语音交互命令。

- **Milestone 4 验收结果（已达成）**
  1. 全量 16 个包离线测试通过（`CGO_ENABLED=0`）：覆盖 Voice/`NP=0`/`NP=1` Whisper、加密自动切换、`0xFFFE -> 0x0002` 16-bit `PId`/`GenId` 与 `VId` 回绕、`gopus` `OpusVoice`/`OpusMusic` 编解码与 FEC/PLC、双说话人加密回环 WAV 端到端验证，以及无声卡环境下的环形缓冲/格式转换/重采样单测；`windows/amd64`、`linux/amd64`、`darwin/arm64` 交叉编译全部通过。
  2. Windows 实机 WASAPI 冒烟验证通过（`go test -tags=live -v ./voice/audio -run TestLiveWASAPIDeviceAndStreamSmoke`：48kHz 采集与立体声播放 0 overrun / 0 underflow）。
  3. 真实 TS3 `3.13.7` 服务器联调通过（`go test -tags=live -v ./client -run TestLiveM4`）：在加密频道 `"饥"`（`OpusVoice`, `quality=6`, `PerChannel`）验证了单端及双端加密 `Voice` 与 `VoiceWhisper` 实测中继、`gopus` 零错解码、空结束帧、蓝灯/红灯及硬件/静音状态同步，无目录污染。
  4. 实机人工交叉测试：可通过 `cmd/ts3cli` 在 Windows 下配合官方 TS3 客户端交互验证双向语音、多人混音、VAD/PTT、静音/闭麦与 Whisper 密语。

---

### Milestone 5：面向 `mygo` 的服务门面层、完整 CLI 与稳定性加固（`service/` + `cmd/ts3cli`）— ✅ 已完成

**目标**：在启动 GUI 之前，把核心能力和对外契约打磨到“可直接挂上桌面外壳”的就绪状态，不引入 `mygo` 依赖并维持全链路 `CGO_ENABLED=0`。

- **核心交付与架构冻结**
  1. **`service/` 纯 DTO 服务门面层（严格对齐 `egoist/mygo` 绑定习惯）**：
     - 顶层应用协调器 `service.App`：统一管理配置目录、本地持久化存储、单活动会话生命周期（各会话请求与事件 DTO 均预留 `sessionId` 字段兼容 M7 多标签页扩展，且支持同一 `App` 实例反复 `Connect -> Disconnect -> Connect`）、统一非阻塞多订阅者事件总线（背压下优先丢弃高频挥发事件 `EventAudioLevel`/`EventIdentityMiningProgress`，保护状态/聊天/断线等关键事件不丢失）与默认 20Hz（50ms，可配）音频电平节流。
     - **7 大可绑定服务域**（所有导出方法严格遵循 `Method(ctx context.Context, req ReqDTO) (RespDTO, error)`，零内部类型/锁/channel/`time.Duration` 泄露，全部采用 `camelCase` JSON 标签，敏感书签密码/Token 默认布尔脱敏、身份永不泄露私钥，由 `TestMyGoBindingContractAndZeroInternalTypeLeak` 反射单测永久守护）：
       - `ConnectionService`：`Connect`、`Disconnect`、`GetState`、`GetServerInfo`、`GetStats`（融合本地实时 `transport`+`voice RX` 与 TTL 防刷屏的远端 `ConnectionInfo`）、`UpdateProfile`、`SetAway`、`RequestTalkPower`、`GetSettings`、`UpdateSettings`、`SetSetting`、`ResetSettings`。
       - `ChannelService`：`GetTree`（有序快照 + 单调 `Revision`）、`GetChannel`、`GetClient`、`Join`、`Subscribe`、`Unsubscribe`。
       - `ChatService`：`SendServerMessage`、`SendChannelMessage`、`SendPrivateMessage`、`PokeClient`。
       - `VoiceService`：`GetStatus`、`Start`、`Stop`、`SetInputMuted`、`SetOutputMuted`、`SetCaptureMode`、`SetVAD`、`SetNoiseSuppression`、`SetInputGain`、`SetSpeechDSP`、`SetPTT`、`SetMasterVolume`、`SetUserVolume`、`DeleteUserVolume`、`SetWhisperTarget`、`SetWhisperActive`、`ClearWhisper`。
       - `IdentityService`：`List`、`Get`、`GetDefault`、`Create`、`Update`、`SetDefault`、`Delete`、`ImportINI`、`ExportINI`、`ImproveSecurityLevel`（异步推送 `IdentityMiningProgressEvent`）。
       - `BookmarkService`：`List`、`Get`、`Create`、`Update`、`Delete`、`SaveCurrentSession`。
       - `AudioDeviceService`：`ListDevices`、`SetInputDevice`、`SetOutputDevice`（离线可用、在线热切换并持久化）。
     - **25 类强类型具体事件载荷 + 稳定事件名常量**（`ts3:connection:*`、`ts3:server:*`、`ts3:channel:*`、`ts3:client:*`、`ts3:chat:*`、`ts3:voice:*`、`ts3:identity:*`），含就绪全量快照 `EventChannelTreeSnapshot` + 递增 `Revision` 增量事件，后期 M6 可 1:1 桥接为 `mygo.NewEvent[T](name)`。
     - **统一错误契约 `*service.Error`**：稳定机器可读错误码（`INVALID_ARGUMENT`、`NOT_FOUND`、`ALREADY_EXISTS`、`NOT_CONNECTED`、`ALREADY_CONNECTED`、`SESSION_MISMATCH`、`TS3_PERMISSION_DENIED`、`TS3_FLOODING`、`TS3_INVALID_PASSWORD`、`TS3_ERROR`、`AUDIO_UNAVAILABLE`、`CANCELED`、`TIMEOUT`、`INTERNAL`），解析 `524` `retry in <ms>` 填充 `RetryAfterMs`，`Error()` 输出 `[CODE] ...` 兼容 `mygo` `CallError.message`。
  2. **底层统计与稳定性加固（`protocol/` + `transport/` + `voice/` + `client/`）**：
     - `transport/`：新增 60s 零分配滑动窗口 1s/1m 上下行码率（Speech/Control/Keepalive/Total）、滚动 `PingDeviation` 标准差（同步上报 `setconnectioninfo`）、过期未回 Ping 清理防 map 泄露、Control ARQ 重传计数与 `ConnectedAt`。
     - `client/`：新增异步通知等待器（`FetchClientConnectionInfo`/`FetchServerConnectionInfo`/`FetchChannelDescription`/`FetchClientVariables`/`FetchServerVariables`）；自动重连成功后彻底重建 `Book`/`Voice` 并补同步断线前的本地闭麦/静音状态；合并防抖硬件上报并内置有界 `524` 退避重试。
     - `voice/`：将设备失效异步恢复 goroutine 纳入 `e.wg` 追踪并按设备类型防重入，`Stop()`/`Close()` 零残留。
  3. **`cmd/ts3cli` 全面迁移重构与补全**：
     - 所有生产源码仅依赖 `ts3client/service`（+ 标准库），由 `TestCLIConsumesOnlyServicePackage` AST 静态单测守卫零底层包耦合；
     - 100% 保留 M2~M4 全部离线子命令、连接 flags 与在线 `/` 交互命令（含 RNNoise、TX 增益、AGC、Auto/Manual VAD、PTT、Whisper、实时 `\r` 电平表）；
     - 新增 `/stats`（别名 `/net`）支持 `self` / `server` / `client <id|name>` 实时查看 Ping、抖动、丢包率、1s/1m 上下行带宽与语音 RX 管线统计，并在 `/info server`、`/info client` 中展示关键连接统计。
- **Milestone 5 验收结果（已达成）**
  1. 全量 18 个包离线测试通过（`CGO_ENABLED=0`，`go vet ./...` / `go build ./...` / `go test -count=1 ./...`）：覆盖 `service/` 反射绑定与零内部类型泄露守卫、统一错误码映射、7 大服务全分支、事件总线多订阅者背压挥发丢弃与 20Hz 音频电平节流、断线自动重连 `Book`/`Voice`/静音状态重建、高并发频道切换（含 1ch/2ch 与加密切换）+ 语音启停 + 设备失效恢复压测与 goroutine 泄露检测，以及 `cmd/ts3cli` 全套离线/在线命令（含 `/stats`）回归。
  2. 跨平台零 CGO 交叉编译全部通过：`windows/amd64`、`linux/amd64`、`darwin/arm64` 均在 `CGO_ENABLED=0` 下 `go build ./...` 通过。
  3. 真实 TS3 `3.13.7` 服务器自动化联调通过（均在隔离 `TempDir` 运行、脱敏日志、无目录污染）：
     - `go test -tags=live -count=1 -v ./service -run TestLiveM5ServiceFullWorkflow`：验证持久化身份/书签登录、`Ready`+`ChannelTreeSnapshot` 事件、文本聊天/戳一戳、进入加密频道 `"饥"` 发送真实 48kHz 加密 OpusVoice + EOS、获取实时 Ping/带宽与服务端 `notifyconnectioninfo` 丢包统计，以及断开并重连后状态完整重建。
     - `go test -tags=live -count=1 -v ./cmd/ts3cli -run TestLiveM3PersistentIdentityAndBookmark`：验证纯 `service/` 版 CLI 书签连接、`/stats` 执行与 `.ini` 跨目录导出/导入持久化身份复用。
  4. `service/` 对外契约现已稳定冻结，零 UI 框架依赖，可直接进入 M6 `egoist/mygo` 桌面 GUI 集成。

---

### Milestone 6：基于 `egoist/mygo` 的纯 Go 跨端原生界面（`internal/gui/` + `cmd/ts3gui/` + `cmd/ts3android/`）— ✅ 已完成（`v0.2.0`）

**目标**：以极薄表现层接入 [`github.com/egoist/mygo`](https://github.com/egoist/mygo)（详见 [`docs/M6_GUI_DESIGN.md`](M6_GUI_DESIGN.md)），构建 100% 纯 Go、零 CGO、零 WebView 的现代轻量桌面 TeamSpeak 3 客户端。

- **已完成交付（`45b9ac1`）**
  1. **纯 Go `mygo` Native UI 架构与状态中心（`internal/gui/{store,theme}/`）**：
     - 采用 `github.com/egoist/mygo v0.11.1` 原生 GPU 绘制，进程内直接强类型调用 `service.App.*`，零 IPC 序列化与前端构建链；
     - 实现 `AppStore`、`EventBridge`（16ms 批量合并频道/成员增量事件 + 独立 20Hz `AudioLevelSignal` 局部重绘）、`gui_prefs.json` 界面偏好持久化，以及深/浅色语义 Token、嵌入式 SVG 图标与去技术化中文文案表。
  2. **完整 5 大视图与核心交互组件（`internal/gui/{views,components}/`）**：
     - 覆盖未连接欢迎页/已连接三栏工作区（`workspace_view`）、书签页（`bookmarks_view`）、身份与安全等级提升页（`identities_view`）、音频与试麦设置页（`audio_view`）、通用设置页（`settings_view`）；
     - 配套自绘无边框标题栏、左侧导航栏、虚拟化频道树、多标签聊天与频道动态分离舞台、三态上下文详情栏（成员独立音量 0%~400% / 频道 / 服务器）、底部语音底座、GPU 实时试麦电平条、网络延迟气泡、`Ctrl+K` 快捷命令面板及各类业务弹窗。
  3. **原生桌面集成与本地提示音（`internal/gui/{desktop,sounds}/` + `service/`）**：
     - 系统托盘、`mygo.GlobalShortcut` 切换型热键与 `HoldKeyMonitor` 按住说话和密语。Windows 使用虚拟键，macOS 通过 Quartz 读取已授权键位，Linux 使用 X11 键鼠或 Wayland 系统授权快捷键。无授权时仅处理当前窗口支持的按键。
     - 在 `service/` 增量扩展 `AudioDeviceService.StartMicTest`/`StopMicTest`（`service/mic_tester.go` 离线试麦与可选耳返）、`AudioDeviceService.PlaySound`（`service/sound_player.go` 本地 WAV 提示音播放，提前落地 M7 Sound Pack 基础能力）与 `ConfigDir` 字段；
     - 同步修复 `transport/` Ping 丢包统计与握手细节（`ping_loss_test.go`）及 `voice/pipeline/` Jitter Buffer 丢包恢复（`jitter_loss_test.go`）。
  4. **契约门禁与自动化测试**：
     - `cmd/ts3gui/contract_test.go`：AST 静态导入守卫（仅允许依赖 `ts3client/service`）、AST 文案扫描守卫（禁止内部技术黑话泄露至 UI 控件）及基于 `ui.NewTester` 的无 GPU 全页面渲染测试；
     - 配套 `components/stability_test.go`、`store/store_test.go`、`desktop/holdkey_test.go`、`sounds/sounds_test.go`、`service/mic_tester_test.go`、`service/sound_player_test.go`。
- **M6 验收与后续跟进**
  - `*.wav` 提示音资产与 `.gitignore` 例外规则（`!internal/gui/sounds/assets/*.wav`）已入库并随仓库构建验证通过（`TASK-002` 已闭环）。
  - Windows、Linux、macOS 与 Android 四端均已实机测试通过并随 `v0.2.0` 发布（详见 [`docs/ISSUE_TRACKER.md`](ISSUE_TRACKER.md)）。
  - 后续工程化演进（macOS Developer ID 签名与公证 `TASK-003`、跨平台 `latest.json` 自更新 `TASK-004`、Android Release Keystore 正式签名与保活指南 `TASK-011`、`mygo v1.0` 迁移 `TASK-006`、macOS CI 稳定性观察 `TASK-001`）统一在 [`docs/ISSUE_TRACKER.md`](ISSUE_TRACKER.md) 跟踪。

---

### Milestone 7（远期扩展，按需迭代）

以下部分能力已逐步落地，其余待按需迭代（最新状态以 [`ISSUE_TRACKER.md`](ISSUE_TRACKER.md) 为准）：
- **文件与图标传输（TCP FileTransfer，默认端口 30033）**：用户头像、自定义图标及有界 LRU 磁盘图片缓存（`FEAT-010`/`011`/`023`）已合入；通用频道文件浏览器（`FEAT-012`）保持搁置待评估。
- **服务器管理与权限系统**：成员管控、频道增删改排序、成员分组分配、权限密钥增删改查兑换、服务器信息与封禁列表、客户端数据库与离线消息、投诉/临时密码/`logview`/`bandelall`/`SendChatClosed`（`FEAT-026`，待实服验证）已合入；完整服务器/频道组与权限矩阵编辑 UI（`FEAT-024`）为下一阶段重点。
- **多服务器并发会话**：多标签连接与切换已落地，并发多 `client.Client` 会话与统一语音焦点仲裁（`FEAT-025`）仍为搁置状态。
- **安全与高级音频 DSP / 音效包**：纯 Go RNNoise 降噪（M4）、桌面双滤波 PBFDAF 软件 AEC（`FEAT-020`）、`PassphraseProtector` 本地凭据加密与迁移 API（`FEAT-027`，待接入 GUI 主密码入口）已合入；外部自定义音效包（`FEAT-028`）保持搁置。
- **历史协议兼容**：旧版 TS3 `< 3.1` 握手实测验证与旧编解码提示（`TASK-013`）保持搁置。

---

## 5. 关键技术风险与应对策略

| 风险项 | 影响 | 应对措施 |
|---|---|---|
| 零 CGO 下 Opus 编解码对 SILK/Hybrid 模式支持不全或延迟过高 | 无法正常听见或发送官方 TS3 `OpusVoice` 语音 | **已收敛（M4）**：锁定纯 Go `github.com/thesyncim/gopus v0.2.11`，实测 SILK/Hybrid/CELT、In-Band FEC、PLC 及真实 TS3 `3.13.7` 加密语音互通正常 |
| 零 CGO 下跨平台音频采集权限、设备热插拔与 GC 爆音 | 麦克风无声、切设备崩溃或通话卡顿 | Windows 使用 WASAPI 自动转换与原生格式回退。macOS Audio Queue 与 Linux libpulse 共享 SPSC 缓冲和设备恢复处理。中止、替换或结束后返回的旧请求会释放迟到的设备流。蓝牙切换及实际延迟待真机验证。 |
| UDP 乱序、丢包与 16-bit `PacketId`/`VId` 回绕 | 长时间通话或高负载命令断流、解密失败 | 为 `Command`/`CommandLow`/`Voice`/`VoiceWhisper` 编写 `0xFFFE -> 0x0002` 回绕边界单测与丢包乱序模糊测试 |
| 服务端版本演进导致 `Messages.toml` 未收录的新字段/新消息 | 解析崩溃或断连 | `protocol/` 解析器默认宽容忽略未知字段与未知消息并输出 Debug 日志，绝不中断主循环 |
| `mygo` 自身处于快速迭代期 | GUI 适配与升级成本 | 当前已升级至 `github.com/egoist/mygo v1.0.0-beta.16`（PR #38，`TASK-006`）Native UI，且 `cmd/ts3gui/contract_test.go` 通过 AST 门禁保证核心 `service/` 与 `mygo` 零耦合 |

---

## 6. 开发环境与仓库约定

- **Go 工具链版本**：
  - 模块名：`ts3client`（`go 1.27`）。
  - 本机统一使用 **`go1.27.5`**，安装路径固定为 **`D:\GO1.27\go1.27.5`**（执行命令调用 `D:\GO1.27\go1.27.5\bin\go.exe` 或将其置于 `PATH` 最前）。
  - Windows PowerShell 注意事项：本地全局若存在旧版 Go 或 `GO111MODULE=off`，执行构建与测试时应显式指定工具链与模块模式：
    ```powershell
    $env:GOROOT='D:\GO1.27\go1.27.5'
    $env:PATH="D:\GO1.27\go1.27.5\bin;$env:PATH"
    $env:GO111MODULE='on'
    $env:CGO_ENABLED='0'
    go version
    go vet ./...
    go build ./...
    go test -count=1 ./...
    # 真机联调（自动读取 gitignored 的 .env.local，不打印真实地址）
    go test -tags=live -count=1 -v ./transport
    ```
  - **已知本机环境提示**：本机 Windows 下启用 `CGO_ENABLED=1`（包括 `go test -race ./...`）当前会因本地 MinGW/CGO 运行时 DLL 与 Go `1.27.5` 不匹配报 `0xc0000139`（`STATUS_ENTRYPOINT_NOT_FOUND`）；不影响项目默认 `CGO_ENABLED=0` 的所有构建与测试，`-race` 竞态检查可在修复本地 CGO 工具链或 Linux/CI 环境中执行。
- **真机联调测试环境与防泄露约定（重要）**：
  - 项目配备自建真实 TS3 服务器用于各里程碑联调验证（默认端口 `9987`），但**服务器地址、端口、密码与测试身份属于私有信息，严禁写入任何 Git 追踪的文件**（包括源码、测试代码、文档、Commit Message 或对外日志）。
  - 真实联调参数仅存放在项目根目录的 **`.env.local`**（已被 `.gitignore` 忽略），字段结构参照公开模板 [`.env.example`](../.env.example)：
    - `TS3_TEST_ADDR`：真实测试服务器 `host:port`
    - `TS3_TEST_PASSWORD`：可选服务器密码
    - `TS3_TEST_CHANNEL`：可选默认测试频道
    - `TS3_TEST_CHANNEL_PASSWORD`：可选测试频道进入密码（如频道启用了密码）
    - `TS3_TEST_NICK`：可选测试昵称
  - 测试分层规范：默认 `go test ./...` 仅运行离线单测与本地 Mock 测试；需要真机联调时，通过手动读取 `.env.local` 环境变量或显式启用 `//go:build live` 标签执行，日志输出若需分享或归档应先对服务器域名/IP 脱敏。
- **Git 仓库管理**：
  - `.gitignore` 忽略所有可执行构建产物（如 `ts3login.exe`、`*.exe`）、IDE 目录（`.idea/`、`.vscode/`）、测试覆盖率文件以及本地私有配置（`.env`、`.env.*`、但保留模板 `.env.example`；以及 `*.ini`、`data/`、`local_data/` 等本地身份与持久化数据）。
  - `tsdeclarations/` 本身为独立的 Git 克隆仓库，已在 `.gitignore` 中排除以避免嵌套仓库冲突；需要同步最新协议声明时在 `tsdeclarations/` 内 `git pull` 后重新执行 `go generate ./...`（生成的 `*_gen.go` 纳入主仓库版本控制）。
