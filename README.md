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
    Pure-Go Core · Zero-CGO Desktop · Zero-WebView Modern TeamSpeak 3 Client
    <br />
    English · <a href="README_zh.md"><strong>简体中文</strong></a>
    <br />
    <br />
    <a href="docs/DEVELOPMENT_PLAN.md"><strong>Explore the docs »</strong></a>
    <br />
    <br />
    <a href="https://github.com/dplcz/wespeak/releases">Latest Release</a>
    &middot;
    <a href="https://github.com/dplcz/wespeak/issues/new?labels=bug">Report Bug</a>
    &middot;
    <a href="https://github.com/dplcz/wespeak/issues/new?labels=enhancement">Request Feature</a>
  </p>
</div>



<!-- TABLE OF CONTENTS -->
<details>
  <summary>Table of Contents</summary>
  <ol>
    <li>
      <a href="#about-the-project">About The Project</a>
      <ul>
        <li><a href="#why-wespeak">Why WeSpeak</a></li>
        <li><a href="#core-features">Core Features</a></li>
        <li><a href="#architecture">Architecture</a></li>
        <li><a href="#platform-support">Platform Support</a></li>
        <li><a href="#built-with">Built With</a></li>
      </ul>
    </li>
    <li>
      <a href="#getting-started">Getting Started</a>
      <ul>
        <li><a href="#prerequisites">Prerequisites</a></li>
        <li><a href="#installation">Installation</a></li>
      </ul>
    </li>
    <li><a href="#usage">Usage</a></li>
    <li><a href="#roadmap">Roadmap</a></li>
    <li><a href="#contributing">Contributing</a></li>
    <li><a href="#license">License</a></li>
    <li><a href="#contact">Contact</a></li>
    <li><a href="#acknowledgments">Acknowledgments</a></li>
  </ol>
</details>



<!-- ABOUT THE PROJECT -->
## About The Project

**WeSpeak** is an independent, open-source **TeamSpeak 3 (TS3 3.x)** client engineered from scratch around a pure-Go core. It delivers a native GPU desktop app (`Windows`, `macOS`, `Linux`) built with **`CGO_ENABLED=0`** and zero WebView, a native **Android** companion app sharing the same core and UI layer, and a full-featured interactive **CLI** — including an experimental zero-extra-port **Channel VLAN**.

> **UI Language Note**: CLI commands, documentation, and source code are in English; desktop/Android GUI labels are currently in Simplified Chinese.

### Why WeSpeak

* **Zero-CGO Desktop & Zero WebView**: Compiles to a single native binary with no C/C++ compiler, no `libopus`, and no embedded browser engine.
* **Verified Low Memory Footprint**: Uses **29%–43% less physical RAM** while active and **92% less in the system tray** compared to the official Windows C++ Qt client (`ts3client_win64`), with Go runtime committed memory staying at ~20–23 MB.
* **Zero-Alloc Hot Paths**: Zero-allocation packet header encode/parse (`0 B/op`), pooled AES-128-EAX encryption (`1 alloc/op`), and zero-heap-allocation 48 kHz RNNoise (~80 µs/frame) and dual-filter PBFDAF AEC audio pipelines.
* **Enforced Clean Architecture**: Reflection contract tests (`service/contract_test.go`) and AST import/copy guards (`cmd/ts3gui/contract_test.go`, `cmd/ts3cli/commands_test.go`) keep presentation strictly isolated behind 11 JSON-DTO services, with deterministic spec-driven codegen (`cmd/tsgen`).
* **Hardened Security & Deterministic CI**: Pinned official `TS3RootLicenseKey` ECQV chain verification, Ed25519-signed releases, SSRF-hardened BBCode image fetching, an in-repo pure-Go TS3 3.1+ mock server (`internal/ts3mock`), and real virtual-audio CI loopbacks (BlackHole 2ch, PulseAudio, PipeWire).

| Stage (Windows x64) | Official `ts3client_win64` (`WorkingSet` / `Private`) | WeSpeak `ts3gui` (`WorkingSet` / `Private`) | Physical RAM Delta |
| :--- | :---: | :---: | :---: |
| **Welcome Screen** | `135.5 MB` / `131.9 MB` | **`77.2 MB`** / `123.8 MB` | **-43%** |
| **Connected Idle** | `135.5 MB` / `131.9 MB` | **`94.6 MB`** / `135.3 MB` | **-30%** |
| **Active Speaking** | `135.5 MB` / `131.9 MB` | **`96.3 MB`** / `135.9 MB` | **-29%** |
| **Minimized to Tray** | `135.5 MB` / `132.0 MB` | **`10.6 MB`** / `133.7 MB` | **-92%** |

<p align="right">(<a href="#readme-top">back to top</a>)</p>

### Core Features

* **Full TS3 3.1+ Protocol & Reliability (`protocol/` · `transport/` · `book/` · `client/`)**
  * Complete encrypted UDP handshake: AES-128-EAX, P-256 identity (LibTomCrypt DER), async Hashcash security-level mining, ECDSA proof, cancelable RSA puzzle, and pinned ECQV license-chain validation.
  * Spec-driven codegen (`cmd/tsgen`) for 16 enums, 196 errors, 249 permissions, 228 S2C/C2S messages, and thread-safe `book/` state synchronization.
  * QuickLZ 1.5.0 compression, dual-channel Selective Repeat ARQ, `_ts3._udp` SRV resolution with `:9987` fallback (`BUG-011`), seamless UDP session migration on network switch (PR #41), 60s sliding-window ping/jitter/loss telemetry, exponential-backoff auto-reconnect preserving prior channel & cached channel password hash, and `HostMessage` (`log`/`modal`/`modalquit`) + `HostBanner`/`HostButton`.
  * Server management & ops: privilege key redemption/CRUD, kick/ban/move/talk-power moderation, server/channel group assignment, channel CRUD & reorder, server settings, ban list (incl. `bandelall` API), client DB search, offline messages, complaints, temp server passwords, server log viewing, `SendChatClosed` service API (`FEAT-026`), and TCP `30033` avatars & custom icons.
* **Pure-Go Real-Time Voice Engine & Phone Bluetooth Sink (`voice/`)**
  * Pure-Go `gopus` (`OpusVoice` 48 kHz mono / `OpusMusic` 48 kHz stereo, FEC, PLC), pure-Go `rnnoise-go` neural noise suppression (auto-bypass on music channels), and opt-in pure-Go dual-filter **PBFDAF software AEC**.
  * Automatic neural+SNR VAD (60 ms pre-roll, 500 ms hangover), Manual Gate, PTT, Continuous TX, TX gain/limiter/AGC, `NP=0`/`NP=1` Whisper routing, adaptive jitter buffer, and **per-UID 0%–400% stereo mixer**.
  * Native OS audio backends over lock-free SPSC rings: **WASAPI** (Windows), **Core Audio / Audio Queue** (macOS), **PulseAudio / PipeWire** via `libpulse` (Linux), and **AAudio** hardware AEC/NS (Android).
  * **Phone Bluetooth A2DP Sink** (`voice/btaudio/`): Zero-CGO Windows 10/11 WinRT `AudioPlaybackConnection` with per-session `AudioPolicyConfig` silent-reconnect route wakeup; Linux BlueZ D-Bus media sink.
* **Cross-Platform Native GPU UI & Android (`internal/gui/` · `cmd/ts3gui/` · `cmd/ts3android/`)**
  * 5 shared views (Workspace, Bookmarks, Identities, Audio & Mic Test, Settings) with collapsible accordion sections in Audio & Settings (`UI-006`, `UI-007`), unsaved-change indicators (`UI-005`), Dark/Light/System themes, virtualized channel tree with drag-and-drop admin controls, `Ctrl+K` command palette, multi-server tabs with cumulative traffic counters, avatar/icon retention across disconnect & previous-channel restore on manual reconnect (`BUG-010`), bounded LRU disk caches for avatars/icons/BBCode images (`FEAT-023`), and 29 lossless embedded sound cues.
  * Safe BBCode rendering & autocomplete (SSRF-hardened remote images, chat history recall `↑`/`↓`), timed QR identity transfer (desktop display → Android offline ZXing scan), system tray, global hotkeys & `HoldKeyMonitor` (Windows/macOS/X11/Wayland Portal), and Ed25519-signed in-app updater.
  * Responsive Android mobile UI with quick in-call audio-route switcher (`FEAT-022`), `WeSpeakCallService` foreground keepalive, `AudioManager` focus/routing, `NetworkCallback` fast reconnect, and rotating diagnostic/crash log export.
* **Experimental Channel VLAN, P2P UDP Traversal & Screen Sharing (`FEAT-029` / `FEAT-031` / `FEAT-030`, Desktop & CLI only — `internal/vlan/` · `internal/screenshare/` · `cmd/ts3vlan/`)**
  * Zero extra server ports for small 2–4 player self-hosted TS3 servers: `prime256v1`-signed `plugincmd` control plane + E2EE `VoiceWhisper` (`X25519` + `HKDF-SHA256` + `AES-256-GCM` + 256-bit replay window) data plane with channel-isolated `10.244.<cid%250>.x/24` addressing, plus opt-in **P2P UDP hole punching (`FEAT-031`)** (off by default, privacy confirmation dialog, LAN/IPv6/UPnP/STUN, `TouchPeer`/unicast `OpHello` self-healing, automatic `Whisper` fallback).
  * **Experimental `_vlan` Screen Sharing (`FEAT-030`, Windows desktop priority)**: Zero-CGO `Windows.Graphics.Capture` + Media Foundation H.264 HW/SW codec + `ui.Bitmap.UpdateYUV` GPU rendering with `Low/Medium/High` presets, manual `Auto/HW/SW` decode hot-switch, inline stage & scalable popout window (`ui.Contain`/`ui.ScaleDown`), `WVS1` data-plane selective NACK retransmission, weak-network silent-loss auto-resubscribe, and separate `WVS1` traffic reporting in the VLAN monitor strip/popover.
  * Desktop GUI dual-condition auto-activation (local opt-in + `_vlan` channel suffix) with live 2s `DataPing` RTT/loss & combined traffic popover, Windows elevated relaunch prompt when starting TUN without admin, and adapter-not-running guidance that hides channel metrics until TUN starts; standalone `cmd/ts3vlan` supports driverless TCP (SACK)/UDP port forwarding and optional zero-CGO Windows Wintun L3 TUN.
* **Local Persistence & Interactive CLI (`storage/` · `cmd/ts3cli/`)**
  * Zero-dependency atomic JSON storage (`identities.json`, `bookmarks.json`, `settings.json`), bidirectional official TS3 `.ini` identity import/export, optional stdlib `PassphraseProtector` (PBKDF2-HMAC-SHA256 + AES-256-GCM) with atomic migration API (`FEAT-027`, plaintext default), and full-featured `ts3cli` with offline management, online REPL, `/voice meter`, and `/stats`.

<p align="right">(<a href="#readme-top">back to top</a>)</p>

### Architecture

WeSpeak enforces a strictly unidirectional layered architecture guarded by automated AST and reflection contract tests:

```text
Presentation Layer
  cmd/ts3gui (Desktop) · cmd/ts3android (Android) ──► internal/gui/ (views, components, store, theme)
  cmd/ts3cli (REPL CLI)  ·  cmd/ts3vlan (Experimental VLAN CLI)
        │  [AST Guard: GUI & CLI import only service/]
        ▼
Service Facade Layer (service/)
  service.App · 11 JSON-DTO Services · MicTester · SoundPlayer · 20 Hz Event Bus
  (Connection · Channel · Chat · Voice · Identity · Bookmark · AudioDevice · BluetoothAudio · VLAN · ScreenShare · Update)
        │  [Reflection Guard: zero internal types leaked]
        ▼
Core Domain Layer
  client/ (SDK, reconnect, TCP 30033 FT) ──► book/ · voice/ · storage/ · internal/{vlan,screenshare}/
        ▼
Protocol & Transport Layer
  protocol/ (tsgen) · transport/ (UDP, handshake, dual ARQ) · internal/{command,crypto,packet,quicklz,ts3mock}
```

| Directory | Responsibility |
| :--- | :--- |
| `cmd/` | Thin entrypoints: `ts3gui`, `ts3android`, `ts3cli`, `ts3vlan`, `ts3login`, `tsgen` |
| `service/` | UI-agnostic service facade, 11 bindable JSON-DTO services, event bus, contract tests |
| `client/` | High-level TS3 SDK: connect/reconnect orchestration, admin ops, avatars/icons, VLAN hooks |
| `voice/` | Pure-Go voice engine: `gopus`, `rnnoise-go`, PBFDAF AEC, jitter/mixer, OS audio, `btaudio` |
| `book/` · `protocol/` · `transport/` | Code-generated TS3 protocol & state tree, encrypted UDP transport, dual ARQ |
| `storage/` | Atomic JSON persistence, official `.ini` codec, async Hashcash miner |
| `internal/gui/` · `internal/androidvoice/` | Cross-platform native GPU UI, desktop tray/hotkeys, Android Kotlin foreground plugin |
| `internal/vlan/` · `internal/screenshare/` · `internal/ts3mock/` | Experimental desktop/CLI Channel VLAN & P2P (`FEAT-029`/`031`), `_vlan` screen share (`FEAT-030`), & local TS3 3.1+ mock server |

<p align="right">(<a href="#readme-top">back to top</a>)</p>

### Platform Support

| Platform | Build Mode | Audio Backend | GUI / CLI | Global PTT & Hotkeys | Phone BT Sink | In-App Updater | Channel VLAN |
| :--- | :---: | :--- | :---: | :---: | :---: | :---: | :---: |
| **Windows** (`amd64`/`arm64`) | `CGO_ENABLED=0` | WASAPI (`go-wca`) | GUI + CLI | Keyboard + Mouse side | WinRT A2DP Sink | Supported | Relay + Wintun L3 TUN |
| **macOS** (`arm64`/`amd64`) | `CGO_ENABLED=0` | Core Audio / Audio Queue (`purego`) | GUI + CLI | Quartz (`purego`) | Unsupported | Supported | Relay (`cmd/ts3vlan` / GUI) |
| **Linux** (`amd64`/`arm64`) | `CGO_ENABLED=0` | PulseAudio / PipeWire (`libpulse`) | GUI + CLI | X11 (`xcb`) / Wayland Portal | BlueZ D-Bus | Supported | Relay (`cmd/ts3vlan` / GUI) |
| **Android** (`arm64`, minSdk 26) | `CGO_ENABLED=1` | AAudio (Hardware AEC/NS) | Mobile GUI | — | Unsupported | — | Excluded |

<p align="right">(<a href="#readme-top">back to top</a>)</p>

### Built With

* [![Go][Go-badge]][go-url]
* [![mygo][mygo-badge]][mygo-url]
* [![gopus][gopus-badge]][gopus-url]
* [![RNNoise][rnnoise-badge]][rnnoise-url]
* [![Purego][purego-badge]][purego-url]
* [![WASAPI][wca-badge]][wca-url]
* [![D-Bus][dbus-badge]][dbus-url]

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- GETTING STARTED -->
## Getting Started

### Prerequisites

* **Desktop (Windows / macOS / Linux)**:
  * **Go `1.27.4+`** (`CGO_ENABLED=0` — no C/C++ compiler required).
  * **Linux runtime libraries** (desktop GUI & audio): GTK 4, Vulkan, and `libpulse.so.0` (PulseAudio or `pipewire-pulse`); optional `libxcb.so.1` + `libxcb-xinput.so.0` (X11 hold keys) or Wayland `GlobalShortcuts` portal.
* **Android (optional)**:
  * Go `1.27.4+`, **JDK 17**, **Android SDK 36**, **Android NDK**, and `mygo` CLI `v1.0.0-beta.16` (auto-installed by `scripts/build-android.sh`).

### Installation

#### Option 1: Pre-built Releases (Recommended)

Download signed release artifacts for Windows (`.exe`, with experimental Channel VLAN & officially signed Wintun 0.14.1 embedded — **off by default**, opt-in via Settings), macOS `arm64` (`.app.zip`), Linux `amd64` (`.tar.gz`), Android `arm64` (`.apk`), or `ts3cli` from [GitHub Releases](https://github.com/dplcz/wespeak/releases). All releases include `SHA256SUMS.txt` and Ed25519-signed `latest.json` (`latest.json.sig`).

#### Option 2: Build from Source

1. Clone the repository:
   ```sh
   git clone https://github.com/dplcz/wespeak.git
   cd wespeak
   ```
2. Run or build the Desktop GUI (`CGO_ENABLED=0`):
   ```sh
   # Quick run
   CGO_ENABLED=0 go run ./cmd/ts3gui

   # Platform packaging scripts
   pwsh -File scripts/build-windows.ps1          # Windows -> dist/WeSpeak.exe
   sh scripts/build-macos.sh arm64               # macOS   -> dist/WeSpeak.app
   sh scripts/build-linux.sh amd64               # Linux   -> dist/WeSpeak-linux-amd64.tar.gz
   ```
3. Build the Interactive CLI or Android APK:
   ```sh
   # Interactive CLI
   CGO_ENABLED=0 go build -o ts3cli ./cmd/ts3cli

   # Android APK (arm64 / arm / amd64)
   sh scripts/build-android.sh arm64
   ```
4. *(Optional)* Build Windows GUI locally with experimental Channel VLAN L3 TUN (`-EnableVLAN` or embedded signed `wintun.dll`):
   ```powershell
   # External wintun.dll mode (no driver embedded)
   pwsh -File scripts/build-windows.ps1 -EnableVLAN

   # Embedded officially signed local wintun.dll (never downloaded or committed automatically)
   pwsh -File scripts/build-windows.ps1 -WintunPath .\wintun.dll
   ```

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- USAGE EXAMPLES -->
## Usage

### Desktop GUI (`ts3gui`)

Launch `WeSpeak` directly or override its config directory with `-config-dir <path>` (or `TS3CLIENT_CONFIG_DIR`). Default config locations:

* **Windows**: `%APPDATA%\TeamSpeak\WeSpeak`
* **macOS**: `~/Library/Application Support/TeamSpeak/WeSpeak`
* **Linux**: `~/.config/TeamSpeak/WeSpeak`
* **Android**: `<filesDir>/TeamSpeak/WeSpeak`

Key workflows: import existing TeamSpeak `.ini` identities or transfer via timed QR code to Android; press `Ctrl+K` for quick actions; join a channel ending in `_vlan` with local opt-in enabled to activate the experimental Channel VLAN strip and live RTT monitor.

### Interactive CLI (`ts3cli`)

```sh
# Offline management (defaults to portable <exe>/data or ~/.config/gots3client)
ts3cli devices
ts3cli identity import ./my_identity.ini -default
ts3cli bookmark add -name "Squad" -host "ts.example.com:9987" -nick "Alice"

# Connect to a server
ts3cli connect -bookmark "Squad"
# Or connect directly
ts3cli connect -addr "ts.example.com:9987" -nick "Alice" -channel "Lobby"
```

Common REPL commands once connected: `/tree`, `/join <id|name>`, `/say <text>`, `/voice`, `/voice meter`, `/stats`, `/token <key>`, `/help`, `/quit`.

### Experimental Channel VLAN CLI (`ts3vlan`)

```sh
# Run Phase 0 server capability probe
CGO_ENABLED=0 go run ./cmd/ts3vlan probe -addr "ts.example.com:9987" -channel "game_vlan"

# Start a persistent VLAN node with TCP/UDP port forwarding
CGO_ENABLED=0 go run ./cmd/ts3vlan on -addr "ts.example.com:9987" -channel "game_vlan" -nick "Host" -expose "tcp:25565:127.0.0.1:25565"
```

### Testing & Verification

```sh
# Zero-CGO static checks, unit tests, AST & reflection contract tests
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -count=1 ./...

# Offline Android AAudio conversion tests on desktop (no NDK required)
CGO_ENABLED=0 go test -count=1 -tags=aaudio_test -v -run '^TestAAudio' ./voice/audio

# Live TS3 server integration tests (copy .env.example -> .env.local first)
CGO_ENABLED=0 go test -tags=live -count=1 -v ./transport ./client ./service ./cmd/ts3cli

# Regenerate protocol/ and book/ from tsdeclarations/
go generate ./...
```

_For deeper design details, see the documentation:_
* [Architecture & Milestone Plan (`docs/DEVELOPMENT_PLAN.md`)](docs/DEVELOPMENT_PLAN.md)
* [Desktop GUI Design (`docs/M6_GUI_DESIGN.md`)](docs/M6_GUI_DESIGN.md)
* [Experimental Channel VLAN Design (`docs/EXPERIMENTAL_CHANNEL_VLAN.md`)](docs/EXPERIMENTAL_CHANNEL_VLAN.md) · [P2P UDP Traversal (`docs/EXPERIMENTAL_VLAN_P2P.md`)](docs/EXPERIMENTAL_VLAN_P2P.md) · [Screen Sharing (`docs/EXPERIMENTAL_SCREEN_SHARE.md`)](docs/EXPERIMENTAL_SCREEN_SHARE.md)
* [Android Integration (`docs/ANDROID_INTEGRATION_PLAN.md`)](docs/ANDROID_INTEGRATION_PLAN.md) & [Background Calls (`docs/ANDROID_BACKGROUND_CALLS.md`)](docs/ANDROID_BACKGROUND_CALLS.md)
* [Issue & Feature Tracker (`docs/ISSUE_TRACKER.md`)](docs/ISSUE_TRACKER.md) · [Windows BT A2DP PoC (`bt_test/README.md`)](bt_test/README.md)

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- ROADMAP -->
## Roadmap

- [x] Full TS3 3.1+ encrypted UDP protocol, spec-driven codegen, and pinned ECQV license-chain validation
- [x] Pure-Go voice engine (`gopus`, `rnnoise-go`, opt-in PBFDAF software AEC, native WASAPI / Core Audio / PulseAudio / AAudio, Phone BT A2DP Sink)
- [x] Cross-platform native GPU desktop GUI, Android app (`WeSpeakCallService`, QR identity transfer), and interactive CLI
- [x] Server `HostMessage`/`HostBanner`/`HostButton`, safe BBCode, avatars/icons, client DB, offline mail, and Ed25519-signed updater
- [x] Zero-allocation packet/crypto hot paths (`TASK-012`) & Experimental Channel VLAN (`FEAT-029`, GUI + `cmd/ts3vlan`)
- [x] Android in-call quick audio-route switcher button (`FEAT-022`, pending device QA)
- [x] Persistent bounded LRU disk cache for avatars, custom icons, and BBCode images (`FEAT-023`, pending full QA)
- [ ] Full server/channel group & permission matrix management UI (`FEAT-024`)
- [x] Remaining social/ops protocol coverage: complaints, temp passwords, server log viewer, `bandelall`, `SendChatClosed` (`FEAT-026`, service layer API, pending live QA)
- [x] Passphrase-based AES-256-GCM `storage.SecretProtector` & migration API (`FEAT-027`, plaintext default; GUI prompt pending)
- [x] `mygo v1.0.0-beta.16` migration (`TASK-006`, pending 4-platform QA), `_ts3._udp` SRV resolution (`BUG-011`), & seamless UDP network-switch migration (PR #41)
- [x] Experimental VLAN P2P UDP traversal (`FEAT-031`, default off) & Windows `_vlan` screen sharing with `WVS1` selective NACK & weak-net self-healing (`FEAT-030`, PR #42–#44, pending real weak-net / mixed-topology QA)
- [ ] macOS Developer ID signing & notarization (`TASK-003`)

See the [open issues](https://github.com/dplcz/wespeak/issues) and [`docs/ISSUE_TRACKER.md`](docs/ISSUE_TRACKER.md) for the complete backlog and verification checklist.

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- CONTRIBUTING -->
## Contributing

Contributions are welcome and greatly appreciated. Before opening a PR, please ensure `CGO_ENABLED=0 go vet ./...` and `CGO_ENABLED=0 go test -count=1 ./...` pass cleanly.

1. Fork the Project
2. Create your Feature Branch (`git checkout -b feat/AmazingFeature`)
3. Commit your Changes (`git commit -m 'feat: add AmazingFeature'`)
4. Push to the Branch (`git push origin feat/AmazingFeature`)
5. Open a Pull Request

### Top contributors:

<a href="https://github.com/dplcz/wespeak/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=dplcz/wespeak" alt="contrib.rocks image" />
</a>

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- LICENSE -->
## License

Distributed under the **MIT License**. See [`LICENSE`](LICENSE) for more information.

> **Disclaimer**: WeSpeak is an independent open-source TeamSpeak 3 protocol client and is not affiliated with, endorsed by, or sponsored by TeamSpeak Systems GmbH.

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- CONTACT -->
## Contact

Maintainer: **dplcz** — [@dplcz](https://github.com/dplcz)

Project Link: [https://github.com/dplcz/wespeak](https://github.com/dplcz/wespeak) · [Issues](https://github.com/dplcz/wespeak/issues)

<p align="right">(<a href="#readme-top">back to top</a>)</p>



<!-- ACKNOWLEDGMENTS -->
## Acknowledgments

* [ReSpeak/tsdeclarations](https://github.com/ReSpeak/tsdeclarations) — Machine-readable TeamSpeak 3 protocol specification powering `cmd/tsgen`
* [egoist/mygo](https://github.com/egoist/mygo) — Pure-Go native desktop/Android GPU UI, tray, hotkeys, and mobile toolchain
* [thesyncim/gopus](https://github.com/thesyncim/gopus) — Pure-Go Opus audio codec
* [VoiceBlender/rnnoise-go](https://github.com/VoiceBlender/rnnoise-go) — Pure-Go RNNoise neural noise suppression
* [moutend/go-wca](https://github.com/moutend/go-wca) & [go-ole](https://github.com/go-ole/go-ole) — Pure-Go Windows WASAPI / COM bindings
* [ebitengine/purego](https://github.com/ebitengine/purego) — Zero-CGO native FFI for Core Audio, Audio Queue, Quartz, `libpulse`, and X11
* [godbus/dbus](https://github.com/godbus/dbus) — Linux BlueZ D-Bus and Wayland `GlobalShortcuts` portal integration
* [filippo.io/edwards25519](https://github.com/FiloSottile/edwards25519) — Pure-Go Edwards25519 curve arithmetic
* [skip2/go-qrcode](https://github.com/skip2/go-qrcode) & [ZXing Android Embedded](https://github.com/journeyapps/zxing-android-embedded) — Offline identity QR transfer
* [Wintun](https://www.wintun.net/) & [BlackHole 2ch](https://existential.audio/blackhole/) — Optional Windows L3 TUN driver & macOS CI virtual audio loopback
* [Best-README-Template](https://github.com/othneildrew/Best-README-Template) — README structure template

<p align="right">(<a href="#readme-top">back to top</a>)</p>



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
