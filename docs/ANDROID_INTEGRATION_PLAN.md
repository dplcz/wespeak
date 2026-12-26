# WeSpeak Android 平台接入设计方案

> **文档状态**：Phase A1–A3 及诊断日志已合入 `main`（PR #12 / `3a48ef5`）并完成 Android 实机测试通过（2026-12-22）；通话态音频路由一键切换（`FEAT-022`）已于 PR #34 合入并随 `v0.2.4` 发布（待真机验收）；Phase A4 正式 Keystore 签名与多机型保活指南见 `TASK-011`  
> **适用基线**：`main`（`v0.2.4`，基于 `egoist/mygo v0.11.1` 加速路径；`mygo v1.0` 大版本升级已解耦至 `TASK-006`）  
> **目标平台**：Android 8.0+（`minSdk = 26`，主推 `arm64-v8a`，可选 `armeabi-v7a` / `x86_64`）  
> **核心策略**：复用 100% 现有纯 Go 协议/语音/状态/服务层，通过 `internal/gui/` 共享层 + `cmd/ts3android/` 薄入口 + `egoist/mygo` 移动端构建链，分阶段落地 AAudio 原生音频后端、薄 Kotlin 通话插件与触控 UI。

---

## 1. 背景与设计目标

WeSpeak 目前已完成 Windows、macOS、Linux 三端桌面架构与原生音频/热键隔离。受益于严格的单向分层设计（`protocol/` → `transport/` → `book/` → `voice/` → `client/` → `service/` → `cmd/ts3gui/`）与 `cmd/ts3gui/contract_test.go` 的 AST 零耦合门禁，项目向 Android 平台扩展具备极佳基础：

1. **核心协议与媒体管线 100% 纯 Go**：UDP 传输、握手加密、QuickLZ、状态镜像、`gopus`（Opus 编解码）、`rnnoise-go`（神经降噪）、自适应 Jitter Buffer 与多路混音器无需任何第三方 C 库交叉编译。
2. **平台相关逻辑已通过 `//go:build` 隔离**：`voice/audio/`、`voice/btaudio/`、`internal/gui/desktop/` 的桌面实现均已显式排除 `!android`，非支持平台自动编译回退至 stub。
3. **UI 框架原生支持移动端**：项目采用的 `github.com/egoist/mygo` 具备完整的 Android 打包链（Gradle Host + NDK `libmygo.so`）、`ui/mobile` 触控组件库及 `mygo-plugin.json` 原生 Kotlin 插件注入机制。

### 1.1 非目标（Non-Goals）
- 不支持 Android 8.0（API 26）以下系统（放弃过时的 OpenSL ES，统一基于 AAudio）。
- 不在 Android 端移植“手机蓝牙音频接收（A2DP Sink）”功能（该功能定位为将电脑模拟为手机蓝牙音箱）。
- 不破坏桌面端（Windows / macOS / Linux）继续保持 `CGO_ENABLED=0` 零 CGO 构建的现有工程约束。

---

## 2. 总体架构与模块复用评估

### 2.1 Android 运行时分层架构

```text
┌─────────────────────────────────────────────────────────────────────────┐
│                    Android Host (MyGo Gradle / Kotlin)                  │
│  MainActivity (SurfaceView / GPU 渲染)  │  wespeak_android 插件 (Kotlin) │
│  • 生命周期 / SafeArea / 软键盘 / 返回键 │  • ForegroundService (通话保活) │
│  • mygo.Native("wespeak_android") 桥接  │  • AudioManager 路由/焦点/来电  │
│  • Android 私有 filesDir 注入           │  • 运行时权限 (麦克风/通知/蓝牙)│
└──────────────────────────┬───────────────────────────┬──────────────────┘
                           │ JNI / libmygoapp.so       │ purego / NDK C API
                           ▼                           ▼
┌──────────────────────────────────────────┐  ┌───────────────────────────┐
│        表现层 (internal/gui 共享层)       │  │   voice/audio (Android)   │
│  • internal/gui/views/mobile/ (触控 UI)   │  │  • aaudio_android.go      │
│  • internal/gui/store/ (100% 复用状态层)  │  │  • 复用 audioqueue.go     │
│  • cmd/ts3android 屏蔽托盘/热键/自更新    │  │    (queueDriver + SPSC)   │
└──────────────────────────┬───────────────┘  └─────────────┬─────────────┘
                           │ 仅依赖 service/ DTO 与事件总线   │
                           ▼                                │
┌───────────────────────────────────────────────────────────┴─────────────┐
│                   service/ 门面层 (100% 复用，冻结契约)                   │
│  App │ Connection │ Channel │ Chat │ Voice │ Identity │ Bookmark │ Audio │
└──────────────────────────┬──────────────────────────────────────────────┘
                           ▼
┌─────────────────────────────────────────────────────────────────────────┐
│             核心纯 Go 层 (100% 复用，无平台改动)                          │
│  client/ │ book/ │ voice/codec (gopus) │ voice/pipeline (RNNoise/Mixer) │
│  transport/ │ protocol/ │ internal/ │ storage/ (复用 XDG_CONFIG_HOME)   │
└─────────────────────────────────────────────────────────────────────────┘
```

### 2.2 各包兼容性与改动矩阵

| 模块路径 | 当前状态 | Android 改造策略 | 改动量 |
| :--- | :--- | :--- | :---: |
| `protocol/` `transport/` `internal/` `book/` `client/` | 100% 纯 Go | **零改动**（仅需在网络切换回调时触发 `client` 现有重连入口） | 无 |
| `voice/codec/` `voice/pipeline/` | 100% 纯 Go（Opus / RNNoise / Jitter / Mixer） | **零改动**（运行期可按配置动态开关 RNNoise 以控制移动端功耗） | 极低 |
| `voice/audio/` | Win WASAPI / macOS CoreAudio / Linux `libpulse`；Android 走 `stub_other.go` | 新增 `aaudio_android.go` + 设备路由桥接，复用 `audioqueue.go` 与 `convert.go`，调整 `stub_other.go` 构建标签 | **高** |
| `voice/btaudio/` | 已含 `//go:build !windows && (!linux || android)` 占位 | **零改动**（保持 `Supported() == false`，UI 自动隐藏） | 无 |
| `storage/` | 默认 `<exe>/data`，回退 `os.UserConfigDir()` | **Phase A1 零改动**：MyGo Android 宿主在启动 Go 前已将 `HOME`/`XDG_CONFIG_HOME` 设为 `Context.filesDir`，`store.ResolveGUIConfigDir("")` 直接落入应用私有目录 | 无 |
| `service/` | 零 UI 依赖；`UpdateService` 已仅对 `windows-*` 启用自更新 | **零改动**：Android 下 `CanSelfUpdate` 默认为 `false`，保留版本检查与外部跳转下载页 | 无 |
| `internal/gui/store/` | 纯 Go `AppStore` + `EventBridge` + `GUIPrefs` | 复用 95%+，Phase A2/A3 增补移动端音频路由状态、通话前后台状态及隐藏桌面配置目录迁移 | 低 |
| `internal/gui/desktop/` | 托盘 / 全局热键 / 内存裁剪 | `holdkey_other.go` 已隔离；`cmd/ts3android/main.go` 不引入 `desktop` 包，仅桌面入口 `cmd/ts3gui` 挂载托盘与热键 | 无 |
| `internal/gui/views/` | 桌面 5 视图（三栏工作区 + 自定义标题栏） | Phase A1 先复用现有视图做横屏/平板冒烟；Phase A3 新增 `views/mobile/` 竖屏自适应布局（底部导航、触控 PTT、Sheet 详情栏、SafeArea） | **高** |
| 构建与插件层（新增） | 仅桌面脚本（`build-windows/macos/linux`） | Phase A1 已新增 `cmd/ts3android/`、`mygo.json`、`scripts/build-android.sh` 与 CI `android-build` Job；Phase A2 新增 `internal/androidvoice/` 插件（Kotlin + `mygo-plugin.json`） | **中** |

---

## 3. 核心技术方案详述

### 3.1 MyGo 框架升级与工程构建组织

#### 3.1.1 框架版本策略（与 `TASK-006` 解耦）
当前 `go.mod` 锁定 `github.com/egoist/mygo v0.11.1`，其已内置完整 Android Gradle 宿主（`minSdk=26`、`compileSdk/targetSdk=36`、AGP 8.13.2、16 KB 页对齐检查）、`mygo-plugin.json` 插件机制与 `ui/mobile` 触控组件。
- **加速路径（当前采用）**：Phase A1/A2 直接基于 `v0.11.1` 快速跑通 APK 打包、真机冒烟与 AAudio 通话，避免被桌面 UI 大重构阻塞。
- **远期升级（`TASK-006` 独立跟踪）**：`v1.0.0-beta.14+` 引入 Retained 树 UI 迁移，将在独立分支通过 `mygo migrate-ui -write` 完成桌面回归后合入，届时解锁 `mygo.PresentSheet`、`android.gradle.mirror` 及 1.0 阶段 Android 体验修复。

#### 3.1.2 构建入口与 `mygo.json` 配置
桌面端（`scripts/build-windows.ps1`、`build-macos.sh`、`build-linux.sh`）直接执行 `CGO_ENABLED=0 go build ./cmd/ts3gui`，而 MyGo 移动端构建命令 `mygo build -platform android/arm64 cmd/ts3android` 要求目录下包含 `package main` 与 `mygo.json`，并会自动调用 Android NDK clang 以 **`CGO_ENABLED=1`** 编译 `libmygoapp.so` 再经 Gradle 打包 APK/AAB。

项目已落地 **共享 `internal/gui/` + 双薄入口** 结构：
```text
internal/
└── gui/                    # 桌面与 Android 共享的 components / desktop / sounds / store / theme / views
cmd/
├── ts3gui/                 # 桌面入口（保持现有 build-windows/macos/linux.sh 与 AST 契约测试）
│   ├── main.go
│   └── contract_test.go
└── ts3android/             # Android 专属薄入口（包含 mygo.json、assets/icon.png 与 main.go）
    ├── mygo.json
    ├── assets/icon.png     # 由 cmd/ts3gui/winres/gen_icon.go 生成（Phase A4 再补自适应图标前景）
    └── main.go             # 复用 store.ResolveGUIConfigDir("")，接入移动端生命周期与文件导入
```

`cmd/ts3android/mygo.json`（适配 `v0.11.1` schema）：
```json
{
  "name": "WeSpeak",
  "slug": "wespeak",
  "identifier": "io.github.dplcz.wespeak",
  "version": "0.2.0",
  "icon": "assets/icon.png",
  "android": {
    "abis": ["arm64"],
    "splash": "#111318"
  }
}
```
> **说明**：
> - `identifier` 与 `scripts/build-macos.sh` 中的 `io.github.dplcz.wespeak` 保持一致；上方 `"version": "0.2.0"` 为仓库默认静态值，发布构建由 `scripts/build-android.sh` 通过 `VERSION`（如 `v0.2.4`）覆盖注入。
> - `mygo v0.11.1` 的 `android` 配置段不含 `gradle.mirror` / `gradle.networkTimeout`（相关字段随 `TASK-006` 升级后可用）；`android.adaptiveIcon` 将在 Phase A4 补齐 432×432+（含 72/108 安全区）前景图后启用。
> - 发布阶段可按需扩展 `"abis": ["arm64", "arm"]` 或输出 AAB（Google Play）与单 ABI APK（GitHub Release 直装）。

---

### 3.2 原生音频后端设计（`voice/audio/`）

#### 3.2.1 复用现有 `queueDriver` 抽象
`voice/audio/audioqueue.go` 已经沉淀出平台无关的队列引擎：
```go
type queueDriver interface {
    wait() error
    recycle(*queueStream) error
    wake()
    dispose() error
}
```
`queueStream` 内置了零锁 SPSC `Float32Ring`、帧长对齐（自动适配硬件周期与 20ms / 960 样本 Opus 帧差异）、`Overruns`/`Underflows` 统计及 `OnDeviceLost` 设备失效回调。Android 后端直接实现 `queueDriver`，即可复用全部单测验证过的缓冲与关闭同步逻辑。

#### 3.2.2 AAudio 调用方式选型：阻塞式读写 vs 数据回调
Android NDK 的 `libaaudio.so`（API 26+）提供两种 I/O 模式：

| 方案 | 机制 | 优势 | 风险与评估 |
| :--- | :--- | :--- | :--- |
| **方案 A（推荐）：独立 Worker 线程 + 阻塞式 `AAudioStream_read` / `write`** | 通过 `purego.Dlopen("libaaudio.so")` 或轻量 CGO `<aaudio/AAudio.h>`，在 `queueDriver` 的 goroutine（配合 `runtime.LockOSThread()`）中循环执行阻塞读写 | 1. **彻底规避 Go GC 停顿卡死系统 RT 音频回调线程**；<br>2. 与现有 `queueDriver`（`wait`/`recycle`/`wake`）生命周期天然匹配；<br>3. 无需编写复杂 C 侧无锁环形队列 | 理论延迟比纯 C Callback 高约 1 个 burst（约 4~10ms），对 VoIP 语音通话完全可接受 |
| **方案 B：C 侧 `DataCallback` + C 无锁环缓冲** | 用 CGO 编写 C 回调读写固定共享缓冲，Go 侧通过 `eventfd` 轮询 | 最低端到端延迟 | 引入 C 源码与手工内存管理，增加维护和并发排障成本 |

**结论**：一期锁定 **方案 A**。考虑到 Android 打包本身已由 MyGo 启用 `CGO_ENABLED=1` 与 NDK clang，优先使用 **最小 CGO 封装 `<aaudio/AAudio.h>`**（或 `purego` 绑定 `libaaudio.so`）调用阻塞式 `AAudioStream_read` / `AAudioStream_write`，并设置合理超时（如 `100ms`），以便 `Close()` 时通过 `wake()` / 状态标志迅速退出，避免线程永久阻塞。

#### 3.2.3 VoIP 关键流配置（解决外放回声啸叫）
移动端最常见的问题是扬声器外放导致对方听到强烈回声。在构建 `AAudioStreamBuilder` 时，**必须**配置以下参数以激活 Android 音频 HAL 的硬件回声消除（AEC）：

| 参数项 | 采集流（Capture） | 播放流（Playback） | 作用说明 |
| :--- | :--- | :--- | :--- |
| `Direction` | `AAUDIO_DIRECTION_INPUT` | `AAUDIO_DIRECTION_OUTPUT` | 区分录放方向 |
| `SampleRate` | `48000` | `48000` | 与 `gopus` / `RNNoise` 全链路 48kHz 对齐（若设备强制返回其他采样率如蓝牙 SCO 8k/16k，由 `convert.go` 重采样） |
| `ChannelCount` | `1`（单声道） | `2`（立体声，失败回退 `1`） | 匹配 TS3 语音上行单声道、下行立体声混音 |
| `Format` | 优先 `PCM_FLOAT`，回退 `PCM_I16` | 优先 `PCM_FLOAT`，回退 `PCM_I16` | 低端机型兼容性兜底 |
| `SharingMode` | `AAUDIO_SHARING_MODE_SHARED` | `AAUDIO_SHARING_MODE_SHARED` | 避免独占失败影响系统通知与其他应用 |
| `PerformanceMode` | `AAUDIO_PERFORMANCE_MODE_LOW_LATENCY` | `AAUDIO_PERFORMANCE_MODE_LOW_LATENCY` | 启用低延迟通路；若打开失败自动回退 `NONE` |
| `Usage` / `ContentType` | — | `USAGE_VOICE_COMMUNICATION` + `CONTENT_TYPE_SPEECH` | **核心**：归入通话音量轨，供硬件 AEC 参考回声信号 |
| `InputPreset` | `AAUDIO_INPUT_PRESET_VOICE_COMMUNICATION` | — | **核心**：激活系统硬件 AEC、NS 与语音增益 |
| `DeviceId` | `AAUDIO_UNSPECIFIED` 或路由指定 ID | `AAUDIO_UNSPECIFIED` 或路由指定 ID | 配合 `AudioManager` 路由切换 |

#### 3.2.4 断流恢复与权限错误映射
- 每次 `AAudioStream_read` / `write` 返回 `AAUDIO_ERROR_DISCONNECTED`（耳机插拔、蓝牙断开、来电抢占）时，`queueDriver` 返回错误触发 `ErrDeviceInvalidated`，自动走 `voice.Engine` 已实现的防重入设备恢复流程。
- `OpenCapture` 打开前先通过 Kotlin 插件校验 `RECORD_AUDIO` 权限；未授权时返回包装后的 `audio.ErrMicrophonePermission`，自动透传为 `service.ErrCodeMicrophonePermission`（已在 `service/errors.go` 定义），保持“无麦克风权限时仍可只听不说”的降级行为（对齐 `TestMicrophonePermissionKeepsPlayback`）。

#### 3.2.5 构建标签调整
新增文件：
- `voice/audio/aaudio_android.go`（`//go:build android`）
- `voice/audio/devices_android.go`（`//go:build android`）

同步更新 `voice/audio/stub_other.go`（当前为 `//go:build !windows && (!darwin || ios) && (!linux || android || (!amd64 && !arm64))`，Phase A2 改为显式排除 `android`）：
```go
//go:build !windows && (!darwin || ios) && (!linux || (!amd64 && !arm64)) && !android
```

---

### 3.3 原生 Android 系统插件设计（`internal/androidvoice/`）

利用 `egoist/mygo` 的 `mygo-plugin.json` 插件机制，在仓库内维护一个轻量原生插件包（例如 `internal/androidvoice/`），在 Android 构建时自动合并 Kotlin 代码、权限与 `AndroidManifest.xml` 组件声明，**无需手工维护脱离版本的 Android Studio 工程**。

#### 3.3.1 插件清单 `internal/androidvoice/mygo-plugin.json`
```json
{
  "mobile": {
    "id": "wespeak_android",
    "android": {
      "sources": ["android/*.kt"],
      "class": "WeSpeakAndroidPlugin",
      "permissions": [
        "INTERNET",
        "ACCESS_NETWORK_STATE",
        "RECORD_AUDIO",
        "MODIFY_AUDIO_SETTINGS",
        "BLUETOOTH_CONNECT",
        "FOREGROUND_SERVICE",
        "FOREGROUND_SERVICE_MICROPHONE",
        "FOREGROUND_SERVICE_MEDIA_PLAYBACK",
        "POST_NOTIFICATIONS",
        "WAKE_LOCK"
      ],
      "application": [
        "<service android:name=\"dev.mygo.WeSpeakCallService\" android:foregroundServiceType=\"microphone|mediaPlayback\" android:exported=\"false\" />",
        "<receiver android:name=\"dev.mygo.WeSpeakCallActionReceiver\" android:exported=\"false\" />"
      ]
    }
  }
}
```
> **Android 14+ 合规注意**：当麦克风尚未授权（只听不说）启动前台服务时，仅传 `ServiceInfo.FOREGROUND_SERVICE_TYPE_MEDIA_PLAYBACK`；麦克风已授权且开启采集时再包含 `FOREGROUND_SERVICE_TYPE_MICROPHONE`，防止 Android 14+ 抛出 `SecurityException`。

#### 3.3.2 插件核心职责（Go ↔ Kotlin JSON 桥接）

| 能力域 | Go 调用方法 (`mygo.Native("wespeak_android")`) | Kotlin 侧实现要点 | 回传事件 (`PluginHost.emit`) |
| :--- | :--- | :--- | :--- |
| **私有目录（可选）** | `getAppPaths` | MyGo 宿主默认已通过 `XDG_CONFIG_HOME`/`XDG_CACHE_HOME` 注入 `filesDir`/`cacheDir`，仅当需自定义路径或调试展示时可选提供 | — |
| **权限检查/请求** | `ensureMicPermission` / `ensureNotificationPermission` | 优先结合 `mygo/plugins/permissionflow` 弹窗请求，拒绝时可引导跳转应用详情页 | `permissionResult` |
| **前台通话保活** | `startCallService(server, channel, muted)`<br>`updateCallService(...)`<br>`stopCallService()` | 启动 `WeSpeakCallService` 前台服务 + 常驻通知栏（显示频道名与「静音/挂断」按钮）+ 申请 `PARTIAL_WAKE_LOCK`（可选配置） | `callAction`（`toggleMute` / `disconnect`） |
| **通话音频模式与焦点** | `enterCommunicationMode()`<br>`leaveCommunicationMode()` | 设置 `AudioManager.mode = MODE_IN_COMMUNICATION`；通过 `AudioFocusRequest` 申请 `AUDIOFOCUS_GAIN`（`USAGE_VOICE_COMMUNICATION`） | `audioFocus`（`loss` / `transient` / `duck` / `gain`） |
| **音频路由枚举与切换** | `listAudioRoutes()`<br>`setAudioRoute(routeId)` | API 31+ 使用 `availableCommunicationDevices` + `setCommunicationDevice`；API 26–30 兼容 `isSpeakerphoneOn` + `startBluetoothSco`；监听 `AudioDeviceCallback` | `routesChanged`（实时通知 `AudioDeviceService` 刷新） |
| **网络切换感知** | 自动监听（服务启动时注册） | 注册 `ConnectivityManager.NetworkCallback` 监听默认网络变更（Wi-Fi ↔ 蜂窝） | `networkChanged`（触发快速重连探测） |
| **外部安装/打开** | `openURL`（复用 `mygo.Shell.OpenExternal`） | 跳转 GitHub Release 页面下载新版 APK | — |

#### 3.3.3 音频焦点中断策略
- 收到 `audioFocus: transient`（如系统来电、微信语音）：自动暂停 AAudio 采集与播放（或标记临时静音），保持 TS3 信令连接不断开。
- 收到 `audioFocus: gain`：自动恢复之前状态（用户主动闭麦的保持闭麦）。
- 收到 `routesChanged` 且当前输出设备被拔出（有线/蓝牙耳机断开）：按用户设置自动切回听筒或扬声器，并由 `voice.Engine` 重建流。

---

### 3.4 存储持久化、自更新与桌面能力隔离

#### 3.4.1 本地持久化目录（`storage/` 与 `store/`）
- **实测结论（`mygo v0.11.1`）**：MyGo Android 宿主 `HostImpl.kt` 在启动 `libmygoapp.so` 前已自动将 `HOME` 与 `XDG_CONFIG_HOME` 设置为 `Context.filesDir.absolutePath`（`XDG_CACHE_HOME`/`TMPDIR` 设为 `cacheDir`），而 Go 标准库 `os.UserConfigDir()` 在 Android 下会直接读取 `XDG_CONFIG_HOME`。
- **落地方案**：
  1. `cmd/ts3android/main.go` 直接复用 `store.ResolveGUIConfigDir("")`，无需任何 Kotlin 插件即可自动解析到应用私有持久化目录（`<filesDir>/TeamSpeak/WeSpeak`）并传给 `service.NewApp`。
  2. Phase A3 在 `internal/gui/views/settings_view.go` 中隐藏桌面专属的「更改数据目录并重启」「打开数据文件夹」按钮（Phase A1 中 `OpenDirDialog` / `OpenFolder` / `Relaunch*` 回调已留空防误触）。
  3. 身份导入导出：Android 端 `mygo.Dialog.Open` 会返回可读的临时拷贝，Phase A1 已直接打通 `.ini` 身份导入；而 `mygo.Dialog.Save` 在 Android 下仅返回缓存临时路径而非系统保存弹窗，故 Phase A1 故意将 `SaveFileDialog` 留空，待 Phase A3 改用 `mygo.Dialog.SaveData` / `SaveCopy` 接入系统文档导出。

#### 3.4.2 应用更新与进程生命周期
- `latest.json` 中的 `android-arm64` 记录发布 APK 的名称、大小和 SHA-256。`service/update_install.go` 仅允许支持的桌面安装形式原地更新。Android 的 `CanSelfUpdate` 保持为 `false`，客户端拒绝使用桌面下载和替换接口。
- UI 层展示新版本日志并提供「前往下载页」按钮，点击后调用 `mygo.Shell.OpenExternal` 跳转系统浏览器下载新版 APK。
- 桌面专属的 `cleanupStaleUpdateFiles()`、`waitForParentExit()`、`RelaunchWithConfigDir`、`RelaunchAfterUpdate` 仅保留在 `cmd/ts3gui/`，Android 入口 `cmd/ts3android/main.go` 完全隔离不引用。

#### 3.4.3 桌面专属能力裁剪清单
- **系统托盘（`internal/gui/desktop/tray.go`）**：Android 无系统托盘，Phase A2 替换为 `WeSpeakCallService` 常驻通知栏；`cmd/ts3android` 不导入 `desktop` 包。
- **全局热键与按住说话（`internal/gui/desktop/shortcuts.go` / `holdkey_*.go`）**：Android 不使用 `mygo.GlobalShortcut` 和物理鼠标侧键；Phase A3 语音发送模式提供 **自动检测（VAD）/ 触控按住说话（PTT）/ 自由麦**。
- **自定义窗口标题栏与窗口尺寸记忆**：Android 全屏沉浸式运行，不保存窗口宽高；Phase A3 移动端视图移除桌面窗口控制按钮。

---

### 3.5 移动端 UI 与交互设计（基于 `egoist/mygo/ui/mobile`）

保持 `internal/gui/store/`（`AppStore`、`SessionState`、`EventBridge`、`AudioLevelSignal`）100% 跨端复用，在 `internal/gui/views/` 下新增移动端布局分支（`runtime.GOOS == "android"` 或紧凑视口宽度 `< 640dp` 触发）。

#### 3.5.1 页面信息架构（从桌面三栏转为移动端底部 Tab）

| 底部 Tab | 对应桌面视图 | 移动端交互适配要点 |
| :--- | :--- | :--- |
| **1. 频道（通话）** | `workspace_view` 左侧频道树 + 底部语音底座 | • 全宽频道树，节点最小触控高度 `44dp`；<br>• 点击频道进入/展开，长按频道或成员弹出 `ui/mobile.ActionSheet`（替代桌面右键菜单：加入频道、戳一戳、单用户音量滑块、私聊、静音）；<br>• 顶部导航栏展示服务器名、网络延迟胶囊（点击弹出 `Sheet` 查看丢包/码率曲线）与断开按钮；<br>• 底部常驻 **移动端语音底座**：闭麦、闭耳、**音频输出路由切换（听筒/扬声器/蓝牙）**、触控按住说话大按钮（PTT 模式下展开）。 |
| **2. 聊天** | `workspace_view` 中间多标签聊天舞台 | • 顶部胶囊切换「服务器 / 频道 / 私聊」标签；<br>• 消息列表支持惯性滚动与未读角标；<br>• 底部输入框跟随软键盘 Inset 自动上抬。 |
| **3. 书签** | `bookmarks_view` + 未连接欢迎页 | • 单列卡片流，突出“快速连接”与“常用书签一键连接”；<br>• 编辑书签/快速连接表单以 `mygo.PresentSheet` 或二级页面呈现。 |
| **4. 设置** | `audio_view` + `identities_view` + `settings_view` | • 分组列表入口：**音频与试麦**、**身份管理（含 `.ini` 导入）**、**外观与提示音**、**后台保活指引**、**版本与更新**；<br>• 自动隐藏桌面专属项（快捷键录制、托盘、数据目录切换、手机蓝牙音频接收）。 |

#### 3.5.2 移动端关键体验细节
- **安全区与全面屏适配**：顶栏、底栏与悬浮按钮全面接入 `ui/mobile` 安全区（`SafeArea`），正确避让刘海屏、挖孔屏与底部手势条。
- **系统返回键行为**：拦截 Android 返回事件——优先关闭弹窗/Sheet → 退出二级设置页 → 从聊天/书签/设置切回通话主 Tab → 在通话中按返回键将应用退至后台（保持前台服务通话不断），而非退出进程。
- **息屏/后台渲染降载**：当 Activity 进入后台（`OnBackground` / 不可见）时，挂起 `AudioLevelSignal` 20Hz UI 重绘与非必要布局刷新，仅保留后台音频引擎与网络事件状态同步，显著降低发热与耗电。

---

## 4. 性能、功耗与稳定性专项考量

1. **纯 Go RNNoise 功耗控制**：
   - 在中低端 ARM64 手机上，需实测 48kHz / 10ms 帧纯 Go RNNoise 的 CPU 占用率与温升。
   - 由于 AAudio `VOICE_COMMUNICATION` 已自带系统硬件降噪与 AEC，Android 端提供降噪模式选项：
     - **系统原生（推荐/默认）**：依赖硬件 AEC + NS，CPU 占用极低；
     - **WeSpeak 神经降噪（RNNoise）**：在嘈杂环境下手动开启。
2. **身份安全等级挖矿限流**：
   - `storage/identity.go` 中的异步挖矿在手机端易引发高温降频。Android 端限制默认并发数为 `max(1, runtime.NumCPU()/2)`，并在目标等级 `>= 25` 时弹出耗时与耗电提示，推荐通过 `.ini` 从桌面导入高安全等级身份。
3. **音频帧零分配保障**：
   - `aaudio_android.go` 复用 `queueStream` 预分配的 `[]float32` 缓冲，禁止在实时读写循环中做堆分配，最大限度降低 GC 频率。
4. **蓝牙耳机兼容（HFP/SCO vs A2DP）**：
   - 开启双向通话（`MODE_IN_COMMUNICATION`）连接经典蓝牙耳机时，系统可能切至 8kHz/16kHz SCO 模式。AAudio 采集/播放流打开后需读取 `AAudioStream_getSampleRate()` 实际生效采样率，若非 48kHz 则自动启用 `voice/audio/convert.go` 流式重采样器。

---

## 5. 分阶段实施路线图（Milestones）

### Phase A1：构建链打通与最小可运行 APK（已完成）
- **任务清单**：
  1. [x] 保持 `github.com/egoist/mygo v0.11.1` 加速路径（与 `TASK-006` 大版本迁移解耦），回归桌面三端交叉编译与全部 GUI 单测。
  2. [x] 将 `cmd/ts3gui/internal/` 上移为共享包 `internal/gui/`，更新 `cmd/ts3gui/contract_test.go` AST 契约门禁覆盖 `cmd/ts3gui`、`cmd/ts3android` 与 `internal/gui`。
  3. [x] 新增零 Kotlin 插件的 `cmd/ts3android/`（`main.go`、`mygo.json`、`assets/icon.png`）、`scripts/build-android.sh` 以及 `.github/workflows/ci.yml` 中的 `android-build` Job（提前打通 CI APK 产物构建）。
- **验收标准**：
  - `android-build` CI（或本地 `sh scripts/build-android.sh arm64`）成功产出 `wespeak-*.apk`。
  - 真机/平板模拟器（Phase A3 前建议横屏或宽视口）安装后可创建/导入 `.ini` 身份、保存书签、连接真实 TS3 服务器、浏览频道树与收发文本消息，重启后数据持久化正常。

### Phase A2：AAudio 音频引擎与后台通话保活（已完成，2026-12-22 实机通过）
- **任务清单**：
  1. [x] 实现 `voice/audio/aaudio_android.go`（`queueDriver` 阻塞式读写、硬件 AEC 参数、降级回退、`ErrDeviceInvalidated` / `ErrMicrophonePermission` 映射）与 `devices_android.go`。
  2. [x] 完善 `internal/androidvoice` Kotlin 插件：`RECORD_AUDIO` / `POST_NOTIFICATIONS` 动态权限、`WeSpeakCallService` 前台服务与通知栏控制、`AudioManager` 通信模式/音频焦点/路由切换（听筒/扬声器/蓝牙）与网络切换回调。
  3. [x] 补充 `voice/audio` 离线单测与真机双向语音联调。
- **验收标准**：
  - 离线试麦与连麦语音清晰，外放模式无明显回声啸叫。
  - 拒接麦克风权限后可正常收听他人语音且弹出友好指引。
  - 切后台及锁屏 **30 分钟以上** 通话不断流；系统来电自动静音暂停，挂断后恢复；插拔耳机/切蓝牙耳机无崩溃、自动恢复通路。

### Phase A3：移动端 UI 与触控交互重构（已完成，2026-12-22 实机通过）
- **任务清单**：
  1. [x] 基于 `egoist/mygo/ui/mobile` 实现 `views/mobile/`：底部 4-Tab、SafeArea 适配、大触控频道树、`ActionSheet` 长按菜单、`PresentSheet` 详情与网络诊断面板。
  2. [x] 实现移动端语音底座：一键路由切换（听筒/扬声器/蓝牙）与触控按住说话（PTT）按钮。
  3. [x] 适配软键盘抬升、系统返回手势、`.ini` 身份文件选择器导入与息屏后台渲染暂停。
- **验收标准**：
  - 在 1080×2400（常规竖屏）、小屏与全面屏设备上无文字裁切、无横向溢出、单手操作顺畅。
  - `cmd/ts3gui/contract_test.go` AST 架构门禁持续保持全绿。

### Phase A4：CI 自动化、签名发布与机型兼容验收（CI/发布已接入，正式签名与指南见 `TASK-011`）
- **任务清单**：
  1. [x] 在 `.github/workflows/ci.yml` 增加 `android-build` Job（配置 JDK / Android SDK / NDK 缓存，执行 `GOOS=android GOARCH=arm64 go vet ./...` 交叉检查与 APK 构建）；并在 `.github/workflows/release.yml` 纳入 `build-android` 自动发布 APK。
  2. [x] 将最终 APK 纳入四端签名清单，在 CI 中使用一次性密钥检查签名流程和错误证书拒绝。
  3. [ ] 由发布维护者配置正式 Keystore、固定证书指纹，验证正式发布及后续覆盖安装。
  4. [ ] 按[后台通话设置与验收](ANDROID_BACKGROUND_CALLS.md)逐项记录原生 Android、MIUI、HyperOS、ColorOS 和 HarmonyOS 兼容层的实测结果。

#### 正式 APK 签名配置

普通 CI 只对临时副本执行签名测试，上传的仍是原始开发包。仅 `release.yml` 的打包步骤读取发布凭据，构建步骤无需接触密钥。维护者需保管长期使用的签名密钥及其离线备份。不要将密钥、密码或其 Base64 文本提交至仓库。

| GitHub Actions 配置 | 类型 | 内容 |
| --- | --- | --- |
| `ANDROID_RELEASE_CERT_SHA256` | Variable | 用可信渠道核对的发布证书 SHA-256，64 位十六进制，可含冒号。使用 `keytool -list -v -keystore <文件> -alias <别名>` 查看证书。 |
| `ANDROID_KEYSTORE_BASE64` | Secret | Keystore 文件的单行 Base64 编码。 |
| `ANDROID_KEYSTORE_PASSWORD` | Secret | 密钥库密码。 |
| `ANDROID_KEY_ALIAS` | Secret | 发布密钥别名。 |
| `ANDROID_KEY_PASSWORD` | Secret | 该别名的私钥密码。若与库密码相同仍需配置。 |

五项全未配置时保留既有调试签名流程，输出警告并在发布说明中标注。设置任意一项即要求完整配置。启用正式签名后请保留证书指纹变量，即使密钥临时不可用也能阻止退回调试签名。使用 SDK Build Tools 36.0.0 的 [apksigner](https://developer.android.com/tools/apksigner) 重签并验证 APK，仅当唯一签名证书的指纹一致时才上传。配置缺失、签名失败或证书不符均会中止发布。

首次切换证书前，请导出身份并备份配置。签名不兼容时需卸载旧版，卸载会清除应用私有数据。后续测试需验证同一发布证书的新版可覆盖安装，且身份与书签保留。发布后比对实际下载 APK 的 SHA-256 与 `latest.json` 中的 `android-arm64` 条目，并用 `apksigner verify --verbose --print-certs` 复核证书。

#### Phase A4 验收标准

- 正式发布附带经固定证书签名的 `WeSpeak-<version>-android-arm64.apk` 及校验和。
- 主流机型前后台通话、蓝牙耳机、Wi-Fi↔5G 切换均通过真机验收清单。

---

## 6. 风险登记与应对策略

| 风险项 | 严重度 | 影响 | 缓解与应对策略 |
| :--- | :---: | :--- | :--- |
| `egoist/mygo` 从 `v0.11.1` 升级至 `v1.0.0-beta.14+` 存在 UI API 变更 | 中 | 现有桌面视图编译报错或布局回归 | 独立 PR 完成升级与 `uimigrate` 迁移，全量跑通 Windows/macOS/Linux CI 与离线渲染单测后再启动 Android 开发 |
| 国产定制 ROM（MIUI/ColorOS 等）激进后台杀进程 | 高 | 锁屏 5~10 分钟后断网或麦克风静默 | 必须使用 `microphone\|mediaPlayback` 前台服务 + 持久通知；在设置页提供一键跳转“忽略电池优化”系统设置指引 |
| 蓝牙耳机 SCO 模式强制 8k/16kHz 采样率或切路由丢流 | 高 | 蓝牙通话变声、无声或卡死 | AAudio 打开后回读实际硬件采样率动态挂载 `convert.go` 重采样；路由变更主动触发 `ErrDeviceInvalidated` 由 `voice.Engine` 重建流 |
| 部分旧机型 AAudio `LOW_LATENCY` 模式异常（静音/杂音/断流） | 中 | 特定机型无法正常收发语音 | 打开流失败或连续超时自动降级至 `AAUDIO_PERFORMANCE_MODE_NONE`；在音频设置中提供“低延迟模式”开关供用户手动切换 |
| 桌面端零 CGO 约束被意外破坏 | 中 | 桌面端交叉编译回归失败 | 严格将 Android 专属 CGO/插件代码隔离在 `//go:build android` 文件与 `cmd/ts3android/` 中，桌面 CI 继续强制 `CGO_ENABLED=0` |

---

## 7. 验证与测试矩阵

| 层级 | 测试方式 | 覆盖范围 | 执行环境 |
| :--- | :--- | :--- | :--- |
| **静态与交叉编译门禁** | `GOOS=android GOARCH=arm64` 编译检查 + AST 契约单测 | 确保非 Android 代码不误引用桌面依赖、`service/` 零 UI 耦合 | GitHub Actions Linux CI |
| **队列与协议离线单测** | `go test ./protocol/... ./transport/... ./voice/... ./service/...` | 编解码、RNNoise、Jitter、`queueStream` 帧对齐、错误码映射 | GitHub Actions Linux CI |
| **APK 构建冒烟** | `mygo build -platform android cmd/ts3android` | 验证 `mygo-plugin.json` 合并、Kotlin 编译、NDK `libmygo.so` 与 Manifest 权限声明 | GitHub Actions Linux CI |
| **真机端到端验收** | 真机安装 APK 连接真实 TS3 服务器 | 首次权限弹窗、只听不说降级、外放 AEC 无啸叫、听筒/扬声器/蓝牙切换、来电中断恢复、锁屏 30 分钟长连、Wi-Fi↔5G 切换、`.ini` 身份导入 | Android 真机矩阵（API 26–35） |
