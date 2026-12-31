<!-- Improved compatibility of back to top link: See: https://github.com/othneildrew/Best-README-Template/pull/73 -->
<a id="readme-top"></a>



<!-- PROJECT SHIELDS -->
<div align="center">

[![Contributors][contributors-shield]][contributors-url]
[![Forks][forks-shield]][forks-url]
[![Stargazers][stars-shield]][stars-url]
[![Issues][issues-shield]][issues-url]
[![MIT License][license-shield]][license-url]
[![Go Version][go-shield]][go-url]

</div>



<!-- PROJECT LOGO -->
<br />
<div align="center">
  <a href="https://github.com/dplcz/wespeak">
    <img src="cmd/ts3android/assets/icon.png" alt="WeSpeak Logo" width="80" height="80">
  </a>

  <h3 align="center">WeSpeak</h3>

  <p align="center">
    纯 Go 核心 · 桌面端零 CGO · 零 WebView 的现代 TeamSpeak 3 客户端
    <br />
    <a href="README.md"><strong>English</strong></a> · 简体中文
    <br />
    <br />
    <a href="docs/DEVELOPMENT_PLAN.md"><strong>浏览设计文档 »</strong></a>
    <br />
    <br />
    <a href="https://github.com/dplcz/wespeak/releases">下载发行版</a>
    &middot;
    <a href="https://github.com/dplcz/wespeak/issues/new?labels=bug">反馈问题</a>
    &middot;
    <a href="https://github.com/dplcz/wespeak/issues/new?labels=enhancement">功能建议</a>
  </p>
</div>



<!-- TABLE OF CONTENTS -->
<details>
  <summary>目录</summary>
  <ol>
    <li>
      <a href="#关于项目">关于项目</a>
      <ul>
        <li><a href="#核心优势">核心优势</a></li>
        <li><a href="#核心特性与功能">核心特性与功能</a></li>
        <li><a href="#架构设计">架构设计</a></li>
        <li><a href="#平台支持">平台支持</a></li>
        <li><a href="#技术栈">技术栈</a></li>
      </ul>
    </li>
    <li>
      <a href="#快速开始">快速开始</a>
      <ul>
        <li><a href="#环境要求">环境要求</a></li>
        <li><a href="#安装与构建">安装与构建</a></li>
      </ul>
    </li>
    <li><a href="#使用指南">使用指南</a></li>
    <li><a href="#路线图">路线图</a></li>
    <li><a href="#参与贡献">参与贡献</a></li>
    <li><a href="#开源协议">开源协议</a></li>
    <li><a href="#联系方式">联系方式</a></li>
    <li><a href="#致谢">致谢</a></li>
  </ol>
</details>



<!-- ABOUT THE PROJECT -->
## 关于项目

**WeSpeak** 是一个从零构建的开源 **TeamSpeak 3 (TS3 3.x)** 客户端，以纯 Go 为核心底座：桌面端（`Windows`、`macOS`、`Linux`）支持 **`CGO_ENABLED=0`** 构建且完全**无 WebView**，提供原生 GPU 桌面应用、共享核心与 UI 层的原生 **Android** 客户端、全功能交互式 **CLI**，以及实验性的零额外端口**频道虚拟局域网（Channel VLAN）**。

### 核心优势

* **桌面端零 CGO、零 WebView**：无需 C/C++ 编译器、`libopus` 或浏览器内核运行时，单二进制即可原生运行。
* **实测低内存占用**：在 Windows 同机对比官方 C++ Qt 客户端（`ts3client_win64`），前台活跃物理内存低 **29%–43%**，**最小化进托盘低 92%（仅 10.6 MB）**，Go 运行时提交内存稳定在 ~20–23 MB。
* **零分配核心热路径**：数据包头编解码 **0 B/op 零分配**，池化 AES-128-EAX 加解密仅 `1 alloc/op`，48 kHz RNNoise（约 80 µs/帧）与双滤波器 PBFDAF 回声消除全程零堆分配。
* **自动化架构防腐边界**：通过反射契约测试（`service/contract_test.go`）与 AST 静态导入/文案门禁（`cmd/ts3gui/contract_test.go`、`cmd/ts3cli/commands_test.go`），确保 UI 与 CLI 严格经由 11 个 JSON-DTO 服务调用核心层，协议代码由 `cmd/tsgen` 幂等生成。
* **安全加固与可复现 CI 验证**：默认固定官方 `TS3RootLicenseKey` 校验 ECQV 证书链，发行版清单采用 Ed25519 签名，BBCode 远程图片防 SSRF，内置纯 Go TS3 3.1+ 仿真服务端（`internal/ts3mock`）并在 CI 中执行真实虚拟声卡环回测试（BlackHole 2ch / PulseAudio / PipeWire）。

| 运行阶段（Windows x64） | 官方 `ts3client_win64`（`WorkingSet` / `Private`） | WeSpeak `ts3gui`（`WorkingSet` / `Private`） | 物理内存对比 |
| :--- | :---: | :---: | :---: |
| **启动欢迎页** | `135.5 MB` / `131.9 MB` | **`77.2 MB`** / `123.8 MB` | **-43%** |
| **连接待机** | `135.5 MB` / `131.9 MB` | **`94.6 MB`** / `135.3 MB` | **-30%** |
| **实时说话** | `135.5 MB` / `131.9 MB` | **`96.3 MB`** / `135.9 MB` | **-29%** |
| **最小化到托盘** | `135.5 MB` / `132.0 MB` | **`10.6 MB`** / `133.7 MB` | **-92%** |

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>

### 核心特性与功能

* **完整 TS3 3.1+ 协议栈与管理能力（`protocol/` · `transport/` · `book/` · `client/`）**
  * 完整加密 UDP 握手：AES-128-EAX、P-256 身份（LibTomCrypt DER）、异步可取消 Hashcash 安全等级挖矿、ECDSA 证明、RSA Puzzle 及固定官方根公钥的 ECQV 证书链验证。
  * 声明驱动代码生成（`cmd/tsgen`）：覆盖 16 组枚举、196 个错误码、249 项权限常量、228 条 S2C/C2S 消息及线程安全的 `book/` 内存状态树。
  * QuickLZ 1.5.0 压缩、双通道 Selective Repeat ARQ、`_ts3._udp` SRV 解析与 `:9987` 回退（`BUG-011`）、切网 UDP 会话无缝迁移（PR #41）、60 秒滑动窗口延迟/抖动/丢包统计、指数退避自动重连（保留断线前频道与会话缓存的频道密码哈希），以及服务端 `HostMessage`（`log`/`modal`/`modalquit`）与 `HostBanner`/`HostButton`。
  * 完整管理与社交功能：权限密钥兑换/增删查、踢出/封禁/移动/发言权管控、服务器组与频道组分配、频道增删改排序、服务器参数编辑、封禁列表（含 `bandelall` 接口）、客户端数据库与成员检索、离线消息收发、投诉、临时密码、服务端日志查看与 `SendChatClosed` 服务层接口（`FEAT-026`），以及 TCP `30033` 头像上传与自定义图标。
* **纯 Go 实时语音引擎与手机蓝牙音频接收（`voice/`）**
  * 纯 Go `gopus`（`OpusVoice` 48 kHz 单声道 / `OpusMusic` 48 kHz 立体声，支持 FEC/PLC）、纯 Go `rnnoise-go` 神经网络降噪（音乐频道自动旁路）以及桌面端可选纯 Go 双滤波器 **PBFDAF 软件回声消除（AEC）**。
  * 自动神经网络+信噪比 VAD（60 ms 前导防吃字、500 ms 尾音保持）、手动门限、按住说话（PTT）、持续发送、发射增益/限幅/慢速 AGC、`NP=0`/`NP=1` 密语路由、自适应抖动缓冲与**每用户 0%–400% 独立音量混音**。
  * 基于无锁 SPSC 环形缓冲的原生音频驱动：**WASAPI**（Windows）、**Core Audio / Audio Queue**（macOS）、**PulseAudio / PipeWire**（Linux `libpulse`）及 **AAudio** 硬件 AEC/NS（Android）。
  * **手机蓝牙音频接收（A2DP Sink，`voice/btaudio/`）**：Windows 10/11 零 CGO WinRT `AudioPlaybackConnection`，支持基于 `AudioPolicyConfig` 的单会话输出路由唤醒（解决重连无声且不中断全机音频）；Linux 通过 BlueZ D-Bus 接入。
* **跨端共享原生 GPU 界面与 Android 客户端（`internal/gui/` · `cmd/ts3gui/` · `cmd/ts3android/`）**
  * 5 大核心共享视图（工作区、书签、身份与挖矿、音频与离线试麦、设置），音频与通用设置采用多级可展开结构（`UI-006`、`UI-007`），编辑表单支持未保存状态提示（`UI-005`），深/浅/跟随系统主题、虚拟化频道树与管理员拖拽移动排序、`Ctrl+K` 快捷命令面板、多服务器保留标签页与流量统计、断线保留已加载头像/图标与手动重连自动回原频道（`BUG-010`）、头像/图标/BBCode 有界 LRU 磁盘缓存（`FEAT-023`）以及 29 类无损压缩内嵌提示音。
  * 安全 BBCode 渲染与输入补全（防 SSRF 远程图片加载、`↑`/`↓` 已发消息回溯）、限时身份二维码跨端同步（桌面展示 → Android 离线 ZXing 扫码）、系统托盘、全局热键与跨平台 `HoldKeyMonitor`（Windows/macOS/X11/Wayland Portal），以及 Ed25519 签名校验的应用内更新器。
  * Android 竖屏响应式界面，集成通话态音频路由一键快捷切换（`FEAT-022`）、`WeSpeakCallService` 前台保活通话服务、`AudioManager` 音频焦点/路由、`NetworkCallback` 切网快重连，以及轮转日志与崩溃报告一键导出。
* **实验性频道虚拟局域网、P2P 直连与屏幕共享（`FEAT-029` / `FEAT-031` / `FEAT-030`，仅桌面端与 CLI — `internal/vlan/` · `internal/screenshare/` · `cmd/ts3vlan/`）**
  * 面向 2–4 人自建 TS3 服务端，无需额外开放端口：采用 `prime256v1` 签名的 `plugincmd` 控制面 + 端到端加密 `VoiceWhisper`（`X25519` + `HKDF-SHA256` + `AES-256-GCM` + 256 位防重放窗口）数据面，按频道自动分配 `10.244.<cid%250>.x/24` 隔离地址；支持默认关闭的 **P2P UDP 打洞直连（`FEAT-031`）**（独立隐私确认框、LAN/IPv6/UPnP/STUN、`TouchPeer`/单播 `OpHello` 保活自愈、失败自动回退 `Whisper`）。
  * **实验性 `_vlan` 频道屏幕共享（`FEAT-030`，Windows 桌面端优先）**：零 CGO `Windows.Graphics.Capture` + Media Foundation H.264 软/硬编解码 + `ui.Bitmap.UpdateYUV` GPU 渲染，仅提供 `低/中/高` 三档预设与 `自动/硬解/软解` 手动热切，支持内嵌舞台与可等比缩放独立窗口（`ui.Contain`/`ui.ScaleDown`）、`WVS1` 数据面选择性 NACK 重传、弱网静默 `3 s` 自动续订自愈，以及监控条/浮层中独立统计合并的屏幕共享流量。
  * 桌面端采用双条件自动接入（本地显式确认开启 + 频道名以 `_vlan` 结尾），提供 2 秒实时 `DataPing` 延迟/丢包与合并流量浮层、Windows 无管理员权限启动网卡时的提权重启引导，以及虚拟网卡未启动时隐藏通道指标的提示态；独立工具 `cmd/ts3vlan` 支持免驱动 TCP (SACK)/UDP 端口转发及可选零 CGO Windows Wintun L3 虚拟网卡。
* **本地持久化与交互式终端（`storage/` · `cmd/ts3cli/`）**
  * 零依赖 JSON 原子持久化（`identities.json`、`bookmarks.json`、`settings.json`），兼容官方 TS3 `.ini` 身份文件双向导入导出，已提供基于标准库的 `PassphraseProtector`（PBKDF2-HMAC-SHA256 + AES-256-GCM）与原子迁移接口（`FEAT-027`，默认保持明文兼容）；纯 `service/` 驱动的 `ts3cli` 覆盖离线管理、在线 REPL、实时电平表（`/voice meter`）与链路诊断（`/stats`）。

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>

### 架构设计

WeSpeak 采用严格单向分层架构，并由自动化 AST 与反射契约测试持续守护：

```text
表现层（Presentation）
  cmd/ts3gui（桌面端）· cmd/ts3android（Android）──► internal/gui/（视图、组件、状态、主题）
  cmd/ts3cli（交互终端）· cmd/ts3vlan（实验性 VLAN 工具）
        │  [AST 门禁：GUI 与 CLI 仅允许导入 service/]
        ▼
服务门面层（service/）
  service.App · 11 个 JSON-DTO 领域服务 · MicTester · SoundPlayer · 20 Hz 事件总线
  （Connection · Channel · Chat · Voice · Identity · Bookmark · AudioDevice · BluetoothAudio · VLAN · ScreenShare · Update）
        │  [反射门禁：禁止泄露内部类型，全量 JSON 往返校验]
        ▼
核心领域层（Core Domain）
  client/（SDK、重连、TCP 30033 文件传输）──► book/ · voice/ · storage/ · internal/{vlan,screenshare}/
        ▼
协议与传输底座（Protocol & Transport）
  protocol/（tsgen 生成）· transport/（UDP、握手、双通道 ARQ）· internal/{command,crypto,packet,quicklz,ts3mock}
```

| 目录 | 核心职责 |
| :--- | :--- |
| `cmd/` | 轻量入口：`ts3gui`、`ts3android`、`ts3cli`、`ts3vlan`、`ts3login`、`tsgen` |
| `service/` | 与 UI 解耦的服务门面、11 个可绑定 JSON-DTO 服务、事件总线与契约测试 |
| `client/` | 高层 TS3 SDK：连接与断线重连编排、管理操作、头像/图标传输、VLAN 挂载 |
| `voice/` | 纯 Go 语音引擎：`gopus`、`rnnoise-go`、PBFDAF AEC、抖动缓冲/混音、多端音频与 `btaudio` |
| `book/` · `protocol/` · `transport/` | 代码生成的 TS3 协议定义与状态树、加密 UDP 传输与双通道 ARQ |
| `storage/` | JSON 原子存储、官方 `.ini` 编解码、异步 Hashcash 挖矿 |
| `internal/gui/` · `internal/androidvoice/` | 跨端原生 GPU 界面、桌面托盘/热键、Android Kotlin 前台通话与扫码插件 |
| `internal/vlan/` · `internal/screenshare/` · `internal/ts3mock/` | 实验性桌面/CLI 频道 VLAN 与 P2P（`FEAT-029`/`031`）、`_vlan` 屏幕共享（`FEAT-030`）与纯 Go TS3 3.1+ 本地仿真服务端 |

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>

### 平台支持

| 平台 | 构建模式 | 音频后端 | 界面 / 终端 | 全局 PTT 与热键 | 手机蓝牙接收 | 应用内更新 | 频道 VLAN |
| :--- | :---: | :--- | :---: | :---: | :---: | :---: | :---: |
| **Windows** (`amd64`/`arm64`) | `CGO_ENABLED=0` | WASAPI (`go-wca`) | GUI + CLI | 键盘 + 鼠标侧键 | WinRT A2DP Sink | 支持 | 中继 + Wintun L3 TUN |
| **macOS** (`arm64`/`amd64`) | `CGO_ENABLED=0` | Core Audio / Audio Queue (`purego`) | GUI + CLI | Quartz (`purego`) | 暂不支持 | 支持 | 中继（`cmd/ts3vlan` / GUI） |
| **Linux** (`amd64`/`arm64`) | `CGO_ENABLED=0` | PulseAudio / PipeWire (`libpulse`) | GUI + CLI | X11 (`xcb`) / Wayland Portal | BlueZ D-Bus | 支持 | 中继（`cmd/ts3vlan` / GUI） |
| **Android** (`arm64`, minSdk 26) | `CGO_ENABLED=1` | AAudio（硬件 AEC/NS） | 移动 GUI | — | 暂不支持 | — | 移动端排除 |

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>

### 技术栈

* [![Go][Go-badge]][go-url]
* [![mygo][mygo-badge]][mygo-url]
* [![gopus][gopus-badge]][gopus-url]
* [![RNNoise][rnnoise-badge]][rnnoise-url]
* [![Purego][purego-badge]][purego-url]
* [![WASAPI][wca-badge]][wca-url]
* [![D-Bus][dbus-badge]][dbus-url]

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- GETTING STARTED -->
## 快速开始

### 环境要求

* **桌面端（Windows / macOS / Linux）**：
  * **Go `1.27.4+`**（`CGO_ENABLED=0`，无需 C/C++ 编译器）。
  * **Linux 运行时依赖**（桌面 GUI 与语音）：GTK 4、Vulkan 及 `libpulse.so.0`（PulseAudio 或 `pipewire-pulse`）；全局按住说话需 `libxcb.so.1` + `libxcb-xinput.so.0`（X11）或 Wayland `GlobalShortcuts` 门户。
* **Android（可选）**：
  * Go `1.27.4+`、**JDK 17**、**Android SDK 36**、**Android NDK** 及 `mygo` CLI `v1.0.0-beta.16`（`scripts/build-android.sh` 会自动安装）。

### 安装与构建

#### 方式一：直接下载发行版（推荐）

前往 [GitHub Releases](https://github.com/dplcz/wespeak/releases) 下载预编译包：Windows (`.exe`，已默认内置实验性频道 VLAN 与官方签名 Wintun 0.14.1，**默认关闭**，可在设置页自行开关)、macOS `arm64` (`.app.zip`)、Linux `amd64` (`.tar.gz`)、Android `arm64` (`.apk`) 及三端 `ts3cli`。所有产物均附带 `SHA256SUMS.txt` 与 Ed25519 签名的 `latest.json`（`latest.json.sig`）。

#### 方式二：源码构建

1. 克隆仓库：
   ```sh
   git clone https://github.com/dplcz/wespeak.git
   cd wespeak
   ```
2. 运行或打包桌面端 GUI（`CGO_ENABLED=0`）：
   ```sh
   # 直接运行
   CGO_ENABLED=0 go run ./cmd/ts3gui

   # 各平台打包脚本
   pwsh -File scripts/build-windows.ps1          # Windows -> dist/WeSpeak.exe
   sh scripts/build-macos.sh arm64               # macOS   -> dist/WeSpeak.app
   sh scripts/build-linux.sh amd64               # Linux   -> dist/WeSpeak-linux-amd64.tar.gz
   ```
3. 构建交互式 CLI 或 Android APK：
   ```sh
   # 交互式 CLI
   CGO_ENABLED=0 go build -o ts3cli ./cmd/ts3cli

   # Android APK（支持 arm64 / arm / amd64）
   sh scripts/build-android.sh arm64
   ```
4. *（可选）* 本地构建带实验性频道 VLAN（L3 TUN）的 Windows 桌面版：
   ```powershell
   # 外置 wintun.dll 模式（仅开启 experimental_vlan，不嵌入驱动）
   pwsh -File scripts/build-windows.ps1 -EnableVLAN

   # 内嵌官方签名本地 wintun.dll（不会自动下载，也不会提交进 Git）
   pwsh -File scripts/build-windows.ps1 -WintunPath .\wintun.dll
   ```

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- USAGE EXAMPLES -->
## 使用指南

### 桌面端 GUI（`ts3gui`）

直接启动 `WeSpeak`，或使用 `-config-dir <路径>`（及环境变量 `TS3CLIENT_CONFIG_DIR`）覆盖配置目录。默认路径如下：

* **Windows**：`%APPDATA%\TeamSpeak\WeSpeak`
* **macOS**：`~/Library/Application Support/TeamSpeak/WeSpeak`
* **Linux**：`~/.config/TeamSpeak/WeSpeak`
* **Android**：`<filesDir>/TeamSpeak/WeSpeak`

常用操作：支持导入官方 `.ini` 身份或通过限时二维码同步至 Android；按 `Ctrl+K` 呼出快捷命令面板；在本地显式开启实验性 VLAN 后进入以 `_vlan` 结尾的频道即可自动加入并查看实时延迟/丢包浮层。

### 交互式终端（`ts3cli`）

```sh
# 离线管理（默认使用便携目录 <exe>/data 或 ~/.config/gots3client）
ts3cli devices
ts3cli identity import ./my_identity.ini -default
ts3cli bookmark add -name "开黑服" -host "ts.example.com:9987" -nick "Alice"

# 通过书签连接
ts3cli connect -bookmark "开黑服"
# 或直连服务器
ts3cli connect -addr "ts.example.com:9987" -nick "Alice" -channel "大厅"
```

连接后常用斜杠命令：`/tree`、`/join <id|name>`、`/say <内容>`、`/voice`、`/voice meter`、`/stats`、`/token <密钥>`、`/help`、`/quit`。

### 实验性频道 VLAN 工具（`ts3vlan`）

```sh
# 执行 Phase 0 服务器能力探测
CGO_ENABLED=0 go run ./cmd/ts3vlan probe -addr "ts.example.com:9987" -channel "game_vlan"

# 启动常驻 VLAN 节点并暴露 TCP/UDP 端口转发
CGO_ENABLED=0 go run ./cmd/ts3vlan on -addr "ts.example.com:9987" -channel "game_vlan" -nick "Host" -expose "tcp:25565:127.0.0.1:25565"
```

### 测试与代码生成

```sh
# 零 CGO 静态检查、单元测试、AST 与反射契约门禁
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# 桌面端离线验证 Android AAudio 音频转换（无需 NDK）
CGO_ENABLED=0 go test -count=1 -tags=aaudio_test -v -run '^TestAAudio' ./voice/audio

# 真实 TS3 服务器联调（先复制 .env.example 为 .env.local）
CGO_ENABLED=0 go test -tags=live -count=1 -v ./transport ./client ./service ./cmd/ts3cli

# 依据 tsdeclarations/ 幂等重新生成 protocol/ 与 book/
go generate ./...
```

_更多设计与细节请查阅项目文档：_
* [整体架构与里程碑计划 (`docs/DEVELOPMENT_PLAN.md`)](docs/DEVELOPMENT_PLAN.md)
* [原生桌面端设计文档 (`docs/M6_GUI_DESIGN.md`)](docs/M6_GUI_DESIGN.md)
* [实验性频道 VLAN 设计方案 (`docs/EXPERIMENTAL_CHANNEL_VLAN.md`)](docs/EXPERIMENTAL_CHANNEL_VLAN.md) · [P2P UDP 打洞 (`docs/EXPERIMENTAL_VLAN_P2P.md`)](docs/EXPERIMENTAL_VLAN_P2P.md) · [屏幕共享 (`docs/EXPERIMENTAL_SCREEN_SHARE.md`)](docs/EXPERIMENTAL_SCREEN_SHARE.md)
* [Android 平台接入方案 (`docs/ANDROID_INTEGRATION_PLAN.md`)](docs/ANDROID_INTEGRATION_PLAN.md) · [后台通话验收清单 (`docs/ANDROID_BACKGROUND_CALLS.md`)](docs/ANDROID_BACKGROUND_CALLS.md)
* [问题与需求追踪清单 (`docs/ISSUE_TRACKER.md`)](docs/ISSUE_TRACKER.md) · [Windows 蓝牙 A2DP 验证工具 (`bt_test/README.md`)](bt_test/README.md)

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- ROADMAP -->
## 路线图

- [x] 完整 TS3 3.1+ 加密 UDP 协议栈、声明驱动代码生成与固定官方根证书链校验
- [x] 纯 Go 实时语音引擎（`gopus`、`rnnoise-go`、可选 PBFDAF 软件 AEC、四端原生音频与手机蓝牙接收）
- [x] 跨端共享原生 GPU 桌面界面、Android 客户端（前台保活、二维码扫码导入）与交互式 CLI
- [x] 服务端 `HostMessage`/`HostBanner`/`HostButton`、安全 BBCode、头像与自定义图标、客户端数据库、离线消息及 Ed25519 签名更新器
- [x] 零分配包/加解密热路径（`TASK-012`）与实验性频道 VLAN（`FEAT-029`，GUI 与 `cmd/ts3vlan`）
- [x] Android 通话态音频路由一键快捷切换按钮（`FEAT-022`，待真机验证）
- [x] 头像、自定义图标与 BBCode 远程图片持久化磁盘 LRU 缓存（`FEAT-023`，待完整验证）
- [ ] 完整服务器/频道分组与权限矩阵管理界面（`FEAT-024`）
- [x] 补齐剩余社交与运维协议：投诉、临时密码、服务端日志查看、`bandelall` 与 `SendChatClosed`（`FEAT-026`，服务层接口，待实服验证）
- [x] `storage.SecretProtector` 主密码 AES-256-GCM 加密与迁移接口（`FEAT-027`，默认明文兼容，GUI 入口待接入）
- [x] `mygo v1.0.0-beta.16` 迁移（`TASK-006`，待四端实机验收）、`_ts3._udp` SRV 解析（`BUG-011`）与切网 UDP 会话无缝迁移（PR #41）
- [x] 实验性 VLAN P2P UDP 打洞（`FEAT-031`，默认关闭）与 Windows `_vlan` 频道屏幕共享（`FEAT-030`，含 `WVS1` 选择性 NACK 与弱网自愈，PR #42–#44，待真实弱网/混合拓扑验收）
- [ ] macOS Developer ID 签名公证（`TASK-003`）

完整待办事项与验证清单请见 [open issues](https://github.com/dplcz/wespeak/issues) 与 [`docs/ISSUE_TRACKER.md`](docs/ISSUE_TRACKER.md)。

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- CONTRIBUTING -->
## 参与贡献

欢迎提交 Issue 与 Pull Request 共同完善 WeSpeak。提交 PR 前请确认 `CGO_ENABLED=0 go vet ./...` 与 `CGO_ENABLED=0 go test -count=1 ./...` 全部通过。

1. Fork 本仓库
2. 创建特性分支（`git checkout -b feat/AmazingFeature`）
3. 提交更改（`git commit -m 'feat: add AmazingFeature'`）
4. 推送分支（`git push origin feat/AmazingFeature`）
5. 创建 Pull Request

### 主要贡献者：

<a href="https://github.com/dplcz/wespeak/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=dplcz/wespeak" alt="contrib.rocks image" />
</a>

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- LICENSE -->
## 开源协议

本项目基于 **MIT License** 开源，详见 [`LICENSE`](LICENSE)。

> **免责声明**：WeSpeak 为独立的开源 TeamSpeak 3 协议客户端实现，与 TeamSpeak Systems GmbH 无任何隶属、授权或官方关联。

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- CONTACT -->
## 联系方式

维护者：**dplcz** — [@dplcz](https://github.com/dplcz)

项目地址：[https://github.com/dplcz/wespeak](https://github.com/dplcz/wespeak) · [Issues](https://github.com/dplcz/wespeak/issues)

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- ACKNOWLEDGMENTS -->
## 致谢

* [ReSpeak/tsdeclarations](https://github.com/ReSpeak/tsdeclarations) — 驱动 `cmd/tsgen` 的机器可读 TeamSpeak 3 协议声明
* [egoist/mygo](https://github.com/egoist/mygo) — 纯 Go 原生桌面/Android GPU 界面、系统托盘、快捷键与移动构建工具链
* [thesyncim/gopus](https://github.com/thesyncim/gopus) — 纯 Go Opus 音频编解码器
* [VoiceBlender/rnnoise-go](https://github.com/VoiceBlender/rnnoise-go) — 纯 Go RNNoise 神经网络降噪实现
* [moutend/go-wca](https://github.com/moutend/go-wca) 与 [go-ole](https://github.com/go-ole/go-ole) — Windows WASAPI / COM 纯 Go 绑定
* [ebitengine/purego](https://github.com/ebitengine/purego) — 零 CGO 原生接口绑定（Core Audio、Audio Queue、Quartz、`libpulse`、X11）
* [godbus/dbus](https://github.com/godbus/dbus) — Linux BlueZ 系统总线与 Wayland `GlobalShortcuts` 门户集成
* [filippo.io/edwards25519](https://github.com/FiloSottile/edwards25519) — 纯 Go Edwards25519 椭圆曲线运算库
* [skip2/go-qrcode](https://github.com/skip2/go-qrcode) 与 [ZXing Android Embedded](https://github.com/journeyapps/zxing-android-embedded) — 跨端离线身份二维码同步
* [Wintun](https://www.wintun.net/) 与 [BlackHole 2ch](https://existential.audio/blackhole/) — 可选 Windows L3 虚拟网卡驱动与 macOS CI 虚拟声卡环回
* [Best-README-Template](https://github.com/othneildrew/Best-README-Template) — README 排版模板参考

<p align="right">(<a href="#readme-top">返回顶部</a>)</p>



<!-- MARKDOWN LINKS & IMAGES -->
[contributors-shield]: https://img.shields.io/github/contributors/dplcz/wespeak.svg?style=for-the-badge
[contributors-url]: https://github.com/dplcz/wespeak/graphs/contributors
[forks-shield]: https://img.shields.io/github/forks/dplcz/wespeak.svg?style=for-the-badge
[forks-url]: https://github.com/dplcz/wespeak/network/members
[stars-shield]: https://img.shields.io/github/stars/dplcz/wespeak.svg?style=for-the-badge
[stars-url]: https://github.com/dplcz/wespeak/stargazers
[issues-shield]: https://img.shields.io/github/issues/dplcz/wespeak.svg?style=for-the-badge
[issues-url]: https://github.com/dplcz/wespeak/issues
[license-shield]: https://img.shields.io/github/license/dplcz/wespeak.svg?style=for-the-badge
[license-url]: https://github.com/dplcz/wespeak/blob/main/LICENSE
[go-shield]: https://img.shields.io/github/go-mod/go-version/dplcz/wespeak?style=for-the-badge&logo=go&logoColor=white&color=00ADD8
[go-url]: https://go.dev/
[Go-badge]: https://img.shields.io/badge/Go-1.27+-00ADD8?style=for-the-badge&logo=go&logoColor=white
[mygo-badge]: https://img.shields.io/badge/mygo-Native%20GPU%20UI-1F6FEB?style=for-the-badge
[mygo-url]: https://github.com/egoist/mygo
[gopus-badge]: https://img.shields.io/badge/gopus-Pure%20Go%20Opus-2EA043?style=for-the-badge
[gopus-url]: https://github.com/thesyncim/gopus
[rnnoise-badge]: https://img.shields.io/badge/RNNoise-Neural%20NS-8957E5?style=for-the-badge
[rnnoise-url]: https://github.com/VoiceBlender/rnnoise-go
[purego-badge]: https://img.shields.io/badge/purego-Zero%20CGO%20FFI-D29922?style=for-the-badge
[purego-url]: https://github.com/ebitengine/purego
[wca-badge]: https://img.shields.io/badge/WASAPI-go--wca-0078D4?style=for-the-badge&logo=windows&logoColor=white
[wca-url]: https://github.com/moutend/go-wca
[dbus-badge]: https://img.shields.io/badge/D--Bus-BlueZ%20%26%20Wayland-4A4A55?style=for-the-badge&logo=linux&logoColor=white
[dbus-url]: https://github.com/godbus/dbus
