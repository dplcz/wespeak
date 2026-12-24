<div align="center">

# WeSpeak

**100% 纯 Go 核心 · 桌面端零 CGO · 零 WebView 的现代 TeamSpeak 3 客户端**

完整实现 TS3 3.x 加密 UDP 协议栈、纯 Go Opus/RNNoise 实时语音引擎、手机蓝牙音频接收、本地持久化、交互式 CLI、原生 GPU 桌面端与 Android 客户端

<p>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/dplcz/wespeak?label=Go&logo=go&color=00ADD8" alt="Go Version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/dplcz/wespeak?label=License&color=green" alt="License"></a>
  <a href="#-平台支持矩阵"><img src="https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS%20%7C%20Android-lightgrey" alt="Platform"></a>
  <a href="#-核心特性"><img src="https://img.shields.io/badge/Protocol-TS3%203.x%20UDP%20%2B%20Opus-007EC6" alt="Protocol"></a>
  <a href="#-开发与测试"><img src="https://img.shields.io/badge/Desktop%20CGO-0%20(Pure%20Go)-fe7d37" alt="Pure Go"></a>
</p>

[核心特性](#-核心特性) · [性能对比](#-性能与内存对比) · [架构设计](#-架构设计) · [开发进度](#-开发进度与路线图) · [快速开始](#-快速开始) · [配置目录](#-配置与数据目录) · [CLI 指南](#-cli-使用指南) · [开发与测试](#-开发与测试)

</div>

---

## ✨ 项目简介

**WeSpeak** 是一个从零构建的纯 Go 核心 TeamSpeak 3 客户端。协议栈、Opus 编解码、RNNoise 降噪和基于 [`egoist/mygo`](https://github.com/egoist/mygo) 的原生 GPU 桌面界面均支持 **`CGO_ENABLED=0`** 构建。Windows 使用 WASAPI，macOS 使用 Core Audio，Linux 通过 libpulse 连接 PulseAudio 或 PipeWire 的兼容服务；Android 端共享 `internal/gui/` 与全部纯 Go 核心层，并通过 NDK AAudio 驱动（`CGO_ENABLED=1`）及轻量 Kotlin 通话插件提供原生移动体验。

### 为什么选择 WeSpeak？

* **极简依赖，零 CGO 编译**：无需安装 C/C++ 工具链、libopus 或浏览器运行时，单二进制即可部署。
* **原生低开销桌面体验**：`ts3gui` 直接进程内强类型调用 `service/`，零 IPC 序列化、零 WebView 内存占用。
* **真机实测验证**：协议栈与语音链路均已通过真实 Linux TeamSpeak 3 (`3.13.7`) 服务端联调验证，并内置纯 Go 本地仿真服务端（`internal/ts3mock`）用于离线并发与弱网恢复压测。
* **严密的架构防腐边界**：通过反射契约测试与 AST 静态导入/文案门禁，保证核心协议、服务层与 UI 表现层彻底解耦。

---

## 🚀 核心特性

### 1. 完整 TS3 协议栈与可靠传输 (`protocol/` · `transport/` · `book/`)
* **完整加密握手**：支持 AES-128-EAX、P-256 身份与 LibTomCrypt DER 编码、Hashcash 安全等级挖矿、ECDSA 证明、TS3 3.1+ ECQV License 证书链校验与 RSA Puzzle 求解。
* **声明驱动代码生成**：通过 `cmd/tsgen` 生成 16 组枚举、196 个错误码（支持 `errors.Is`）、249 个权限常量、228 条 S2C/C2S 消息以及完整的 `book/` 内存状态树增量同步逻辑。
* **生产级传输层**：支持 QuickLZ 1.5.0 压缩、`Command`/`CommandLow` 双通道 Selective Repeat ARQ、`return_code` 异步请求-响应关联、16-bit `PacketId`/`GenId` 回绕处理、兼容 TS3 `3.13.7` 明文 `Ack`，以及 60s 滑动窗口带宽/Ping 抖动/丢包统计。
* **高可用客户端 SDK (`client/`)**：自动全频道订阅、断线指数退避重连与重连后状态树/语音/静音状态自动重建、**断线自动重连时恢复断线前所在频道及会话期间缓存的频道密码哈希**（手动断开或重启后重新连接进入默认频道；若原临时频道已删除或无权进入则平滑回退默认频道）、防抖硬件状态上报与 `524` 防洪退避重试。
* **在线权限密钥与服务器管理 (`client/` · `service/`)**：支持连接后在线兑换权限密钥（优先 `tokenuse`，遇不支持命令自动回退 `privilegekeyuse`，服务端要求密钥时会话首次自动弹窗），并覆盖高频成员管控（踢出频道/服务器、临时/永久封禁、移动成员、授予/撤销发言权）、频道增删改及移动排序（`channelmove` / `channeledit`）、自定义图标下载缓存（`/icon_<id>`）、频道指挥官与录音状态标识、服务器组/频道组分配、权限密钥生成/查看/删除（兼容 `token*` 与 `privilegekey*` 回退）、服务器设置编辑（名称/欢迎消息/公告及模式/密码/最大人数/最低安全等级，`serveredit` 后自动刷新 `servergetvariables`）及封禁记录管理；此外已合入频道/服务器高级编辑参数、客户端数据库与成员/频道检索、离线消息收发管理（待专项验收）。

### 2. 纯 Go 零 CGO 实时语音引擎与蓝牙接收 (`voice/`)
* **Opus 全频带编解码**：基于纯 Go `gopus` 封装 `OpusVoice` / `OpusMusic`，支持品质码率映射、In-Band FEC 丢包恢复、Opus PLC 隐藏与防削波软限幅。
* **神经网络降噪（RNNoise）**：集成纯 Go `rnnoise-go`（桌面默认 `medium` 档位，前置 80Hz 高通，48kHz 热路径零分配，单帧耗时约 80 µs），在语音频道持续抑制风扇/环境底噪，切入音乐频道自动旁路；已针对大音量麦克风突变修复过度下压与失真（净空缩放、温和下压上限、快速释放与单次软限幅）。Android 端默认关闭软件 RNNoise，优先依赖系统硬件 AEC/NS。
* **智能语音检测与动态控制**：
  * **Automatic VAD（默认）**：融合 RNNoise 与 `gopus` 神经语音概率 + 自适应底噪 SNR + 抗敲击确认，配合 60ms Pre-roll 前导防吃字头、淡入淡出与 500ms Hangover。
  * **Manual Volume Gate / PTT / 持续发送**：支持双阈值滞回、可调 TX 输入增益（`-24 ~ +24 dB`）、下压式温和语音限幅、可选双向慢速 AGC 与 `NP=0`/`NP=1` Whisper 密语路由。
* **低延迟接收混音与音频驱动**：支持 16-bit `VId` 回绕、自适应抖动缓冲、多路立体声混音与**每用户 UID 独立音量（0% ~ 400%）**；四个平台的音频后端共用 SPSC 环形缓冲与语音引擎的设备恢复逻辑，并已防止取消试麦或切换设备时迟到完成的旧打开请求泄露音频流，同时修正连续静音包与过期快照导致的发言标识误亮。桌面端已接入默认关闭的可选软件回声消除（AEC，待三端真机外放验收）；Android 端采用 `voice/audio/aaudio_android.go` 阻塞式 AAudio 工作线程驱动（`VOICE_COMMUNICATION` 开启硬件回声消除/降噪，支持采样率重采样、断流恢复与只听不说权限降级）。
* **手机蓝牙音频接收（A2DP Sink，`voice/btaudio/`）**：纯 Go 零 CGO 封装 Windows 10 (2004+) / Windows 11 WinRT `AudioPlaybackConnection`，独立常驻 MTA COM 工作线程，可将已配对手机媒体音频直接叠加播放到电脑默认耳机；针对 Windows 11 重连后“已连接但无声”问题，实现基于 `AudioPolicyConfig`（`SetPersistedDefaultAudioEndpoint`）的**单会话输出路由唤醒**（仅刷新蓝牙会话，不中断通话、游戏或全机音频），并检测蓝牙耳机带宽冲突。Linux 通过系统 D-Bus 连接 BlueZ 已配对手机的媒体配置，播放由桌面音频服务负责。macOS 暂不支持在应用内接收手机蓝牙音频。

### 3. 跨端共享原生 GPU 界面 (`internal/gui/` · `cmd/ts3gui/`)
* **5 大核心视图与共享架构**：界面与状态层已抽离为 `internal/gui/`，供桌面端 `cmd/ts3gui/` 与移动端 `cmd/ts3android/` 共同复用（由 `cmd/ts3gui/contract_test.go` 的 AST 契约门禁统一守护）。桌面端包含工作区（三栏频道树 + 聊天舞台 + 三态上下文详情栏）、书签管理、身份与安全等级挖矿、音频与离线试麦（含手机蓝牙音频接收卡片）、通用设置（含音频设置快捷入口、版本与手动更新卡片）。
* **流畅的交互细节**：
  * `WeSpeak` 统一品牌标题栏与自绘无边框窗口、深/浅/跟随系统语义主题切换、虚拟化频道树、聊天与频道系统动态分离、`Ctrl+K` 快捷命令面板、绿色语音加密盾牌紧贴服务器名称显示。
  * **服务器书签**支持同服保存多个频道。通过书签成功连接一次后，客户端会记住服务器 UID，重启或切换域名与 IP 时也能识别收藏。点击实心星标只移除当前书签。快速连接匹配多条时，请在「服务器书签」中选择要删除的条目。
  * **个人头像**可在语音栏点击自己的昵称，依次选择「选择头像」和「确认上传」。支持最大 8 MB 的 PNG、JPEG、GIF，居中裁剪为 128 × 128 静态图。成员详情、聊天与语音栏按需显示头像。服务器需要允许上传并开放文件传输端口，无法获取时显示名字首字。
  * **16ms 事件批合并**（`EventBridge`）+ 独立 **20Hz 音频电平信号**局部重绘，实时麦克风测试电平条支持可选耳返。
  * **多服务器保留标签页与流量统计**：切服或点击标题栏「断开当前连接」按钮时干净断开并保留标签页、历史记录与本次连接累计收发字节数（自适应 `B / KB / MB / GB / TB`）；手动重连原地复用槽位、重置流量计数并进入默认频道（断线自动重连仍恢复原频道），并通过 `ClosedSessions` 彻底杜绝关闭标签页后的异步幽灵复活。
  * **在线权限密钥、图标与管理界面**：内置权限密钥兑换/生成/列表/删除弹窗（含一键复制、`Ctrl+K` 与服务器详情入口），成员管控、成员分组分配、频道编辑/删除/拖拽移动排序、服务器设置编辑、封禁记录管理及频道指挥官/录音标识；频道树支持成员小头像、管理员拖拽移动成员（移动端长按点选）、自定义图标与常见 TS3 内建分组图标回退。
  * **BBCode 富文本安全渲染与输入增强**：聊天消息、戳一戳、频道说明及服务器欢迎语/公告支持安全解析常用 BBCode 标签与受限远程图片；上述单行输入框支持 BBCode 标签自动补全与光标定位，聊天框另支持 `↑`/`↓` 回溯最近已发消息（数量可配）。
  * **应用内手动更新（`UpdateService`）** 支持 Windows、macOS 和 Linux。客户端从 GitHub Releases 获取 `latest.json`，验证 Ed25519 签名和版本。可使用 Windows 系统代理或配置 HTTPS 加速镜像，镜像失败时自动尝试直连。下载和安装前均核对文件大小及 SHA-256，替换后若无法启动新进程会尝试恢复旧版。
  * **桌面集成**：提供系统托盘、全局快捷键（支持组合键或单键 `Enter` / `\` / `F1–F12`）、按住说话与密语、29 类无损压缩内嵌提示音（`2.06 MiB`）。Windows 支持单文件图标打包，macOS 可构建临时签名的 `.app`，Linux 可生成含启动器和图标的 `tar.gz`。

### 4. Android 原生客户端 (`cmd/ts3android/` · `internal/androidvoice/`)
* **竖屏响应式移动 UI**：基于 `egoist/mygo v0.11.1` 加速路径构建（`minSdk = 26`，主推 `arm64`）。在 Android 或紧凑竖屏视口下自动切换底部导航与移动 Sheet 面板，支持系统返回键优先级、`.ini` 身份经 `SaveCopy`（Android SAF）导出，并自动隐藏桌面专属项（PTT 热键、悄悄话、数据目录迁移与手机蓝牙接收）。
* **前台保活、音频路由与切网快重连**：通过轻量 Kotlin 插件 `wespeak_android` 注入 `RECORD_AUDIO`、`MODIFY_AUDIO_SETTINGS`、`BLUETOOTH_CONNECT` 等动态权限声明与 `WeSpeakCallService` 前台通话服务（常驻通知栏控制、`onTaskRemoved` / `QuickDisconnect` 及时下线防幽灵用户）；集成 `AudioManager` 音频焦点与通信路由（听筒/扬声器/蓝牙）及 `ConnectivityManager.NetworkCallback` 切网快重连探测。
* **诊断日志与崩溃捕获**：内置轮转文件日志（`logs/app.log` 与 `app.log.1`，单文件 2 MiB、上限 4 MiB）与 Go/Kotlin 崩溃日志保留（`256 KiB` 上限），采集 API 30+ 系统退出原因，支持在设置页一键导出合并 `.log` 报告与清空日志。

### 5. 本地存储与全功能终端 (`storage/` · `cmd/ts3cli/`)
* **零依赖 JSON 原子落盘**：桌面端默认存放于系统用户配置目录（Windows 为 `%APPDATA%\TeamSpeak\WeSpeak`）并支持设置页一键迁移；CLI 默认采用便携目录 `<exe>/data`（详见 [配置与数据目录](#-配置与数据目录)）。
* **兼容官方 TS3 生态**：支持多身份 CRUD、后台可取消安全等级提升、**官方 TS3 `.ini` 身份文件双向导入导出**、书签、每用户音量以及手机蓝牙音频接收参数持久化。
* **纯 `service/` 驱动的 CLI**：覆盖离线管理与完整在线 REPL，内置实时刷新麦克风电平表（`/voice meter`）与网络质量诊断（`/stats`）。

---

## 📊 性能与内存对比

在 Windows 64 位同机环境下，将 **WeSpeak 桌面端（`cmd/ts3gui`）** 与 **TeamSpeak 3 官方 C++ Qt 客户端（`ts3client_win64`）** 进行了四个典型使用阶段的内存占用实测对比（`WorkingSetMB` 为实际常驻物理内存，`PrivateMB` 为进程私有虚拟提交内存）：

### 1. 与官方 C++ Qt 客户端同机内存对比（Windows）

| 运行阶段 | 官方 `ts3client_win64` (`WorkingSet` / `Private`) | WeSpeak 桌面端 (`WorkingSet` / `Private`) | 物理内存 (`WorkingSet`) 对比 |
| :--- | :---: | :---: | :---: |
| **启动欢迎页** | `135.5 MB` / `131.9 MB` | **`77.2 MB`** / `123.8 MB` | **-58.3 MB (-43%)** |
| **连接待机** | `135.5 MB` / `131.9 MB` | **`94.6 MB`** / `135.3 MB` | **-40.9 MB (-30%)** |
| **实时说话** | `135.5 MB` / `131.9 MB` | **`96.3 MB`** / `135.9 MB` | **-39.2 MB (-29%)** |
| **最小化到托盘** | `135.5 MB` / `132.0 MB` | **`10.6 MB`** / `133.7 MB` | **-124.9 MB (-92%)** |

> **指标说明**：
> * **全阶段物理内存更低**：WeSpeak 在前台启动、连接待机与实时通话阶段的物理工作集均明显低于官方客户端；最小化进系统托盘后，通过归还 Go 空闲堆与修剪闲置图形/字体冷页，物理内存可回落至 **~10.6 MB**，同时保持后台实时语音收发无卡顿、点击托盘瞬时恢复窗口。
> * **Go 托管内存占比极低**：`PrivateMB` 中 WeSpeak 自身 Go 运行时提交量（`GoCommitted`）仅占约 **`20.2–22.8 MB`**，其余主要为 `mygo` 启用 D3D11 硬件加速所加载的显卡驱动池与 DirectWrite 中文字体虚拟映射。

### 2. Go 运行时与 `pprof` 内存优化实测对比

针对初版 M6 桌面端的内存与分配热点完成专项优化后，Go 堆占用与高频重绘分配显著收敛：

| 指标 | 优化前（初始 M6 基线） | 优化后（当前版本） | 变化幅度 |
| :--- | :---: | :---: | :---: |
| **欢迎页 `Sys` / `GoCommitted`** | `19.0 MB` / `14.6 MB` | **`14.6–15.1 MB`** / **`12.3–13.8 MB`** | `Sys` **-3.9 MB** |
| **连接 / 通话 / 托盘 `Sys`** | `32.8–37.1 MB` | **`24.6 MB`** | **-8.2 ~ -12.5 MB** |
| **连接 / 通话 / 托盘 `GoCommitted`** | `28.6–32.2 MB` | **`20.2–22.8 MB`** | **-8.4 ~ -12.0 MB** |
| **连接态 `inuse_space`** | `13.29 MB` | **`10.04 MB`** | **-24.5%** |
| **说话 / 托盘 `inuse_space`** | `14.16–14.67 MB` | **`10.04–10.55 MB`** | **-28% ~ -29%** |
| **全程累计 `alloc_space`（至托盘）** | `120.58 MB` | **`61.41 MB`** | **-49.1%** |
| **`mygo` `accessTree` 累计分配** | `58.48 MB` | **`18.47 MB`** | **-68.4%** |

<details>
<summary><b>🔧 核心内存优化机制</b></summary>

* **重绘门控与索引缓存**：频道树 `OutlineIndex` 按 `(TreeGen, filter)` 缓存，消除每帧重建 map/字符串的堆分配；工作区底部 4px `VoiceDock` 音量条限频至 `10 Hz` / `1.8 dB` 变化阈值（音频设置页 `MicMeter` 保持 `20 Hz` / `0.6 dB`），窗口隐藏进托盘或闭麦时自动跳过无效重绘与网络统计轮询。
* **音频与提示音缓存瘦身**：提示音解码缓存采用保留单/双声道的 48kHz `int16` 格式（单声道较 48kHz 立体声 `float32` 体积直降 **75%**），并实施 `512 KB` 字节预算 LRU 淘汰与空闲裁剪；混音器共享解码 scratch 缓冲并缩短闲置解码器回收周期；20Hz 电平转发缓存 VAD 参数，避免高频调用重型状态快照。
* **桌面端低内存 GC 与托盘冷页回收**：默认配置 `GOGC=35`、`GOMEMLIMIT=24 MiB`（若显式设置环境变量则优先生效）；隐藏进托盘 1 秒后执行 `debug.FreeOSMemory()` 与 Windows 零 CGO `SetProcessWorkingSetSize(-1, -1)` 释放空闲堆与冷工作集页；`pprof` 与内存日志通过 `//go:build prof` 标签隔离，默认发布构建零 `net/http` 调试包开销。

</details>

---

## 🏗 架构设计

WeSpeak 采用**严格的单向分层架构**。所有表现层（`ts3gui` / `ts3android` / `ts3cli`）均只允许通过 `service/` 层的纯 JSON DTO 接口与事件总线访问底层能力，由自动化契约单测持续守卫。

```text
┌──────────────────────────────────────────────────────────────────────┐
│                       Presentation Layer (表现层)                     │
│  cmd/ts3gui (桌面) · cmd/ts3android (移动) → internal/gui (共享 UI)   │
│  cmd/ts3cli (REPL CLI)  ·  internal/androidvoice (Kotlin 原生插件)    │
└───────────────────────────┬────────────┴──────────────┬──────────────┘
                            │  AST Guard: ONLY service/ │
                            ▼                           ▼
┌──────────────────────────────────────────────────────────────────────┐
│                     Service Facade Layer (service/)                  │
│   service.App · 9 Domain Services · JSON DTOs · 20Hz Event Bus       │
│   Connection · Channel · Chat · Voice · Identity · Bookmark          │
│   AudioDevice · BluetoothAudio · Update                              │
│   MicTester (离线试麦) · SoundPlayer (本地提示音) · 统一错误码映射      │
└───────────────────────────┬──────────────────────────────────────────┘
                            ▼
┌───────────────────┬───────────────────┬───────────────┬──────────────┐
│   client/ (SDK)   │    book/ (状态树)  │ voice/ (语音)  │ storage/     │
│ 连接编排 / 重连    │ 频道与成员增量同步 │ Opus/RNNoise/ │ 原子 JSON    │
│ 频道恢复 / 事件总线 │ (tsgen 自动生成)   │ WASAPI/Core/  │ 身份/书签/配置│
│                   │                   │ Pulse/AAudio/ │              │
│                   │                   │ btaudio       │              │
└─────────┬─────────┴─────────┬─────────┴───────┬───────┴──────────────┘
          └───────────────────┼─────────────────┘
                              ▼
┌──────────────────────────────────────────────────────────────────────┐
│                   Protocol & Transport Base (协议与传输底座)           │
│  protocol/ (tsgen 生成强类型消息)  ·  transport/ (UDP/握手/ARQ/统计)   │
│  internal/ (command · crypto · packet · quicklz · ts3mock 仿真测试)   │
└──────────────────────────────────────────────────────────────────────┘
```

<details>
<summary><b>📂 查看项目目录结构</b></summary>

```text
wespeak/
├── .github/
│   ├── release.yml         # GitHub Release Notes 标签分类配置
│   └── workflows/          # ci.yml（CI 检查）与 release.yml（自动签发发布）
├── assets/                 # 应用图标资源（wespeak.ico）
├── cmd/
│   ├── ts3gui/             # 桌面客户端薄入口（winres/控制台脱离/更新重启/AST 契约门禁）
│   ├── ts3android/         # Android 客户端薄入口（mygo.json/生命周期/SAF 导出/诊断日志与崩溃捕获）
│   ├── ts3cli/             # 纯 service/ 驱动的离线管理与在线交互终端（REPL）
│   ├── ts3login/           # 最小握手登录调试工具（保留用于底层协议排查）
│   └── tsgen/              # 声明式代码生成器（自动生成 protocol/ 与 book/ 代码）
├── scripts/
│   ├── build-windows.ps1   # Windows 单文件打包脚本（集成 go-winres 图标/元数据/版本注入与产物清理）
│   ├── build-macos.sh      # macOS 应用包与本地签名
│   ├── build-linux.sh      # Linux GUI、图标与桌面启动器
│   ├── build-android.sh    # Android APK 打包脚本（基于 mygo v0.11.1 与 NDK）
│   ├── test-linux-desktop.sh # CI 专用的 PipeWire 回环及窗口启动检查
│   └── release_manifest.go # Ed25519 密钥生成与 Release latest.json / latest.json.sig 签名工具
├── service/                # 零 UI 依赖服务门面层（App + 9 大业务服务 + DTO + 试麦/提示音/更新/蓝牙 + 契约测试）
├── client/                 # 高层客户端 SDK（连接编排、自动重连与频道密码恢复、语音联动、强类型事件总线）
├── book/                   # 内存状态树模型与增量同步（自动生成 + 树形查询）
├── voice/                  # 纯 Go 实时语音引擎（protocol / codec / pipeline / audio[含 AAudio] / btaudio）
├── storage/                # 纯 Go JSON 原子持久化（身份/.ini 互导/书签/设置/蓝牙音频配置/加密扩展点）
├── protocol/               # 强类型 TS3 协议定义（枚举/错误码/权限/消息编解码）
├── transport/              # UDP 传输层（握手状态机、ARQ、加解密、压缩、带宽与丢包统计）
├── internal/
│   ├── gui/                # 桌面与 Android 共享 UI 层（components / views / store / theme / sounds / desktop）
│   ├── androidvoice/       # Android 原生 Kotlin 插件（前台服务/权限/音频焦点与路由/网络监听/原生诊断）
│   ├── command/            # TS3 命令行转义与编解码
│   ├── crypto/             # AES-128-EAX / P-256 / Hashcash / ECQV / RSA Puzzle
│   ├── packet/             # UDP 包头、标志位与分片切分
│   ├── quicklz/            # QuickLZ 1.5.0 Level 1 纯 Go 实现
│   └── ts3mock/            # 纯 Go 本地 TS3 仿真服务端与可控虚拟音频后端
├── docs/                   # DEVELOPMENT_PLAN.md / M6_GUI_DESIGN.md / ANDROID_INTEGRATION_PLAN.md / ISSUE_TRACKER.md
├── bt_test/                # Windows 蓝牙 A2DP Sink (WinRT / Core Audio) 独立实验验证子模块
├── opus_bench/             # 纯 Go Opus 性能与互操作基准测试子模块
├── wca_test/               # Windows WASAPI (go-wca) 实验验证子模块
└── LICENSE                 # MIT 开源协议
```

</details>

---

## 📍 开发进度与路线图

项目严格按照 [`docs/DEVELOPMENT_PLAN.md`](docs/DEVELOPMENT_PLAN.md) 与 [`docs/ANDROID_INTEGRATION_PLAN.md`](docs/ANDROID_INTEGRATION_PLAN.md) 分阶段推进，协作问题与需求清单见 [`docs/ISSUE_TRACKER.md`](docs/ISSUE_TRACKER.md)。截至当前正式版 **`v0.2.1`**（`2026-12-23`），**Windows、Linux、macOS 与 Android 四端均已纳入自动发布流水线**（`main` 分支后续已合入 PR #24–#28，待随下一版本发布）。

| 阶段 | 里程碑目标 | 状态 | 交付摘要 |
| :---: | :--- | :---: | :--- |
| **M0 ~ M1** | 握手基线、代码生成与传输层 | ✅ 已完成 | 完整 TS3 加密握手、`cmd/tsgen`、`protocol/`、`transport/`（双通道 ARQ、回绕、`return_code`、TS3 `3.13.7` 真机验证）。 |
| **M2** | Book 状态树、高层 SDK 与 CLI | ✅ 已完成 | `book/` 增量状态同步、`client/` 完整生命周期与指数退避重连、`cmd/ts3cli` 在线交互终端。 |
| **M3** | 本地持久化与身份/书签管理 | ✅ 已完成 | `storage/` 原子落盘、多身份与异步安全等级挖矿、官方 `.ini` 双向互导、书签与用户配置。 |
| **M4** | 纯 Go 零 CGO 实时语音子系统 | ✅ 已完成 | `gopus` 全频带 Opus、自适应 Jitter、多路混音、纯 Go RNNoise 降噪、Automatic/Manual VAD、Windows WASAPI。 |
| **M5** | 服务门面层、统计与稳定性加固 | ✅ 已完成 | `service/` 门面、DTO 契约测试与 20Hz 事件总线、连接统计与权限优雅降级、`ts3cli` 全面迁移、`ts3mock` 并发压测。 |
| **M6** | `mygo` 跨端原生界面与 `v0.2.x` 四端发布 | ✅ 已完成（`v0.2.1`） | `v0.1.x` 交付 5 大视图、29 类内嵌提示音、内存专项优化（PR #1）、Ed25519 更新器（PR #3）、标签页流量统计/手动断开/防幽灵复活（PR #5）、重连频道恢复（PR #7）与 Windows 蓝牙接收（PR #8）。`v0.2.0-rc.1` 合入 RNNoise 大音量防失真修复（PR #10）、macOS/Linux 原生音频/PTT/BlueZ 与设备打开竞态修复（PR #11）。`v0.2.0-rc.2` 合入收藏金色星标、设置页音频入口及 **Android Phase A1–A3 与诊断日志**（PR #12）。`v0.2.0` 合入 PulseAudio 诊断与 Android `desktop` 依赖隔离（PR #13）、在线权限密钥兑换（PR #14）、第一批成员管控/频道增删改与书签星标重启持久化修复（PR #15）。`v0.2.1` 合入分组/密钥/服务器设置/封禁管理（PR #16）、macOS/Linux 更新器/提示音压缩/音频边界/身份二维码/Android 发布签名（PR #17）、同服多书签防误删与头像上传显示（PR #18）、指挥官与录音标识/高级编辑/成员检索/离线消息（PR #20）、桌面可选 AEC（PR #21）、频道树头像/拖拽/自定义图标/频道排序（PR #22）与 BBCode 安全渲染（PR #23）；后续 `main` 已合入 CI 优化（PR #24）、静默发言标识与全局快捷键单键修复（PR #25）、BBCode 自动补全与输入历史回溯（PR #26）、播放环整帧写入与 AEC 对齐恢复（PR #27）及双滤波 PBFDAF+RES/NLP 回声消除重构（PR #28）。 |
| **M7** | 高级扩展能力 | 🟡 分项推进 | **已完成**：头像显示与上传（`FEAT-010`）、自定义/内建图标（`FEAT-011`）、频道移动排序（`FEAT-013`）、BBCode 安全渲染（`FEAT-014`）、频道指挥官与录音标识（`FEAT-016`）、高级编辑参数（`FEAT-017`）、成员与频道检索（`FEAT-018`）、离线消息（`FEAT-019`）、桌面可选软件 AEC（`FEAT-020`）、BBCode 自动补全与输入历史（`FEAT-021`）。**待评估/未完成/搁置**：服务器欢迎弹窗与横幅（`FEAT-015`）、通用文件传输（`FEAT-012`）、多会话并发语音焦点切换/外部音效包/旧版协议兼容（`FEAT-005`）。 |

### 🖥 平台支持矩阵

| 能力模块 | Windows (`amd64`) | Linux (`amd64`) | macOS (`arm64`) | Android (`arm64`) | 说明 |
| :--- | :---: | :---: | :---: | :---: | :--- |
| **协议栈 / 状态树 / 存储** | ✅ 完整支持 | ✅ 完整支持 | ✅ 完整支持 | ✅ 完整支持 | 纯 Go 核心，三桌面端 `CGO_ENABLED=0` 交叉编译通过 |
| **交互式终端 (`cmd/ts3cli`)** | ✅ 完整支持 | ✅ 完整支持 | ✅ 完整支持 | — | 桌面三端随 Release 发布 |
| **实时音频采集与播放 (`voice/audio`)** | ✅ WASAPI | ✅ PulseAudio / PipeWire | ✅ Core Audio | ✅ AAudio | 四端均已实机测试通过；Android 启用硬件 AEC/NS 并默认关闭软件 RNNoise |
| **手机蓝牙音频接收 (`voice/btaudio`)** | ✅ WinRT A2DP Sink | 🟡 依赖 BlueZ 和系统接收端 | 暂不支持 | 不适用 | Linux 由私有 D-Bus 模拟验证，真实媒体播放待补充；无声路由唤醒仅适用于 Windows |
| **原生客户端界面** | ✅ Windows 单文件 | ✅ GTK 3 (`tar.gz`) | ✅ `.app`（临时签名） | ✅ APK（debug 签名） | 四端均由 Release 流水线自动构建并实机验证；正式签名与公证见 `TASK-003` / `TASK-011` |
| **全局按住热键 PTT (`HoldKeyMonitor`)** | ✅ 键盘和鼠标侧键 | ✅ X11 / 🟡 Wayland 授权快捷键 | ✅ Quartz | 不适用 | 同时用于密语；Wayland 鼠标侧键仅窗口内可用；Android 端已移除 PTT 热键 |
| **后台保活与诊断日志** | 系统托盘 | 系统托盘 | 系统托盘 | ✅ 前台服务 + `.log` 导出 | Android 含 `WeSpeakCallService` 通知栏、`QuickDisconnect`、轮转/崩溃日志与退出原因采集 |

### 📌 当前待验收与待办事项

以下摘录自 [`docs/ISSUE_TRACKER.md`](docs/ISSUE_TRACKER.md) 与 [`docs/ANDROID_INTEGRATION_PLAN.md`](docs/ANDROID_INTEGRATION_PLAN.md)：

* **近期已验收（`已完成`）**：
  * **成员管控与频道基础管理 (`FEAT-007` / `FEAT-008`)**：已合入 `main`（PR #15），2026-12-22 验收通过。
  * **分组、密钥与服务器设置管理 (`FEAT-009`)**：已合入 `main`（PR #16），2026-12-22 验收通过。
  * **书签持久化与多书签防误删、权限密钥与头像 (`BUG-004` / `BUG-005` / `FEAT-001` / `FEAT-010`)**：已合入 `main`（PR #14 / #15 / #18），2026-12-23 验收通过。
  * **身份二维码导入、提示音压缩与音频边界 (`FEAT-006` / `TASK-007` / `TASK-009`)**：已合入 `main`（PR #17），29 个 WAV 无损压缩（3.96 MiB → 2.06 MiB）并按需解压缓存，2026-12-23 验收通过。
  * **频道树头像、成员拖拽、图标与频道排序 (`UI-003` / `UI-004` / `FEAT-011` / `FEAT-013`)**：已合入 `main`（PR #22），2026-12-23 实机测试通过。
  * **BBCode 富文本安全渲染 (`FEAT-014`)**：已合入 `main`（PR #23）并随 `v0.2.1` 发布，2026-12-23 实机测试通过。
  * **频道指挥官与录音标识 (`FEAT-016`)**：已合入 `main`（PR #20）并随 `v0.2.1` 发布，2026-12-24 测试通过。
  * **静默发言标识误亮与全局快捷键/单键绑定修复 (`BUG-006` / `BUG-007` / `BUG-008`)**：已合入 `main`（PR #25），2026-12-24 测试通过。
  * **BBCode 自动补全与聊天输入历史回溯 (`FEAT-021`)**：已合入 `main`（PR #26），2026-12-24 测试通过。
  * **频道/服务器高级编辑、成员与频道检索、离线消息 (`FEAT-017` / `FEAT-018` / `FEAT-019`)**：已合入 `main`（PR #20）并随 `v0.2.1` 发布，2026-12-24 实机验证确认通过（横幅/按钮的前端展示见 `FEAT-015`）。
  * **桌面端可选软件回声消除 (`FEAT-020`)**：默认关闭；经 PR #27（播放环整帧写入与对齐恢复）与 PR #28（双滤波 PBFDAF+RES/NLP 重构及 Windows WASAPI `WriteAll` 保护）修复后，CI 7/7 通过，2026-12-24 实机验证确认通过。
* **待回归验证（`待测试`）**：
  * **macOS CI (`TASK-001`)**：BlackHole 回环与应用启动 3 秒检查已设为必过项（PR #17）。PR #24 起默认运行器调整为 `macos-latest`（手动运行 CI 仍可切换 `macos-15`），并跳过仅文档变更的 CI 触发；待持续观察主分支稳定性。
  * **桌面应用内更新 (`TASK-004`)**：支持 Windows、macOS 和 Linux（PR #17），`v0.2.1` 发布清单已覆盖四端，待通过正式发布包验证下载、安装、重启与配置保留。
  * **Android 发布签名与后台通话 (`TASK-011`)**：已接入 APK 重签名、证书指纹校验和四端发布清单（PR #17）；`v0.2.1` 仍为调试签名，待维护者配置正式密钥并完成多机型后台通话验收。
* **近期计划（`未完成`）**：
  * **服务器欢迎弹窗与横幅 (`FEAT-015`)**：按 `virtualserver_hostmessage_mode` 触发 `modal`/`modalquit` 并透出展示 `HostBanner`/`HostButton`。
  * **macOS 发布签名 (`TASK-003`)**：接入 Developer ID 签名与 Apple 公证。
  * **`mygo v1.0` 大版本迁移 (`TASK-006`)**：与 Android 加速路径解耦，独立分支迁移至 Retained 树 + `ui.Signal` 并升级 Linux 构建至 GTK 4 + Vulkan。
* **远期规划（`已搁置`）**：M7 其余扩展能力（`FEAT-005`）、频道文件浏览器与通用文件传输（`FEAT-012`，需人工评估后再开发）与 Android 条件编译剥离 `rnnoise-go/model` 权重（`TASK-010`）。

---

## ⚡ 快速开始

### 直接下载预编译版本
* 在本仓库 **Releases** 页面下载 Windows 单文件 `WeSpeak-<version>-windows-amd64.exe`、macOS 临时签名包 `WeSpeak-<version>-macos-arm64.zip`、Linux 包 `WeSpeak-<version>-linux-amd64.tar.gz`、Android 包 `WeSpeak-<version>-android-arm64.apk` 或三平台 `ts3cli` 归档包。发布附件包括 `SHA256SUMS.txt`、四端发布清单 `latest.json` 和 Ed25519 签名 `latest.json.sig`。
* 在「设置」中手动检查更新。Windows amd64 替换单个程序，Linux amd64 仅替换名为 `WeSpeak` 的可执行文件，保留桌面快捷方式和图标。macOS arm64 校验代码签名后整体替换 `.app`，请将配置目录放在应用包外。程序或应用包的上级目录需可写，文件系统需支持替换操作。无法原地更新时请从 Releases 手动安装。
* 自 `v0.2.1` 起发布清单 `latest.json` 已覆盖四端（`v0.2.0` 的清单只有 Windows 版本，旧版 macOS 和 Linux 用户需先手动安装 `v0.2.1` 或更高版本后方可使用应用内更新）。
* macOS 临时签名包首次打开若遇拦截提示，请执行：`xattr -cr /Applications/WeSpeak.app`。
* Android 从发布页手动安装 APK，签名类型见发布说明。CI 提供的 APK 为调试签名。切换证书前请备份身份和配置，卸载旧版会清除本机应用数据。另见[正式签名配置](docs/ANDROID_INTEGRATION_PLAN.md#正式-apk-签名配置)与[后台通话设置](docs/ANDROID_BACKGROUND_CALLS.md)。

### 用 Android 手机扫码导入桌面身份

**身份二维码包含私钥，拿到截图的人也能使用你的身份。** 请先关闭屏幕共享，避免旁人看到二维码。自动隐藏无法让截图失效。

1. 在桌面端进入「身份」，选择已保存的身份，点击「身份二维码」并「确认展示」。二维码将在 60 秒后或窗口失焦时隐藏，也可随时手动隐藏。
2. 在 Android 端进入「身份」→「扫码导入身份」，按提示允许使用相机，用应用内的扫码页对准电脑屏幕。扫码在本机完成。
3. 对照两端的身份名称和 UID，确认无误后点击「确认导入」。取消或预览超时不会保存身份，重复导入相同 UID 会被阻止。

二维码沿用 TS3 的 `.ini` 身份格式。若身份内容超过 768 字节，或设备无法使用相机，可改用 `.ini` 文件导入。请同样妥善保管该文件。

### 环境要求（源码编译）
* **Go `1.27.4+`**（无需安装 GCC / MinGW / CMake，全程 `CGO_ENABLED=0`）

### 克隆与编译

```bash
git clone https://github.com/dplcz/wespeak.git
cd wespeak

# 编译原生桌面客户端（已内嵌 29 类提示音，开箱即用）
CGO_ENABLED=0 go build -o ts3gui ./cmd/ts3gui

# 编译交互式终端客户端
CGO_ENABLED=0 go build -o ts3cli ./cmd/ts3cli

# 编译底层握手调试工具
CGO_ENABLED=0 go build -o ts3login ./cmd/ts3login
```

### Linux 桌面、试麦与按键说话

目标架构为 `amd64` 和 `arm64`。桌面端需要 GTK 3 和图形环境，实时音频需要 `libpulse.so.0` 以及运行中的 PulseAudio 或 `pipewire-pulse`。无语音 CLI 无需启动音频服务。

```bash
# 在 Linux 上构建，默认使用本机架构。也可传入 arm64。
sh scripts/build-linux.sh amd64
./dist/linux-amd64/bin/WeSpeak
```

脚本还会生成 `dist/WeSpeak-linux-amd64.tar.gz`。如需安装到当前用户目录，把包中的 `bin/` 和 `share/` 合并到 `~/.local/`，确保桌面会话的 `PATH` 包含 `~/.local/bin`。部分桌面要求从已安装的应用启动器发起快捷键授权。

* 在「音频设置」中选麦克风和耳机，点「开始试麦」。系统输出的监听源不会作为默认麦克风或拔插后的备用输入，只有显式指定监听源完整 ID 才能采集它。
* 在 **X11** 下，全局按住说话和密语使用 `libxcb.so.1`，鼠标侧键还需要 `libxcb-xinput.so.0`。测试时切到其他窗口按住按键，再松开并确认停止发话。
* 在 **Wayland** 下，支持 [GlobalShortcuts](https://flatpak.github.io/xdg-desktop-portal/docs/doc-org.freedesktop.portal.GlobalShortcuts.html) 的桌面会请求键盘快捷键授权。系统可能改分配其他键，设置页会显示实际键位。拒绝授权、缺少该接口或绑定鼠标侧键时，使用窗口内可识别的按键。要重新申请，可清除绑定后再设置。
* 如需**接收手机音频**，先在系统中配对手机，再到「音频设置」刷新并连接。需要 BlueZ 和已提供 A2DP 接收端的系统音频服务。若连接后无声，请检查 [WirePlumber 的蓝牙配置](https://pipewire.pages.freedesktop.org/wireplumber/daemon/configuration/bluetooth.html) 与输出路由。WeSpeak 不会修改蓝牙角色、全局音频路由或断开原有的系统连接。

### macOS 本地打包与试麦

在 Mac 上从项目根目录运行以下命令。脚本默认使用本机架构，也可指定 `arm64` 或 `amd64`。生成的应用使用本地临时签名，未做公证。

```bash
sh scripts/build-macos.sh
open dist/WeSpeak.app
```

在「音频设置」中选择麦克风和扬声器，点「开始试麦」。首次打开输入设备时会请求麦克风权限。观察音量条，戴上耳机后打开「监听自己声音」检查播放。试麦无需连接服务器。

如拒绝授权，通话仍可收听。请在「系统设置 → 隐私与安全性 → 麦克风」中允许 WeSpeak 访问，再重新试麦或连接。从终端启动 CLI 时，请检查相应终端应用的权限。自行打包时，请保留 [Apple 要求的麦克风用途说明和音频输入权限](https://developer.apple.com/documentation/avfoundation/requesting-authorization-to-capture-and-save-media)。

后台按住说话与密语使用 Quartz。请在「系统设置 → 隐私与安全性 → 输入监控」里允许 WeSpeak。未授权时，仍可在窗口中使用能识别的键。字母按键按美式键盘物理位置映射。手机蓝牙接收尚未接入 macOS，支持的设备可在系统中使用 [隔空播放](https://support.apple.com/zh-cn/guide/mac-help/mchld7e543a0/mac)。

### Android 本地打包

Android 客户端（`minSdk = 26`，主推 `arm64`）基于 `egoist/mygo v0.11.1` 构建，需要 JDK 17、Android SDK 36 与 Android NDK。脚本会自动按需安装 `mygo` CLI 并以 `CGO_ENABLED=1` 编译 AAudio 驱动及 `libmygoapp.so`，同时合并 `internal/androidvoice/` Kotlin 通话插件：

```bash
# 默认构建 arm64，也可传入 arm 或 amd64；可选注入 VERSION
VERSION=v0.2.1 sh scripts/build-android.sh arm64
# 产物输出于 cmd/ts3android/dist/android/*.apk
```

* 移动端默认使用系统硬件 AEC/NS 并关闭软件 RNNoise，可在音频设置中按需调整。
* 运行诊断日志写入应用私有目录 `logs/`（`app.log` 轮转 + `crash.log` 崩溃记录），可在「设置」页一键导出合并 `.log` 报告或清空日志。

### Windows 带图标单文件打包（推荐）

在 Windows PowerShell 中运行打包脚本，将自动生成 256×256 图标、通过 `go-winres` 注入应用程序图标/清单/版本信息、向 `service.BuildVersion`/`BuildCommit` 注入版本元数据、去除调试符号并在编译后清理 `.syso` 临时文件，最终输出 `dist\WeSpeak.exe`：

```powershell
# 本地开发构建
.\scripts\build-windows.ps1

# 指定版本标签（如正式/预发布构建，同时写入 exe 资源版本与应用内更新版本号）
.\scripts\build-windows.ps1 -Arch amd64 -Version v0.2.1 -Output "dist\WeSpeak.exe"
```

> 打包产物在独立双击启动时会自动调用 `FreeConsole()` 脱离控制台窗口，同时保留命令行启动时的终端日志输出，避免未签名 `-H=windowsgui` 可执行文件触发杀毒软件误报。

使用终端客户端快速连接示例（Windows PowerShell）：

```powershell
$env:CGO_ENABLED = "0"
go build -o ts3cli.exe ./cmd/ts3cli
./ts3cli.exe -addr <your-ts3-host>:9987 -nick WeSpeakUser
```

---

## 📁 配置与数据目录

WeSpeak 的桌面端、Android 端与终端客户端均采用零依赖本地 JSON 原子落盘，但默认目录策略略有不同：

### 1. 桌面端与 Android 客户端 (`cmd/ts3gui` · `cmd/ts3android`)
* **默认目录**：系统用户配置目录下的 `TeamSpeak/WeSpeak`
  * **Windows**：`%APPDATA%\TeamSpeak\WeSpeak`
  * **macOS**：`~/Library/Application Support/TeamSpeak/WeSpeak`
  * **Linux**：`~/.config/TeamSpeak/WeSpeak`
  * **Android**：应用私有 `filesDir/TeamSpeak/WeSpeak`（MyGo 宿主自动注入 `XDG_CONFIG_HOME`；诊断日志位于其下 `logs/` 子目录，移动端隐藏配置目录迁移按钮）
* **目录解析优先级（由高到低）**：
  1. 启动参数：`-config-dir <目录路径>`（如 `./WeSpeak.exe -config-dir D:\WeSpeakData`）
  2. 环境变量：`TS3CLIENT_CONFIG_DIR`
  3. 默认目录中的引导文件 `launcher.json`（在「设置」页更改配置目录时自动写入，后续双击启动自动生效）
  4. 默认系统用户配置目录（如 `%APPDATA%\TeamSpeak\WeSpeak`）
* **目录内容与迁移**：数据目录包含 `identities.json`（身份与密钥）、`bookmarks.json`（服务器书签）、`settings.json`（音频/语音/热键/手机蓝牙音频接收设置）与 `gui_prefs.json`（界面偏好与可选更新加速地址）。在设置页切换自定义目录或恢复默认目录时，应用会自动将缺失的配置文件复制到新目录（不覆盖目标目录已有文件），并提示一键重启生效。

### 2. 终端客户端 (`cmd/ts3cli`) 与底层 `storage/`
* **默认目录**：便携路径 `<可执行文件所在目录>/data`（若所在目录只读则自动回退到系统用户配置目录）。
* **覆盖方式**：同样支持通过 `-config-dir <目录路径>` 启动参数或 `TS3CLIENT_CONFIG_DIR` 环境变量指定自定义目录。

---

## 💻 CLI 使用指南

`ts3cli` 是完整的纯 `service/` 消费端，支持离线管理与在线语音/文本交互。

### 常用离线管理命令

```bash
# 查看可用麦克风与扬声器设备
./ts3cli devices

# 管理本地身份（支持导入官方 TS3 .ini 身份文件与安全等级提升）
./ts3cli identity list
./ts3cli identity create -name Main -nick Alice -level 8
./ts3cli identity import ./my_identity.ini

# 管理服务器书签
./ts3cli bookmark list
./ts3cli bookmark add -name Home -addr <your-ts3-host>:9987 -nick Alice

# 通过书签快速连接（支持 -no-audio 关闭音频引擎）
./ts3cli -bookmark Home

# 一次性临时身份直连（不写入本地存储）
./ts3cli -addr <your-ts3-host>:9987 -nick Guest -ephemeral
```

### 在线 REPL 常用指令

连接成功后，直接输入普通文本即可在当前频道发言，或使用以下斜杠命令：

| 命令 | 说明 |
| :--- | :--- |
| `/help` | 查看完整命令帮助 |
| `/stats` / `/net` | 查看实时 Ping、抖动、带宽与收发丢包统计 |
| `/devices` · `/input <dev>` · `/output <dev>` | 列出或热切换输入/输出音频设备并自动持久化 |
| `/voice status` | 查看语音引擎、编解码器、加密状态、VAD、降噪与增益详情 |
| `/voice ns <off\|low\|medium\|high>` | 实时切换纯 Go RNNoise 神经网络降噪强度 |
| `/voice gain <-24..+24\|reset>` | 调整麦克风输入增益（dB） |
| `/voice dsp <on\|off>` | 开启或关闭双向慢速语音 AGC |
| `/voice meter [on\|off\|<sec>\|once]` | 开启终端实时刷新麦克风电平与语音概率仪表盘 |
| `/mode <vad\|ptt\|continuous>` · `/vad` · `/ptt` | 切换发送模式、调整自动/手动 VAD 或控制按住说话 |
| `/vol` · `/whisper` | 调节主音量/单用户音量或配置密语路由 |
| `/sub [cid\|all]` · `/unsub [cid\|all]` | 订阅或取消订阅频道动态 |
| `/token` · `/privilegekey <key>` | 在当前服务器在线兑换权限密钥 |
| `/kickch` · `/kick` · `/ban` · `/move` · `/grant` | 成员管控：踢出频道/服务器、封禁、移动成员、授予或撤销发言权 |
| `/mkch` · `/editch` · `/delch` | 频道管理：创建频道/子频道、编辑频道属性、删除频道（可选 `force`） |
| `/groups` · `/sgadd` · `/sgdel` · `/cgset` | 分组分配：查看服务器组/频道组，添加/移除成员服务器组，设置成员频道组 |
| `/tokenlist` · `/tokenadd` · `/tokendel` | 权限密钥管理：查看未使用密钥、生成服务器组/频道组密钥、删除密钥 |
| `/serveredit` · `/bans` · `/banadd` · `/bandel` | 服务器与封禁管理：编辑服务器设置，查看/添加/删除封禁记录 |
| `/quit` | 优雅断开服务器连接并退出 |

---

## 🧪 开发与测试

### 离线单测与静态检查

项目通过 `internal/ts3mock` 和 `mygo/ui` 无 GPU 测试器离线验证握手、状态同步、语音回环、并发重连、更新验签、反射契约和 UI 渲染。真机测试使用 `live` 标签。

原 `btaudio.NewFakeBackend`、`FakeBackend` 和 `FakeSession` 已移至 `internal/ts3mock`。仓库内的测试改用 `ts3mock.NewFakeBackend`。外部模块无法直接导入这个内部包，可自行实现并注入 `btaudio.Backend` 和 `btaudio.Session`。

AAudio 转换代码仅在 Android 启用 CGO 时参与常规构建。桌面开发者可以用 `aaudio_test` 标签离线测试采样率转换、部分写入和零分配等行为，无需 Android NDK。

```bash
# 运行常规静态检查与离线单测（Windows 环境，含 cmd/ts3gui 与 internal/gui，纯 Go 零 CGO）
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# 在桌面执行 Android AAudio 转换测试
CGO_ENABLED=0 go vet -tags=aaudio_test ./voice/audio
CGO_ENABLED=0 go test -count=1 -tags=aaudio_test -v -run '^TestAAudio' ./voice/audio

# 跨平台非 Windows 核心包检查（Linux / macOS）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/ts3cli
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/ts3cli
```

> CI 另有 `android-build` 任务执行 `GOOS=android GOARCH=arm64` 核心包 `go vet`、NDK `CGO_ENABLED=1` 检查（`voice/audio` 与 `internal/androidvoice`）及 APK 构建冒烟。

### Linux 虚拟设备测试

CI 分别在 PulseAudio 和 PipeWire 上创建名为 `wespeak_ci` 的双声道虚拟输出。测试将合成音发往该设备，再从它的监听源采集，要求连续 10 帧都通过左右声道波形检查。以下命令只在已运行音频服务的测试会话中执行。

```bash
module=$(pactl load-module module-null-sink sink_name=wespeak_ci rate=48000 channels=2) || exit 1
trap 'pactl unload-module "$module"' EXIT
WESPEAK_PULSE_TEST_SINK=wespeak_ci CGO_ENABLED=0 go test -count=1 -v -run '^TestPulseLoopback$' ./voice/audio
```

桌面任务还使用 Xvfb 和 xdotool 检查真实窗口与键鼠事件，通过独立 D-Bus 测试服务模拟 Wayland 快捷键授权和 BlueZ 设备。模拟测试不连接用户手机。发行版的授权弹窗、实体蓝牙播放、设备拔插和实际通话延迟仍需在目标桌面检查。

### macOS 声卡测试

没有 Mac 时，可在 GitHub Actions 的 `CI` 工作流中选择目标分支，查看 `Core Audio & app bundle (macOS)` 任务。`TestVerifyAudioQueueOffline` 通过 Audio Queue 离线渲染左右声道 500 Hz / 1000 Hz 测试音并检查波形，无需麦克风权限。常规单测会跳过 `TestCoreAudioLoopback`，安装 `BlackHole 2ch` 后的专项步骤则必须看到该测试通过。应用启动后若在 3 秒内退出，即使退出码为 0，CI 也会输出日志并报错。

在配有麦克风和输出设备的 Mac 上运行。测试会申请麦克风权限，读取单声道和双声道 PCM，并向默认输出设备写入静音，检查播放队列能否排空。测试不保存录音，也不连接服务器。实际听感和设备热插拔仍需在客户端验证。

```bash
CGO_ENABLED=0 go test -tags=live -count=1 -v -run TestLiveCoreAudioDuplex ./voice/audio
```

### 内存与性能剖析（可选）

调试用 `pprof` 与定期 `MemStats` 日志已隔离在 `//go:build prof` 标签下，需要复现内存采样时可通过 `-tags prof` 构建启用：

```bash
CGO_ENABLED=0 go build -tags prof -o ts3gui_prof ./cmd/ts3gui
./ts3gui_prof -pprof 127.0.0.1:6060 -mem-log 5s
```

### 协议代码生成

若更新了外部协议声明文件，可通过以下命令幂等重新生成 `protocol/` 与 `book/` 代码：

```bash
go generate ./...
```

### 真实 TS3 服务器联调

参考根目录 [`.env.example`](.env.example) 在本地创建 `.env.local`（已被 `.gitignore` 忽略，**严禁提交任何私有服务器信息**）：

```env
TS3_TEST_ADDR=<your-ts3-host>:9987
TS3_TEST_PASSWORD=
TS3_TEST_CHANNEL=
TS3_TEST_CHANNEL_PASSWORD=
TS3_TEST_NICK=GoTestBot
```

通过 `live` 构建标签运行真机联调测试：

```bash
CGO_ENABLED=0 go test -tags=live -count=1 -v ./transport ./client ./service ./cmd/ts3cli
```

### 相关设计文档
* [整体架构与里程碑开发计划 (`docs/DEVELOPMENT_PLAN.md`)](docs/DEVELOPMENT_PLAN.md)
* [M6 原生桌面客户端设计文档 (`docs/M6_GUI_DESIGN.md`)](docs/M6_GUI_DESIGN.md)
* [Android 平台接入设计方案 (`docs/ANDROID_INTEGRATION_PLAN.md`)](docs/ANDROID_INTEGRATION_PLAN.md)
* [协作问题与需求追踪清单 (`docs/ISSUE_TRACKER.md`)](docs/ISSUE_TRACKER.md)
* [Windows 蓝牙 A2DP Sink 验证工具 (`bt_test/README.md`)](bt_test/README.md)

---

## 🙏 致谢与核心开源依赖

WeSpeak 的纯 Go 核心架构（桌面端零 CGO）离不开以下优秀开源项目的支持：

* [`github.com/egoist/mygo`](https://github.com/egoist/mygo) — 纯 Go 原生桌面 UI 与系统托盘/快捷键框架
* [`github.com/thesyncim/gopus`](https://github.com/thesyncim/gopus) — 纯 Go Opus 音频编解码器
* [`github.com/VoiceBlender/rnnoise-go`](https://github.com/VoiceBlender/rnnoise-go) — 纯 Go RNNoise 神经网络降噪实现
* [`github.com/moutend/go-wca`](https://github.com/moutend/go-wca) — Windows Core Audio (WASAPI) 纯 Go COM 封装
* [`github.com/ebitengine/purego`](https://github.com/ebitengine/purego) — Core Audio、Quartz、libpulse 和 X11 原生接口绑定
* [`github.com/godbus/dbus/v5`](https://github.com/godbus/dbus) — Linux BlueZ 系统总线和 Wayland 桌面快捷键授权
* [`go-qrcode`](https://github.com/skip2/go-qrcode) 与 [`ZXing Android Embedded`](https://github.com/journeyapps/zxing-android-embedded) — 桌面端二维码生成和 Android 端离线扫码
* [`edwards25519`](https://github.com/FiloSottile/edwards25519) — 纯 Go 椭圆曲线运算库

---

## 📄 开源协议与声明

* 本项目采用 **[MIT License](LICENSE)** 开源协议。
* 本项目为独立的开源 TeamSpeak 3 协议客户端实现，与 TeamSpeak Systems GmbH 无任何隶属或官方关联。
