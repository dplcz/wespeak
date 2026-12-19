<div align="center">

# WeSpeak

**100% 纯 Go · 零 CGO · 零 WebView 的现代 TeamSpeak 3 客户端**

完整实现 TS3 3.x 加密 UDP 协议栈、纯 Go Opus/RNNoise 实时语音引擎、手机蓝牙音频接收、本地持久化、交互式 CLI 与原生 GPU 桌面端

<p>
  <a href="go.mod"><img src="https://img.shields.io/github/go-mod/go-version/dplcz/wespeak?label=Go&logo=go&color=00ADD8" alt="Go Version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/dplcz/wespeak?label=License&color=green" alt="License"></a>
  <a href="#-平台支持矩阵"><img src="https://img.shields.io/badge/Platform-Windows%20%7C%20Linux%20%7C%20macOS-lightgrey" alt="Platform"></a>
  <a href="#-核心特性"><img src="https://img.shields.io/badge/Protocol-TS3%203.x%20UDP%20%2B%20Opus-007EC6" alt="Protocol"></a>
  <a href="#-开发与测试"><img src="https://img.shields.io/badge/CGO-0%20(Pure%20Go)-fe7d37" alt="Pure Go"></a>
</p>

[核心特性](#-核心特性) · [性能对比](#-性能与内存对比) · [架构设计](#-架构设计) · [开发进度](#-开发进度与路线图) · [快速开始](#-快速开始) · [配置目录](#-配置与数据目录) · [CLI 指南](#-cli-使用指南) · [开发与测试](#-开发与测试)

</div>

---

## ✨ 项目简介

**WeSpeak** 是一个从零构建的纯 Go TeamSpeak 3 客户端。协议栈、Opus 编解码、RNNoise 降噪和基于 [`egoist/mygo`](https://github.com/egoist/mygo) 的原生 GPU 桌面界面均支持 **`CGO_ENABLED=0`** 构建。Windows 使用 WASAPI，macOS 使用 Core Audio，Linux 通过 libpulse 连接 PulseAudio 或 PipeWire 的兼容服务。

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
* **高可用客户端 SDK (`client/`)**：自动全频道订阅、断线指数退避重连与重连后状态树/语音/静音状态自动重建、**自动恢复断线前所在频道及会话期间缓存的频道密码哈希**（若原临时频道已删除或无权进入则平滑回退默认频道）、防抖硬件状态上报与 `524` 防洪退避重试。

### 2. 纯 Go 零 CGO 实时语音引擎与蓝牙接收 (`voice/`)
* **Opus 全频带编解码**：基于纯 Go `gopus` 封装 `OpusVoice` / `OpusMusic`，支持品质码率映射、In-Band FEC 丢包恢复、Opus PLC 隐藏与防削波软限幅。
* **神经网络降噪（RNNoise）**：集成纯 Go `rnnoise-go`（默认 `medium` 档位，前置 80Hz 高通，48kHz 热路径零分配，单帧耗时约 80 µs），在语音频道持续抑制风扇/环境底噪，切入音乐频道自动旁路。
* **智能语音检测与动态控制**：
  * **Automatic VAD（默认）**：融合 RNNoise 与 `gopus` 神经语音概率 + 自适应底噪 SNR + 抗敲击确认，配合 60ms Pre-roll 前导防吃字头、淡入淡出与 500ms Hangover。
  * **Manual Volume Gate / PTT / 持续发送**：支持双阈值滞回、可调 TX 输入增益（`-24 ~ +24 dB`）、下压式温和语音限幅、可选双向慢速 AGC 与 `NP=0`/`NP=1` Whisper 密语路由。
* **低延迟接收混音与音频驱动**支持 16-bit `VId` 回绕、自适应抖动缓冲、多路立体声混音与**每用户 UID 独立音量（0% ~ 400%）**。三个平台的音频后端共用 SPSC 环形缓冲与语音引擎的设备恢复逻辑。
* **手机蓝牙音频接收（A2DP Sink，`voice/btaudio/`）**：纯 Go 零 CGO 封装 Windows 10 (2004+) / Windows 11 WinRT `AudioPlaybackConnection`，独立常驻 MTA COM 工作线程，可将已配对手机媒体音频直接叠加播放到电脑默认耳机；针对 Windows 11 重连后“已连接但无声”问题，实现基于 `AudioPolicyConfig`（`SetPersistedDefaultAudioEndpoint`）的**单会话输出路由唤醒**（仅刷新蓝牙会话，不中断通话、游戏或全机音频），并检测蓝牙耳机带宽冲突。Linux 通过系统 D-Bus 连接 BlueZ 已配对手机的媒体配置，播放由桌面音频服务负责。macOS 暂不支持在应用内接收手机蓝牙音频。

### 3. 纯 Go 原生 GPU 桌面端 (`cmd/ts3gui/`)
* **5 大核心视图**：工作区（三栏频道树 + 聊天舞台 + 三态上下文详情栏）、书签管理、身份与安全等级挖矿、音频与离线试麦（含手机蓝牙音频接收卡片）、通用设置（含版本与手动更新卡片）。
* **流畅的交互细节**：
  * `WeSpeak` 统一品牌标题栏与自绘无边框窗口、深/浅/跟随系统语义主题切换、虚拟化频道树、聊天与频道系统动态分离、`Ctrl+K` 快捷命令面板、绿色语音加密盾牌紧贴服务器名称显示。
  * **16ms 事件批合并**（`EventBridge`）+ 独立 **20Hz 音频电平信号**局部重绘，实时麦克风测试电平条支持可选耳返。
  * **多服务器保留标签页与流量统计**：切服或点击标题栏「断开当前连接」按钮时干净断开并保留标签页、历史记录与本次连接累计收发字节数（自适应 `B / KB / MB / GB / TB`）；重连原地复用槽位并重置流量计数；通过 `ClosedSessions` 彻底杜绝关闭标签页后的异步幽灵复活。
  * **应用内手动更新（`UpdateService`）**：直连静态 GitHub Releases `latest.json` + Ed25519 `.sig` 验签（防篡改与防降级），绕开 API 限流；自动识别 Windows 系统代理（兼容 Clash / v2rayN 等及 `ProxyOverride` 规则），支持可配置 HTTPS 下载加速镜像前缀与直连自动回退、SHA-256 校验、原地原子替换及 `-wait-pid` 自动重启清理。
  * **桌面集成**提供系统托盘、全局快捷键、按住说话与密语、29 类提示音。Windows 支持单文件图标打包，macOS 可构建临时签名的 `.app`，Linux 可生成含启动器和图标的 `tar.gz`。

### 4. 本地存储与全功能终端 (`storage/` · `cmd/ts3cli/`)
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

WeSpeak 采用**严格的单向分层架构**。所有表现层（`ts3gui` / `ts3cli`）均只允许通过 `service/` 层的纯 JSON DTO 接口与事件总线访问底层能力，由自动化契约单测持续守卫。

```text
┌──────────────────────────────────────────────────────────────────────┐
│                       Presentation Layer (表现层)                     │
│       cmd/ts3gui (mygo Native GPU)     │     cmd/ts3cli (REPL CLI)   │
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
│ 频道恢复 / 事件总线 │ (tsgen 自动生成)   │ WASAPI/btaudio│ 身份/书签/配置│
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
│   ├── ts3gui/             # 基于 egoist/mygo 的纯 Go 原生桌面客户端（视图/组件/状态/托盘/热键/内嵌提示音/winres）
│   ├── ts3cli/             # 纯 service/ 驱动的离线管理与在线交互终端（REPL）
│   ├── ts3login/           # 最小握手登录调试工具（保留用于底层协议排查）
│   └── tsgen/              # 声明式代码生成器（自动生成 protocol/ 与 book/ 代码）
├── scripts/
│   ├── build-windows.ps1   # Windows 单文件打包脚本（集成 go-winres 图标/元数据/版本注入与产物清理）
│   ├── build-macos.sh      # macOS 应用包与本地签名
│   ├── build-linux.sh      # Linux GUI、图标与桌面启动器
│   ├── test-linux-desktop.sh # CI 专用的 PipeWire 回环及窗口启动检查
│   └── release_manifest.go # Ed25519 密钥生成与 Release latest.json / latest.json.sig 签名工具
├── service/                # 零 UI 依赖服务门面层（App + 9 大业务服务 + DTO + 试麦/提示音/更新/蓝牙 + 契约测试）
├── client/                 # 高层客户端 SDK（连接编排、自动重连与频道密码恢复、语音联动、强类型事件总线）
├── book/                   # 内存状态树模型与增量同步（自动生成 + 树形查询）
├── voice/                  # 纯 Go 实时语音引擎（protocol / codec / pipeline / audio / btaudio）
├── storage/                # 纯 Go JSON 原子持久化（身份/.ini 互导/书签/设置/蓝牙音频配置/加密扩展点）
├── protocol/               # 强类型 TS3 协议定义（枚举/错误码/权限/消息编解码）
├── transport/              # UDP 传输层（握手状态机、ARQ、加解密、压缩、带宽与丢包统计）
├── internal/
│   ├── command/            # TS3 命令行转义与编解码
│   ├── crypto/             # AES-128-EAX / P-256 / Hashcash / ECQV / RSA Puzzle
│   ├── packet/             # UDP 包头、标志位与分片切分
│   ├── quicklz/            # QuickLZ 1.5.0 Level 1 纯 Go 实现
│   └── ts3mock/            # 纯 Go 本地 TS3 仿真服务端与可控虚拟音频后端
├── docs/                   # 架构演进计划（DEVELOPMENT_PLAN.md）与 GUI 设计文档（M6_GUI_DESIGN.md）
├── bt_test/                # Windows 蓝牙 A2DP Sink (WinRT / Core Audio) 独立实验验证子模块
├── opus_bench/             # 纯 Go Opus 性能与互操作基准测试子模块
├── wca_test/               # Windows WASAPI (go-wca) 实验验证子模块
└── LICENSE                 # MIT 开源协议
```

</details>

---

## 📍 开发进度与路线图

项目严格按照 [`docs/DEVELOPMENT_PLAN.md`](docs/DEVELOPMENT_PLAN.md) 的分阶段里程碑推进。截至当前 **`v0.1.2`**，**核心协议栈、语音子系统、9 大服务门面、CLI 与 Windows 端原生桌面客户端（含更新器与手机蓝牙音频接收）均已发布并真机通过，当前进入跨平台原生后端补齐阶段**。

| 阶段 | 里程碑目标 | 状态 | 交付摘要 |
| :---: | :--- | :---: | :--- |
| **M0 ~ M1** | 握手基线、代码生成与传输层 | ✅ 已完成 | 完整 TS3 加密握手、`cmd/tsgen`、`protocol/`、`transport/`（双通道 ARQ、回绕、`return_code`、TS3 `3.13.7` 真机验证）。 |
| **M2** | Book 状态树、高层 SDK 与 CLI | ✅ 已完成 | `book/` 增量状态同步、`client/` 完整生命周期与指数退避重连、`cmd/ts3cli` 在线交互终端。 |
| **M3** | 本地持久化与身份/书签管理 | ✅ 已完成 | `storage/` 原子落盘、多身份与异步安全等级挖矿、官方 `.ini` 双向互导、书签与用户配置。 |
| **M4** | 纯 Go 零 CGO 实时语音子系统 | ✅ 已完成 | `gopus` 全频带 Opus、自适应 Jitter、多路混音、纯 Go RNNoise 降噪、Automatic/Manual VAD、Windows WASAPI。 |
| **M5** | 服务门面层、统计与稳定性加固 | ✅ 已完成 | `service/` 门面、DTO 契约测试与 20Hz 事件总线、连接统计与权限优雅降级、`ts3cli` 全面迁移、`ts3mock` 并发压测。 |
| **M6** | `mygo` 原生桌面端与 `v0.1.x` 演进 | 🟡 Windows 已发布，跨平台收尾中 | 5 大视图、29 类内嵌提示音、托盘与 Windows 键盘/CapsLock/鼠标侧键按住说话、`go-winres` 打包与 `FreeConsole()`、内存专项优化（PR #1）、Ed25519 手动更新器与代理/镜像回退（PR #3）、`SavePrefs` 竞态修复（PR #4）、每标签页流量统计/手动断开/防幽灵复活（PR #5）、自动重连恢复频道与密码（PR #7）、Windows 蓝牙 A2DP Sink 手机音频接收（PR #8）；本分支补齐 macOS 和 Linux 实时音频与按住热键，实体设备验证待完成。 |
| **M7** | 高级扩展能力 | ⬜ 规划中 | TCP 文件/头像传输（端口 `30033`）、频道与权限管理、真正的多会话并发连接与语音焦点切换、AEC 回声消除、自定义外部音效包、旧版协议兼容。 |

### 🖥 平台支持矩阵

| 能力模块 | Windows (`amd64`) | Linux (`amd64`) | macOS (`arm64`) | 说明 |
| :--- | :---: | :---: | :---: | :--- |
| **协议栈 / 状态树 / 存储 / `ts3cli`（无语音模式）** | ✅ 完整支持 | ✅ 完整支持 | ✅ 完整支持 | 三平台 `CGO_ENABLED=0` 交叉编译通过 |
| **实时音频采集与播放 (`voice/audio`)** | ✅ WASAPI | 🟡 PulseAudio / PipeWire | 🟡 Core Audio | Linux 虚拟声卡回环、macOS 原生离线渲染由 CI 验证。麦克风、拔插与听感需真机确认 |
| **手机蓝牙音频接收 (`voice/btaudio`)** | ✅ WinRT A2DP Sink | 🟡 依赖 BlueZ 和系统接收端 | 暂不支持 | Linux 使用私有 D-Bus 模拟手机，未验证真实媒体播放。无声修复仅适用于 Windows |
| **原生桌面客户端 (`cmd/ts3gui`)** | ✅ Windows 单文件 | 🟡 GTK 3 | 🟡 `.app` | Linux 在虚拟显示器启动窗口，macOS 执行界面测试与本地签名校验 |
| **游戏内按住热键 PTT (`HoldKeyMonitor`)** | ✅ 键盘和鼠标侧键 | 🟡 X11、Wayland 授权快捷键 | 🟡 Quartz | 同时用于密语。Wayland 鼠标侧键仅在窗口内可用，系统授权和实际键位见下文 |

---

## ⚡ 快速开始

### 直接下载预编译版本
* 前往本仓库 **Releases** 页面获取最新的 Windows 桌面端单文件（`WeSpeak-<version>-windows-amd64.exe`）及三平台 `ts3cli` 归档包；每个正式版均附带 `SHA256SUMS.txt` 以及经过 Ed25519 签名的 `latest.json` / `latest.json.sig`。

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

### Windows 带图标单文件打包（推荐）

在 Windows PowerShell 中运行打包脚本，将自动生成 256×256 图标、通过 `go-winres` 注入应用程序图标/清单/版本信息、向 `service.BuildVersion`/`BuildCommit` 注入版本元数据、去除调试符号并在编译后清理 `.syso` 临时文件，最终输出 `dist\WeSpeak.exe`：

```powershell
# 本地开发构建
.\scripts\build-windows.ps1

# 指定版本标签（如正式发布构建，同时写入 exe 资源版本与应用内更新版本号）
.\scripts\build-windows.ps1 -Arch amd64 -Version v0.1.2 -Output "dist\WeSpeak.exe"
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

WeSpeak 的桌面端与终端客户端均采用零依赖本地 JSON 原子落盘，但默认目录策略略有不同：

### 1. 桌面端 (`WeSpeak` / `cmd/ts3gui`)
* **默认目录**：系统用户配置目录下的 `TeamSpeak/WeSpeak`
  * **Windows**：`%APPDATA%\TeamSpeak\WeSpeak`
  * **macOS**：`~/Library/Application Support/TeamSpeak/WeSpeak`
  * **Linux**：`~/.config/TeamSpeak/WeSpeak`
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
| `/quit` | 优雅断开服务器连接并退出 |

---

## 🧪 开发与测试

### 离线单测与静态检查

项目通过 `internal/ts3mock`、`btaudio.FakeBackend` 与 `mygo/ui` 无 GPU 测试器在离线环境下覆盖握手、状态同步、语音回环、并发重连、更新验签、反射契约与 UI 渲染回归测试（所有真机测试均由 `//go:build live` 标签隔离）：

```bash
# 运行全量静态检查与离线单测（Windows 环境，含 cmd/ts3gui，纯 Go 零 CGO）
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# 跨平台非 Windows 核心包检查（Linux / macOS）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o /dev/null ./cmd/ts3cli
CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -o /dev/null ./cmd/ts3cli
```

### Linux 虚拟设备测试

CI 分别在 PulseAudio 和 PipeWire 上创建名为 `wespeak_ci` 的双声道虚拟输出。测试将合成音发往该设备，再从它的监听源采集，要求连续 10 帧都通过左右声道波形检查。以下命令只在已运行音频服务的测试会话中执行。

```bash
module=$(pactl load-module module-null-sink sink_name=wespeak_ci rate=48000 channels=2) || exit 1
trap 'pactl unload-module "$module"' EXIT
WESPEAK_PULSE_TEST_SINK=wespeak_ci CGO_ENABLED=0 go test -count=1 -v -run '^TestPulseLoopback$' ./voice/audio
```

桌面任务还使用 Xvfb 和 xdotool 检查真实窗口与键鼠事件，通过独立 D-Bus 测试服务模拟 Wayland 快捷键授权和 BlueZ 设备。模拟测试不连接用户手机。发行版的授权弹窗、实体蓝牙播放、设备拔插和实际通话延迟仍需在目标桌面检查。

### macOS 声卡测试

没有 Mac 时，可在 GitHub Actions 的 `CI` 工作流中选择包含此改动的分支，查看 `Core Audio & app bundle (macOS)` 任务。日志中的 `TestVerifyAudioQueueOffline` 会通过 Audio Queue 把左右声道的 500 Hz 和 1000 Hz 测试音渲染到内存，再将样本送入软件采集缓冲并检查波形。该测试无需麦克风权限，也不验证实体声卡。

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
* [Windows 蓝牙 A2DP Sink 验证工具 (`bt_test/README.md`)](bt_test/README.md)

---

## 🙏 致谢与核心开源依赖

WeSpeak 的纯 Go 零 CGO 架构离不开以下优秀开源项目的支持：

* [`github.com/egoist/mygo`](https://github.com/egoist/mygo) — 纯 Go 原生桌面 UI 与系统托盘/快捷键框架
* [`github.com/thesyncim/gopus`](https://github.com/thesyncim/gopus) — 纯 Go Opus 音频编解码器
* [`github.com/VoiceBlender/rnnoise-go`](https://github.com/VoiceBlender/rnnoise-go) — 纯 Go RNNoise 神经网络降噪实现
* [`github.com/moutend/go-wca`](https://github.com/moutend/go-wca) — Windows Core Audio (WASAPI) 纯 Go COM 封装
* [`github.com/ebitengine/purego`](https://github.com/ebitengine/purego) — Core Audio、Quartz、libpulse 和 X11 原生接口绑定
* [`github.com/godbus/dbus/v5`](https://github.com/godbus/dbus) — Linux BlueZ 系统总线和 Wayland 桌面快捷键授权
* [`edwards25519`](https://github.com/FiloSottile/edwards25519) — 纯 Go 椭圆曲线运算库

---

## 📄 开源协议与声明

* 本项目采用 **[MIT License](LICENSE)** 开源协议。
* 本项目为独立的开源 TeamSpeak 3 协议客户端实现，与 TeamSpeak Systems GmbH 无任何隶属或官方关联。
