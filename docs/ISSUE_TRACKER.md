# WeSpeak 协作问题与需求追踪清单

> **用途**：集中记录团队协作中的 Bug 修复、新特性需求及其他待处理事项，统一状态口径并关联对应分支与 Commit，便于多人认领、代码评审、测试验收与进度追踪。  
> **维护约定**：所有条目均按 `ID` 递增编号；多人并行编辑时仅修改自己负责的行，合并冲突时保留双方新增条目并顺延重编冲突 `ID`。

---

## 1. 状态与字段说明

### 1.1 状态枚举

| 状态标识 | 含义 | 适用场景 |
| :--- | :--- | :--- |
| `未完成` | 待处理或仅完成方案设计 | 新建问题、待排期需求、仅提交设计草案 |
| `进行中` | 已认领并正在开发/排查 | 已有成员创建分支并开始编写代码 |
| `待测试` | 代码已实现/合入，等待实机或 CI 验证 | 等待真机验收、回归测试、Pre-release 测试反馈 |
| `已完成` | 实现并通过测试验收 | 已合入 `main` 且对应平台/场景验证通过 |
| `已搁置` | 暂不排期或依赖前置条件 | 远期规划（如 M7）、低优先级改进或外部阻塞 |

### 1.2 优先级枚举

| 优先级 | 说明 |
| :--- | :--- |
| `P0` | 阻塞发布、严重崩溃、数据损坏或安全漏洞，需优先处理 |
| `P1` | 核心功能缺陷、跨平台主链路缺失或近期版本必做项 |
| `P2` | 体验改进、非核心平台特性、稳定性增强或 CI/工程化优化 |
| `P3` | 文档同步、代码整理或远期规划项 |

### 1.3 字段说明

| 字段 | 必填 | 格式与说明 |
| :--- | :---: | :--- |
| `ID` | 是 | 唯一编号：`BUG-001`（缺陷）、`UI-001`（UI 修复）、`FEAT-001`（新特性）、`TASK-001`（其他待办），四类独立递增 |
| `模块` | 是 | 所属包或子系统，如 `voice/audio`、`cmd/ts3gui`、`service`、`ci`、`docs` |
| `优先级` | 是 | `P0` / `P1` / `P2` / `P3` |
| `事项描述` | 是 | 简洁说明现象、目标或验收口径（不超过 1–2 句，复杂方案可链接 `docs/` 下的专项文档） |
| `影响平台` | 是 | `Windows` / `Linux` / `macOS` / `Android` / `全平台` / `CI` |
| `分支` | 否 | 开发或修复分支名，如 `fix/pulse-timeout`、`feat/tokenuse`；合入后可写作 `` `feat/xxx` → `main` ``；未开分支填 `-` |
| `Commit` | 否 | 关联提交短哈希（如 `71f6dca`）与简短说明/PR 号/Tag；多提交用 `<br>` 分隔；暂无填 `-` |
| `状态` | 是 | 使用 1.1 中定义的标准状态：`未完成` / `进行中` / `待测试` / `已完成` / `已搁置` |
| `负责人/备注` | 否 | 认领人（`@github-id`）、复现条件、测试结论或阻塞原因 |

---

## 2. 协作更新流程

1. **登记事项**：在对应分类表中追加一行，填写新 `ID`、`模块`、`优先级`、`事项描述`、`影响平台`，状态设为 `未完成`。
2. **认领开发**：将状态改为 `进行中`，填入负责人与目标分支名（如 `fix/<topic>` 或 `feat/<topic>`）。
3. **提交与提测**：代码推送或 PR 合入后，补全 `Commit`（短哈希 + PR 号，若有预发布 Tag 一并注明），状态改为 `待测试`，并在备注写明需要验证的平台或步骤。
4. **验收闭环**：测试通过后将状态改为 `已完成`，在备注记录验证平台、日期或结果；如需保留历史，可直接留在原表或定期按版本归档至文末「已完成归档」。
5. **命名规范**：
   - 分支建议：`fix/<简短描述>`、`feat/<简短描述>`、`chore/<简短描述>`、`docs/<简短描述>`。
   - Commit 建议：沿用 Conventional Commits（如 `fix(voice): ...`、`feat(service): ...`、`ci: ...`）。

---

## 3. 新增条目模板

复制以下对应行到相应表格中修改即可：

```markdown
| BUG-XXX | `voice/audio` | `P1` | 问题现象与预期行为简述 | `Windows / Linux` | `fix/xxx` | `abc1234` (PR #XX) | `未完成` | @用户名：复现条件或排查线索 |
| UI-XXX | `cmd/ts3gui` | `P2` | 界面问题、受影响视图/弹窗与预期样式简述 | `全平台` | `fix/ui-xxx` | `abc1234` (PR #XX) | `未完成` | @用户名：附截图或复现步骤 |
| FEAT-XXX | `service` | `P2` | 功能目标与核心验收点 | `全平台` | `feat/xxx` | `-` | `未完成` | @用户名：关联设计文档或依赖项 |
| TASK-XXX | `ci` | `P2` | 工程化/文档/构建/签名等事项 | `CI` | `chore/xxx` | `-` | `未完成` | @用户名：备注说明 |
```

---

## 4. Bug 修复（BUG）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| BUG-001 | `voice/audio` | `P2` | `linux-core-test` 的 `TestPulseLoopback` 偶发 `PulseAudio initialization timed out`（`pulse_devices_linux.go` 硬编码 3s 超时，且未区分 context/operation/stream 阶段与状态码；CI 启动 `pulseaudio` 后未等待 `pactl info` 就绪） | `Linux` / `CI` | `fix/pulse-timeout-and-desktop-boundary` → `main` | `0d61752` (PR #13)<br>`4d62285` (merge) | `已完成` | 初始化超时放宽至 8s，新增 `pulseStateLabel` / `awaitPulseState` 分阶段诊断与 `TestPulseAwaitDiagnostics`，CI 增加 `pactl info` 就绪等待（50×0.2s）；PR #13/#14 的 `linux-core-test` 均已通过 |
| BUG-002 | `voice/pipeline` | `P1` | RNNoise 降噪下大音量麦克风突变会导致过度下压与失真 | `全平台` | `fix/rnnoise-loud-mic-ducking-distortion` → `main` | `9759174` (PR #10) | `已完成` | 通过净空缩放、温和下压上限、快速释放与单次软限幅修复，已随 `v0.2.0-rc.1` 打包 |
| BUG-003 | `voice` / `service` | `P1` | 取消试麦或切换设备后，迟到完成的旧设备打开请求可能泄露音频流 | `全平台` | `feat/macos-linux-audio-ptt` → `main` | `ba90e6a` (PR #11)<br>`c370c1d` (merge) | `已完成` | 已补充竞态测试并合入 `main` |
| BUG-004 | `internal/gui/store` / `service` | `P2` | 退出重启后已收藏服务器书签星标显示为空心五角星，再次点击报“名称已存在” | `全平台` | `feat/bookmarks-privilege-keys-avatars` → `main` | `540dcc2` (PR #15)<br>`dadbdb9` (merge)<br>`df588ae`<br>[PR #18](https://github.com/dplcz/wespeak/pull/18)<br>`3814488` (merge) | `已完成` | @whit3mperial [CI](https://github.com/dplcz/wespeak/actions/runs/51026612585) 通过。已模拟重启及域名/IP 切换；同址不同 UID 不匹配；2026-12-23 实机测试通过 |
| BUG-005 | `internal/gui/store` | `P1` | 同一服务器保存多个频道书签时，取消当前收藏会误删其他书签 | `全平台` | `feat/bookmarks-privilege-keys-avatars` → `main` | `df588ae`<br>[PR #18](https://github.com/dplcz/wespeak/pull/18)<br>`3814488` (merge) | `已完成` | @whit3mperial [CI](https://github.com/dplcz/wespeak/actions/runs/51026612585) 通过。已复现并覆盖同服两条书签被误删，快速连接匹配多条时提示手动选择；2026-12-23 实机测试通过 |
| BUG-006 | `voice` / `service` / `internal/gui` | `P1` | 同一频道内，另一台电脑的用户没有说话，但其成员发言标识仍亮起，显示正在说话 | `Windows` / `Linux` / `macOS` | `fix/speaking-indicator-and-desktop-hotkeys` → `main` | `3bcd20e`<br>[PR #25](https://github.com/dplcz/wespeak/pull/25)<br>`dca7fea` (merge) | `已完成` | @whit3mperial 2026-12-23 双机反馈，已复现发言中刷新频道树后停说仍亮、连续静音包误亮。修复收发活动判断、过期快照和静音回调。双引擎 Opus、本地 UDP、界面头像环与实服本账号静默检查通过。[首版 CI 7/7 通过](https://github.com/dplcz/wespeak/actions/runs/51502276295)；2026-12-24 确认测试通过 |
| BUG-007 | `internal/gui/desktop` / `internal/gui/views` | `P1` | 全局快捷键无法设置 | `Windows` / `Linux` / `macOS` | `fix/speaking-indicator-and-desktop-hotkeys` → `main` | `3bcd20e`<br>`1a71433`<br>`51f18c8`<br>[PR #25](https://github.com/dplcz/wespeak/pull/25)<br>`dca7fea` (merge) | `已完成` | @whit3mperial 修复快速录入漏键、清除后回写旧值及注册冲突丢失旧键。后续修复全局单键限制，闭麦、全静音、离开、显示或隐藏窗口分别绑定 Enter 和反斜杠的 8 项录入与保存测试通过。Windows 原生注册、重载配置后定向热键消息触发及清除测试通过；`51f18c8` 精简全局快捷键提示文案。[首版 CI](https://github.com/dplcz/wespeak/actions/runs/51502276295) · [单键修复 CI](https://github.com/dplcz/wespeak/actions/runs/51506343000)；2026-12-24 确认测试通过 |
| BUG-008 | `internal/gui/views` / `internal/gui/desktop` | `P2` | 其他快捷键无法设置反斜杠（`\`）和 `Enter` 键 | `Windows` / `Linux` / `macOS` | `fix/speaking-indicator-and-desktop-hotkeys` → `main` | `3bcd20e`<br>`1a71433`<br>`51f18c8`<br>[PR #25](https://github.com/dplcz/wespeak/pull/25)<br>`dca7fea` (merge) | `已完成` | @whit3mperial 首版仅支持按住说话、悄悄话和带修饰键的全局组合。1a71433 补齐单独使用 Enter 或反斜杠的全局绑定，并提示其他应用可能无法使用该键。Windows 零修饰键注册和释放通过；`51f18c8` 精简全局快捷键提示文案。[首版 CI](https://github.com/dplcz/wespeak/actions/runs/51502276295) · [单键修复 CI](https://github.com/dplcz/wespeak/actions/runs/51506343000)；2026-12-24 确认测试通过 |
| BUG-009 | `transport` / `internal/crypto` | `P1` | 加固 `initivexpand2` 证书链校验与自定义 `root` 防护：默认仅信任内置 `TS3RootLicenseKey`（非官方自定义 `root` 收敛为显式开关/风险提示），并按 `ts3protocol.md §3.2.2.2` 校验 `NotBefore`/`NotAfter` 有效期、父子时间窗嵌套及尾块类型（倒数第二块为 `TS3Server`/`TS5Server`、末块为 `Ephemeral`） | `全平台` | `fix/stage0-transport-security` → `main` | `a3266b3`<br>[PR #30](https://github.com/dplcz/wespeak/pull/30)<br>`b9d6547` (merge) | `已完成` | 2026-12-25 已合入 `main`：`ParseLicenseChain` 校验 `KeyType==0x00`、时间范围有效性、父子时间窗嵌套及尾块类型（`TS3Server`/`TS5Server` + `Ephemeral`），新增 `ValidateValidity(now)` 并在握手校验；`transport`/`client`/`service.AppOptions` 新增默认 `false` 的 `AllowCustomLicenseRoot`（未入 `ConnectReq`，拒绝非官方/畸形 `root` 返回 `ErrCustomLicenseRootRejected` 并仅对本地 Mock 测试显式放行）；同步禁用握手后 `FakeKey` 回退、为重组窗口（512）/分片缓冲（4 MiB）与 RSA Puzzle（`1_000_000` + `ctx` 取消）加上界，并校验入站 `Ping`/`Pong` `SharedMac`。2026-12-25 已通过人工实服测试并合并 PR #30。 |

---

## 5. 新特性（FEAT）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| FEAT-001 | `client` / `service` / `cmd/ts3gui` / `cmd/ts3cli` | `P2` | 支持已连接后在线兑换权限密钥（接入 `tokenuse` / `privilegekeyuse` 与 `virtualserver_ask_for_privilegekey` 自动弹窗提示） | `全平台` | `feat/bookmarks-privilege-keys-avatars` → `main` | `9d54894` (PR #14)<br>`7bfaffa` (merge)<br>`1645f10`<br>[PR #18](https://github.com/dplcz/wespeak/pull/18)<br>`3814488` (merge) | `已完成` | @whit3mperial [CI](https://github.com/dplcz/wespeak/actions/runs/51026612585) 通过。已覆盖命令回退、关闭重开、重复提交及日志脱敏；2026-12-23 确认验收通过 |
| FEAT-002 | `voice/audio` / `cmd/ts3gui` | `P1` | 原生 macOS 音频后端（Core Audio + Audio Queue）、Quartz 全局按住说话与临时签名 `.app` 构建 | `macOS` | `feat/macos-linux-audio-ptt` → `main` | `352fd40`<br>`5da37ed`<br>`c370c1d` (PR #11)<br>`71f6dca` (`v0.2.0-rc.1`) | `已完成` | 2026-12-22 确认 macOS 实机测试通过（临时签名包，Developer ID 签名与公证见 `TASK-003`） |
| FEAT-003 | `voice/audio` / `voice/btaudio` / `cmd/ts3gui` | `P1` | 原生 Linux 音频后端（PulseAudio/PipeWire）、X11/Wayland Portal 按住说话与 BlueZ 手机蓝牙音频接收 | `Linux` | `feat/macos-linux-audio-ptt` → `main` | `74ad2b8`<br>`25af3bd`<br>`71c2f79`<br>`c370c1d` (PR #11) | `已完成` | 2026-12-22 再次确认 Linux 实机测试通过；实体手机蓝牙 A2DP 播放与各发行版 Wayland 弹窗表现可按需补充记录 |
| FEAT-004 | `cmd/ts3android` / `internal/gui` / `internal/androidvoice` / `voice/audio` | `P2` | Android 平台接入（基于 `egoist/mygo v0.11.1` 加速路径）：已完成 Phase A1（抽离 `internal/gui/`、零插件 `cmd/ts3android/`、竖屏响应式与底部 Sheet、断开/重连切换）、Phase A2（AAudio 阻塞驱动与默认关闭 RNNoise、Kotlin `wespeak_android` 动态权限、`WeSpeakCallService` 前台保活 + `onTaskRemoved`/`QuickDisconnect`、`AudioManager` 焦点/路由与 `NetworkCallback` 快重连）、Phase A3（强制 `PhoneMode`、返回键优先级、`.ini` 经 `SaveCopy` 导出、移除 PTT/悄悄话/数据目录迁移等桌面项）及诊断日志/崩溃捕获与 `.log` 导出 | `Android` | `feat/android-phase-a1` → `main` | `0b02052`<br>`c8d4894` (A1)<br>`9b0aaaf` (竖屏布局)<br>`ae8cf50` (重连切换)<br>`2704009` (A2-1 AAudio)<br>`e6c572c` (A2-2 权限)<br>`d4a368d` (A2-3 前台保活)<br>`28f1bca` (A2-4 路由/重连)<br>`24c9982` (A3)<br>`b9f8892` (诊断日志)<br>`38eaa2e` / `72ba063` (测试稳定)<br>`3a48ef5` (PR #12)<br>`8f7a9a2` (`v0.2.0-rc.2`) | `已完成` | 方案见 [ANDROID_INTEGRATION_PLAN.md](ANDROID_INTEGRATION_PLAN.md)；已合入 `main` 并纳入 `release.yml` 构建 Android `arm64` APK；2026-12-22 确认安卓实机测试通过（正式 Keystore 签名与多机型保活指南见 `TASK-011`，与 `TASK-006` 解耦） |
| FEAT-005 | `protocol` / `service` / `cmd/ts3gui` | `P3` | M7 远期扩展：TCP 文件与头像传输（端口 `30033`）、频道与权限管理 UI、多会话并发与语音焦点切换、AEC 回声消除、外部音效包 | `全平台` | `-` | `-` | `已搁置` | 规划详见 [DEVELOPMENT_PLAN.md](DEVELOPMENT_PLAN.md)，按实际需求拆分为独立 `FEAT` 条目后再启动（已拆分：`FEAT-007`–`013`、`FEAT-020`、`FEAT-024`、`FEAT-025`、`FEAT-028`） |
| FEAT-006 | `internal/gui` / `cmd/ts3android` / `internal/androidvoice` / `service` | `P2` | 桌面端确认后限时展示身份二维码，Android 离线扫码并核对 UID 后导入。 | `全平台` | `feat/identity-qr-transfer` → `main` | `5f53b15`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge) | `已完成` | @whit3mperial · 2026-12-22 已验证三种窗口尺寸下的解码、并发查重及 [APK 构建](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231542)。二维码含私钥，截图不会因超时失效；2026-12-23 确认验收通过 |
| FEAT-007 | `client` / `service` / `internal/gui` / `cmd/ts3cli` | `P2` | 高频成员管控：支持踢出频道、踢出服务器（可选原因）、临时/永久封禁、移动成员到指定频道（含拉到我所在频道）、授予/撤销频道发言权 | `全平台` | `feat/admin-basic` → `main` | `540dcc2` (PR #15)<br>`dadbdb9` (merge) | `已完成` | 由 `FEAT-005` 第一批拆分，已合入 `main`；2026-12-22 确认完成（服务端无权时统一提示「没有执行此操作的权限」） |
| FEAT-008 | `client` / `service` / `internal/gui` / `cmd/ts3cli` | `P2` | 频道基础管理：支持创建频道/子频道、编辑频道（名称/话题/描述/密码/音质模式/人数上限/类型）、删除频道（含强制删除选项与确认弹窗） | `全平台` | `feat/admin-basic` → `main` | `540dcc2` (PR #15)<br>`dadbdb9` (merge) | `已完成` | 由 `FEAT-005` 第一批拆分，已合入 `main`；2026-12-22 确认完成（`channelcreate`/`channeledit` 按 TS3 协议传明文密码） |
| FEAT-009 | `client` / `service` / `internal/gui` / `cmd/ts3cli` | `P2` | 分组、密钥与服务器设置管理：支持成员服务器组/频道组分配（过滤模板与查询组）、权限密钥生成/一键复制/列表/删除（与 `FEAT-001` 闭环）、编辑服务器设置（名称/欢迎消息/公告及模式/密码/最大人数/最低安全等级）及封禁记录查看/添加/删除 | `全平台` | `feat/admin-groups-tokens-server` → `main` | `889a2bf`<br>[PR #16](https://github.com/dplcz/wespeak/pull/16)<br>`ae37b1c` (merge) | `已完成` | 由 `FEAT-005` 第二批拆分；兼容 `token*` 与 `privilegekey*` 回退，`serveredit` 后自动刷新 `servergetvariables` 同步最新属性；2026-12-22 确认测试通过（合并原 `FEAT-009`–`011`，含封禁弹窗下拉框布局修复） |
| FEAT-010 | `client` / `service` / `internal/gui` | `P2` | 显示成员头像并支持上传个人头像 | `全平台` | `feat/bookmarks-privilege-keys-avatars` → `main` | `e7362ce`<br>`2e5a3d9`<br>[PR #18](https://github.com/dplcz/wespeak/pull/18)<br>`3814488` (merge) | `已完成` | @whit3mperial 从 `FEAT-005` 拆出。[CI](https://github.com/dplcz/wespeak/actions/runs/51026612585) 通过。本地 TCP 回环、头像预览及取消已通过；2026-12-23 确认验收通过 |
| FEAT-011 | `client` / `service` / `internal/gui` | `P1` | 下载并缓存自定义图标（`/icon_<id>`），在频道树、分组徽标与详情栏展示服务器/频道/分组/成员图标 | `全平台` | `feat/icons-and-channel-move` → `main` | `1d2a24c`<br>`d9e7782`<br>[PR #22](https://github.com/dplcz/wespeak/pull/22)<br>`e9fbfa3` (merge) | `已完成` | 2026-12-23 复用 `client/avatar.go` TCP FileTransfer 通道新增 `DownloadIcon`（64 KiB 上限）与 `service.GetIcon`（限并发 4、解码限 512px、缩放至 ≤32px PNG），补齐 `ServerSummaryDTO.IconID`；`store.IconBitmap` 按需缓存（上限 128、并发 2、失败退避 1 分钟、跳过 ≤1000 内建图标）；在频道树、聊天顶栏、分组弹窗与三态详情栏展示并支持失败回退及常见 TS3 内建分组图标（100/200/300/500/600）矢量回退；[CI](https://github.com/dplcz/wespeak/actions/runs/51292300452) 通过，2026-12-23 确认实机测试通过 |
| FEAT-012 | `client` / `service` / `internal/gui` | `P1` | 频道文件浏览器与通用文件传输（接入 `ftgetfilelist`、`ftcreatedir`、`ftdeletefile`、`ftrenamefile`、`ftlist`、`ftstop` 与 `notifyfilelist*`） | `全平台` | `-` | `-` | `已搁置` | 2026-12-23 由 `FEAT-005` 拆出，**需人工评估后再开发**；支持浏览频道文件目录、上传/下载文件、进度展示与取消传输（独立于头像专用路径，需严格校验路径与大小上限） |
| FEAT-013 | `client` / `service` / `internal/gui` | `P1` | 接入 `channelmove`，支持有权限的管理员调整频道父级与同级排序（`order`） | `全平台` | `feat/icons-and-channel-move` → `main` | `1d2a24c`<br>`d9e7782`<br>[PR #22](https://github.com/dplcz/wespeak/pull/22)<br>`e9fbfa3` (merge) | `已完成` | 2026-12-23 新增 `client.MoveChannel`（防自身/子孙成环；同父级排序走 `channeledit` 的 `channel_order` 以规避 TS3 错误码 770，跨父级走 `channelmove` 并对竞态 770 自动回退 `channeledit`）与 `service.MoveChannel`，`bridge.go` 记录 `EventChannelMoved` 活动日志并刷新树顺序；桌面端频道树支持独立 `channelDragPayload` 三段拖拽（顶部/子频道/底部，与 `UI-004` 成员拖拽解耦），频道右键菜单与详情栏提供「上移」「下移」「移动/排序频道…」及 `MoveChannelModal`，补强 TS3 错误提示与错误码展示；[CI](https://github.com/dplcz/wespeak/actions/runs/51292300452) 通过，2026-12-23 确认实机测试通过 |
| FEAT-014 | `internal/gui/components` / `internal/gui/store` | `P1` | BBCode 富文本安全渲染：解析聊天消息、频道描述与服务器欢迎/公告中的 `[url]`、`[b]`、`[i]`、`[u]`、`[color]`、`[img]` 等常用 TS3 标签 | `全平台` | `feat/bbcode-safe-render` → `main` | `7a5b1bb`<br>[PR #23](https://github.com/dplcz/wespeak/pull/23)<br>`aaa37ab` (merge) | `已完成` | 2026-12-23 新增 `store/bbcode_image.go`（`http`/`https` 协议白名单、拒绝脚本/本地路径/私有与回环 IP 及 DNS 重绑定/重定向绕过、2 MiB/8s/2048px/512×384 缩放限制、`Proxy: nil`、会话级有界 LRU 缓存与并发 3 限流及失败退避）、`components/bbcode.go`（支持 `[b]`/`[i]`/`[u]`/`[s]`/`[color]`/`[size]`/`[url]`/`[img]`/`[code]`/`[noparse]`/`[quote]`/`[center]`/`[left]`/`[right]`/`[hr]` 及裸链接自动识别，含嵌套容错、尺寸钳位与线性时间保护）和 `components/bbcode_render.go`，接入聊天消息/戳一戳、频道说明及服务器欢迎语/公告。已通过 `go test ./internal/gui/...`、`go vet ./internal/gui/... ./cmd/ts3gui ./cmd/ts3android` 与 `go build ./cmd/ts3gui`，2026-12-23 确认实机测试通过并随 `v0.2.1` 发布 |
| FEAT-015 | `client` / `service` / `internal/gui` | `P2` | 完善服务器欢迎与横幅协议：连接后按 `virtualserver_hostmessage_mode` 触发 `modal` 弹窗与 `modalquit` 自动断连提示，并透出展示 `HostBanner` / `HostButton` | `全平台` | `feat/hostmessage-banner-button` → `main` | `2baeaf7`<br>[PR #29](https://github.com/dplcz/wespeak/pull/29)<br>`57edd8e` (merge) | `已完成` | 2026-12-24 已实现协议层 `modalquit` 强断连（不启动语音、不重连、`ErrCodeHostMessageQuit`）、`EventReady` `log`/`modal`（重连去重、延后 `PrivilegeKeyModal`、禁 `EventServerUpdated` 自踢）、弹窗级 `[img]`、URL `u.User` 拦截、`HostBanner`（`ChatStage` 可折叠限高条、`ui.ScaleDown`/`FillBox`/`Contain`、`30s` 下限防抖刷新与无闪烁替换）及 `HostButton`（图标+无图链接回退+详情卡）与 `ts3mock`/`ts3cli` 同步；2026-12-25 确认实机测试通过（PR #29 已合入 `main`，待随下一版本发布）。 |
| FEAT-016 | `client` / `service` / `internal/gui` | `P2` | 闭环频道指挥官（`IsChannelCommander`）与录音状态（`IsRecording`）：在界面展示两者标识，并支持通过 `clientupdate` 切换自身频道指挥官状态 | `全平台` | `feat/ts3-admin-directory-and-offline-mail` → `main` | `54f7375`、`27db2bf`<br>[PR #20](https://github.com/dplcz/wespeak/pull/20)<br>`6644fab` (merge) | `已完成` | @whit3mperial 实服已验证切换自身指挥官并恢复原状，录音和指挥官标识通过界面测试；已随 `v0.2.1` 发布，2026-12-24 确认测试通过。 |
| FEAT-017 | `client` / `service` / `internal/gui` | `P2` | 扩展频道与服务器高级编辑参数：`ChannelParams` 补齐图标/所需发言与订阅权重/默认频道/读音名/子族上限/加密开关/删除延迟；`ServerEditParams` 补齐横幅与按钮/图标/加密模式/最低版本/默认分组/防刷屏与投诉阈值 | `全平台` | `feat/ts3-admin-directory-and-offline-mail` → `main` | `54f7375`、`27db2bf`<br>[PR #20](https://github.com/dplcz/wespeak/pull/20)<br>`6644fab` (merge) | `已完成` | @whit3mperial 增量提交、部分写入失败与权限提示通过隔离测试，已随 `v0.2.1` 发布；2026-12-24 确认实机测试通过（横幅/按钮的前端渲染展示另见 `FEAT-015`）。 |
| FEAT-018 | `client` / `service` / `internal/gui` | `P2` | 接入客户端数据库与检索（`clientdb{list,info,find,edit,delete}`、`clientget*`、`clientfind`、`channelfind`），支持按昵称/UID 查成员与离线管理 | `全平台` | `feat/ts3-admin-directory-and-offline-mail` → `main` | `54f7375`、`27db2bf`<br>[PR #20](https://github.com/dplcz/wespeak/pull/20)<br>`6644fab` (merge) | `已完成` | @whit3mperial 实服按昵称、UID、在线 ID、数据库 ID 及频道名等 7 项查询及隔离环境编辑/删除均已验证，已随 `v0.2.1` 发布；2026-12-24 确认实机测试通过。 |
| FEAT-019 | `client` / `service` / `internal/gui` | `P2` | 接入离线消息（`message{list,get,add,del,updateflag}` 与 `notifymessage*`），支持收发、已读标记、删除及未读提示 | `全平台` | `feat/ts3-admin-directory-and-offline-mail` → `main` | `54f7375`、`27db2bf`<br>[PR #20](https://github.com/dplcz/wespeak/pull/20)<br>`6644fab` (merge) | `已完成` | @whit3mperial 实服自发自收、读正文、标已读、删除、未读提示与草稿保留均已验证，已随 `v0.2.1` 发布；2026-12-24 确认双账号实机测试通过。 |
| FEAT-020 | `voice/pipeline` / `voice/audio` / `service` / `internal/gui` | `P2` | 桌面端可选软件回声消除（AEC），改善外放扬声器通话时的回声问题 | `Windows` / `Linux` / `macOS` | `feat/desktop-acoustic-echo-cancellation` → `main`<br>`refactor/aec-pbfdaf` → `main` | `fa9037c`、`591b0c2`、`9aff837`<br>`1bd2dbe`、`295e948`<br>[PR #21](https://github.com/dplcz/wespeak/pull/21)<br>`acdf2b6` (merge)<br>`27f909d`<br>[PR #28](https://github.com/dplcz/wespeak/pull/28)<br>`5a2a7e5` (merge) | `已完成` | @whit3mperial 默认关闭。初版（PR #21）随 `v0.2.1` 发布，后续实机排查发现旧版 4 ms 门控 NLMS 无法覆盖真实多径尾音（`+4.12 ms`）且 Windows WASAPI 播放环缺少整帧写入保护。2026-12-24 [PR #28](https://github.com/dplcz/wespeak/pull/28)（`27f909d` / `5a2a7e5`）重构为纯 Go 零分配双滤波 PBFDAF（80 ms 尾长、5 ms 前导）+ 回声感知 RES/NLP，补齐 Windows WASAPI `WriteAll` 保护与多径回归测试，[CI 7/7 通过](https://github.com/dplcz/wespeak/actions/runs/51555506875)；72 s 实机验证（48 kHz，0 overrun / 0 underflow，锁定 `88.2 ms`，纯回声压至 `-77.5 ~ -80.9 dBFS`，双讲无削弱）已确认通过，待随下一版本发布。 |
| FEAT-021 | `internal/gui/components` / `internal/gui/store` / `internal/gui/views` | `P2` | 输入时根据用户指令自动补全完整的 BBCode 标签（如输入 `[b`、`[url`、`[color`、`[img` 等提示并补全成对标签与光标定位），并支持聊天框上下方向键切换最近已发消息 | `全平台` | `feat/bbcode-autocomplete` → `main` | `a015199`<br>[PR #26](https://github.com/dplcz/wespeak/pull/26)<br>`f88c60c` (merge) | `已完成` | 2026-12-24 新增 `components/bbcode_complete.go`（对齐 `FEAT-014` 15 个标签、40 个命名色与安全字号；支持 `[` 与 `/` 前置空字符/空白触发及文中自带字符抑制，含开标签/属性值/LIFO 闭合栈、防重复闭合与 rune 偏移计算）和 `components/bbcode_input.go`（`ui.Overlay` + `AttachTo` + `KeepFocus`、`!Composing()` IME 保护、`OnTextKey` + `ReplaceText` 保留撤销栈与 `.Changed()`、移动端 ≥36px 触控行高与 `KeyBack` 仅关浮层），接入聊天框、戳一戳弹窗、频道说明、欢迎消息与服务器公告；同时新增 `GUIPrefs.ChatHistoryLimit`（默认 20，0–200 可配，`0` 关闭）、按标签页隔离的 `ChatTab.SentHistory`/`SentRevision` 及设置页「聊天」卡片，补全浮层开启时 `↑`/`↓` 优先操作浮层，收起时切换最近已发消息并保护未发草稿。已通过 `go test ./internal/gui/... ./cmd/ts3gui/...`、`go vet ./internal/gui/... ./cmd/ts3gui ./cmd/ts3android` 与 `go build -o NUL ./cmd/ts3gui`，2026-12-24 确认测试通过。 |
| FEAT-022 | `internal/gui` / `internal/androidvoice` | `P2` | 手机端通话界面增加快捷切换扬声器（免提 / 听筒 / 蓝牙等音频路由）的按钮与状态反馈 | `Android` | `-` | `-` | `未完成` | 2026-12-24 新增；底层 `WeSpeakAudioController.kt` 与 `internal/androidvoice/bridge_android.go` 已提供 `ListRoutes` / `SetRoute`（API 31+ `setCommunicationDevice` 及 API 26–30 扬声器/SCO 回退）与 `OnRoutesChanged`，待补齐手机端快捷切换入口与交互状态同步。 |
| FEAT-023 | `internal/gui/store` / `service` | `P2` | 头像、自定义图标与 BBCode 图片持久化磁盘缓存：将三者从会话级内存缓存升级为有界 LRU 磁盘缓存（图标按 `(serverUID, iconID)`、头像按 `avatarHash`、远端图按 URL SHA-256，设容量上限与失败退避），缩短重连首屏渲染时间并节省流量 | `全平台` | `-` | `-` | `未完成` | 2026-12-24 新增；当前 `store/icon.go`、`store/avatar.go`、`store/bbcode_image.go` 在断线重连/重启后全部重下（TCP `30033` / HTTPS）。 |
| FEAT-024 | `client` / `service` / `internal/gui` | `P2` | 补齐完整分组与权限矩阵管理：分阶段接入 `permissionlist`、`permoverview`、`permfind`、`permreset`、`servergroup*`、`channelgroup*`、`channel*perm*`、`client*perm*` 及对应 `notify*` 通知（先做只读权限概览与组列表，再做增删改分组与权限值编辑 UI） | `全平台` | `-` | `-` | `未完成` | 2026-12-24 由 `FEAT-005` 拆出；目前仅支持成员分组分配与少数频道数值权限写入，与官方 TS3 尚差 40+ 条权限/分组命令。 |
| FEAT-025 | `service` / `internal/gui/store` | `P3` | 多服务器并发会话与语音焦点切换：将 `service.App` 从单一 `session *activeSession` 演进为多会话映射并实现统一的语音焦点仲裁与界面标签切换 | `全平台` | `-` | `-` | `已搁置` | 2026-12-24 由 `FEAT-005` 拆出；改动横跨 `service/app.go` 与 `internal/gui/store/`，待核心单会话功能收口后排期。 |
| FEAT-026 | `client` / `service` / `internal/gui` | `P3` | 社交与运维小协议收口：补齐发送侧 `clientchatclosed`（并检查 `clientchatcomposing` 兼容性）、投诉管理（`complain{add,del,delall,list}` 与 `notifycomplainlist`）、临时密码（`servertemppassword*`）、服务器日志查看（`logview` / `notifyserverlog`）及 `bandelall` | `全平台` | `-` | `-` | `未完成` | 2026-12-24 新增；接收侧 `notifyclientchatcomposing` / `notifyclientchatclosed` 已接入，其余为官方 TS3 客户端尚未覆盖的低频/运维协议项。 |
| FEAT-027 | `storage` / `service` / `internal/gui` | `P3` | 本地敏感凭据加密保护：基于 `storage/protector.go` 现有 `SecretProtector` 扩展点接入可选主密码或系统钥匙串（OS Keyring），保护身份私钥与书签密码 | `全平台` | `-` | `-` | `未完成` | 2026-12-24 新增；当前仅实现依赖 `0600` 文件权限的 `PlaintextProtector`。 |
| FEAT-028 | `internal/gui/sounds` / `service` | `P3` | 支持外部音效包切换与自定义提示音配置 | `全平台` | `-` | `-` | `已搁置` | 2026-12-24 由 `FEAT-005` 拆出；内置 29 个提示音已于 M6 落地并完成无损压缩（`TASK-007`）。 |
| FEAT-029 | `internal/vlan` / `client` / `cmd/ts3vlan` / `service` / `internal/gui` / `storage` | `P3` | 实验性频道虚拟局域网（自建可控 TS3 小服，2–4 人规模）：`plugincmd` 控制面 + `VoiceWhisper(NP=0)` E2EE 数据面（抽象 `DataPlane` 便于后续切换独立中继）；先实现无驱动应用层端口转发/Ping 基准，验收达标后优先实现 Windows L3 TUN | `桌面/CLI（排除 Android / iOS）`（Phase 3/TUN 仅 `Windows`） | `feat/vlan-phase0-probe` → `main`<br>`feat/vlan-desktop-gui` → `main` | [PR #32](https://github.com/dplcz/wespeak/pull/32)<br>`4ae4182` (merge)<br>`e9c4571`<br>[PR #33](https://github.com/dplcz/wespeak/pull/33)<br>`a085e59` (merge) | `已完成` | 2026-12-25 新增；设计方案见 [EXPERIMENTAL_CHANNEL_VLAN.md](EXPERIMENTAL_CHANNEL_VLAN.md)。Phase 0–4（路线 A + 加固项 + 管理员 `-tun` 复核）已通过 [PR #32](https://github.com/dplcz/wespeak/pull/32) 合入 `main`（`4ae4182`）。2026-12-26 桌面端 GUI 接入已通过 [PR #33](https://github.com/dplcz/wespeak/pull/33) 合入 `main`（`a085e59`）：双条件自动开关（本地启用 + 频道名 `_vlan` 结尾，无手动启停按钮，不向服务端持久化）、固定最优预设（标准 `1280 B / 250 pps / 200 KB/s`，可选高吞吐 `AllowJumbo / 320 KB/s` 默认关）、`embed_wintun` 方案 A 释放与 [build-ts3gui-vlan.ps1](../scripts/build-ts3gui-vlan.ps1)（不入库 `wintun.dll`）、频道内提醒与 2 s `DataPing` 质量监控浮层、`WintunSetLogger` 诊断日志、`cmd/ts3vlan` 非 `-debug` 输出 `WARNING:`；并修复闭源 `ts3server` 在 `client_input_muted=1` 或 `client_output_muted=1` 时丢弃 `VoiceWhisper` 导致 100% 丢包的问题（`_vlan` 期间保持本机静音/闭麦，离开后恢复服务端标志）。双机实测与静音/闭麦回归通过；CI（`51924873042`）6/7 通过（macOS runner 排队 15 分钟超时取消，未执行任何步骤）。Batch 2（MC `4445` 广播发现、端口转发/测速面板、无麦/无扬声器硬件复核）按需另行排期。 |

---

## 6. 其他待处理事项（TASK）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| TASK-001 | `ci` / `release` | `P1` | 将 BlackHole 回环和应用启动检查设为 macOS CI 必过项，允许切换 ARM64 镜像。 | `macOS` / `CI` | `fix/macos-ci-reliability` → `main`<br>`chore/ci-macos-runner-and-docs-filter` → `main` | `71f6dca` (`v0.2.0-rc.1`)<br>`8f7a9a2` (`v0.2.0-rc.2`)<br>`e508894`<br>`b0d1089`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge)<br>`9fcb7ea`<br>[PR #24](https://github.com/dplcz/wespeak/pull/24)<br>`9e413fe` (merge) | `待测试` | @whit3mperial · 2026-12-22 [四端发布](https://github.com/dplcz/wespeak/actions/runs/50866528115)通过。[macOS 15 集成验证](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231423)实际完成 48 kHz 双声道回环，应用持续运行 3 秒。2026-12-24 [PR #24](https://github.com/dplcz/wespeak/pull/24)（`9e413fe`）将默认运行器调整为 `macos-latest`（保留 `macos-15` 手动切换）并跳过仅文档变更的 CI，[PR #24 CI 7/7 通过](https://github.com/dplcz/wespeak/actions/runs/51349174251)，`main` 多次全量 CI（如 [51507135322](https://github.com/dplcz/wespeak/actions/runs/51507135322)）亦通过；待持续观察主分支稳定性。 |
| TASK-002 | `docs` | `P3` | 清理 `docs/DEVELOPMENT_PLAN.md` 中过时的 `*.wav` 被 `.gitignore` 忽略待办说明（29 个提示音与例外规则已入库） | `文档` | `main` | `v0.2.0` 文档同步 | `已完成` | `.gitignore` 已配置 `!internal/gui/sounds/assets/*.wav` 且 29 个音频资源已入库，已同步清理 `docs/DEVELOPMENT_PLAN.md` |
| TASK-003 | `scripts` / `release` | `P2` | 评估并接入 macOS Developer ID 代码签名与 Apple 公证流程，消除 Gatekeeper 拦截提示 | `macOS` | `-` | `-` | `未完成` | 当前 `scripts/build-macos.sh` 仅做本地临时签名（`codesign --sign -`）；需 Apple Developer 账号与 CI Secrets |
| TASK-004 | `service` / `scripts` | `P2` | 将签名清单和应用内手动更新扩展至 macOS 与 Linux，新增安装前复验与启动失败回滚。 | `macOS` / `Linux` | `feat/macos-linux-auto-update` → `main` | `bdea536`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge) | `待测试` | @whit3mperial · 2026-12-22 [macOS 应用包](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231423)和 [Linux 可执行文件](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231439)安装与模拟启动失败回滚均通过。`v0.2.1` 四端发布清单 `latest.json` 已就绪，待使用正式发布包验证下载、重启和配置保留。 |
| TASK-005 | `ci` / `release` | `P1` | 新增 macOS `TestCoreAudioLoopback`（BlackHole）、`.app` Artifact 上传、可选 `VERSION` 注入及多端 GUI 自动发布流水线 | `CI` / `全平台` | `main` | `71f6dca`<br>`8f7a9a2` (`v0.2.0-rc.2`) | `已完成` | 所有 CI 任务已通过，`v0.2.0-rc.2`（`8f7a9a2`）起已由三端进一步扩展为四端（含 Android `arm64` APK）自动发布 |
| TASK-006 | `cmd/ts3gui` / `internal/gui` / `ci` | `P2` | `egoist/mygo` 框架大版本迁移（`v0.11.1` → `v1.0.0-beta.14+` / `v1.0`）：从立即模式 `*ui.Context` + `win.Invalidate()` 重构至 Retained 树 + `ui.Signal` + `style` 属性，同步将 Linux 构建/CI 升级至 GTK 4 + Vulkan 并启用 `-tags mygo_nowebview` | `全平台` / `CI` | `-` | `-` | `未完成` | 与 `FEAT-004` Phase A1 加速路径解耦，独立分支实施：`mygo migrate-ui -write` 批量改写 + 手工处理根视图 `Revision` Signal、焦点/热键捕获、双向绑定控件与 `Tester` 测试；完成后可为 Android 解锁 `mygo.PresentSheet`、`VelocityTracker`/TalkBack 修复及 `android.gradle.mirror` |
| TASK-007 | `internal/gui/sounds` / `service` | `P2` | 无损压缩 29 个内嵌提示音，PCM 缓存未命中时在后台解压。 | `全平台` | `perf/embedded-audio-size` → `main` | `18636fd`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge) | `已完成` | @whit3mperial · 2026-12-22 逐字节还原通过，资源由 4,153,260 减至 2,160,195 字节。[缓存并发测试](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231757)通过；2026-12-23 确认验收通过 |
| TASK-008 | `internal/gui/views` / `internal/gui/desktop` | `P2` | 收紧 `cmd/ts3android` 编译边界，移除对 `internal/gui/desktop` 的无条件依赖：当前 `views/app_view.go` 仅因 `KeyNameFromUIKey` / `UIKeyFromName`（且只在 `runtime.GOOS != "android"` 分支执行）import 了 `desktop`，导致 `tray.go`、`shortcuts.go`、`icon.go` 等参与 Android 编译 | `Android` / `全平台` | `fix/pulse-timeout-and-desktop-boundary` → `main` | `0d61752` (PR #13)<br>`4d62285` (merge) | `已完成` | 已拆分 `hold_keys_desktop.go`（`!android`）与 `hold_keys_android.go`（`android`），新增 `TestAndroidDoesNotImportDesktopPackage` 及 CI `android-build` 传递依赖门禁，PR #13/#14 的 Android CI 均已通过 |
| TASK-009 | `voice/btaudio` / `voice/audio` | `P3` | 隔离蓝牙模拟后端与 AAudio 转换代码，保留桌面离线测试。 | `全平台` | `chore/audio-build-boundaries` → `main` | `a52a86f`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge) | `已完成` | @whit3mperial · 2026-12-22 [四端依赖、AAudio 离线和蓝牙竞态检查](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231757)通过。模拟后端已移入 `internal/ts3mock`，外部测试需自行注入 `Backend`；2026-12-23 确认验收通过 |
| TASK-010 | `voice/pipeline` | `P3` | 条件编译剥离 Android 端 `rnnoise-go/model` 权重模型，进一步减小 APK 体积 | `Android` | `-` | `-` | `已搁置` | 前置条件：确认 Android 端彻底放弃软件降噪可选开关、仅使用系统硬件 AEC/NS 后再启用 build tag 裁剪；当前仍保留可选开关 |
| TASK-011 | `cmd/ts3android` / `scripts` / `docs` | `P2` | 接入 Android Release Keystore 签名与证书校验，将 APK 纳入四端清单，补充后台通话指南。 | `Android` / `CI` / `文档` | `feat/android-release-signing` → `main` | `ce9df4d`<br>`04c2f30`<br>[PR #17](https://github.com/dplcz/wespeak/pull/17)<br>`d2329cf` (merge) | `待测试` | @whit3mperial · 2026-12-22 [一次性密钥重签名、异常拒绝](https://github.com/dplcz/wespeak/actions/runs/51001427827/job/157455231542)和四端清单验证通过。`v0.2.1` APK 仍为调试签名，待维护者配置正式签名并验证覆盖安装及[五类系统的后台通话](ANDROID_BACKGROUND_CALLS.md)。 |
| TASK-012 | `internal/crypto` / `internal/packet` / `transport` | `P2` | UDP 语音与 AES-128-EAX 热路径零分配优化：新增 `EAXEncryptTo`/`EAXDecryptTo` 复用缓冲并结合 `sync.Pool`/栈数组消除 `ParseS2C`、`C2SHeader.Encode` 与 `EAX` 每包堆分配，补齐 `session.cache` 旧 `genID` 清理与 `go test -bench` 基准 | `全平台` | `perf/task-012-packet-crypto-alloc` → `main` | `c9fa958`<br>[PR #31](https://github.com/dplcz/wespeak/pull/31)<br>`f5bd8b7` (merge) | `已完成` | 2026-12-25 已合入 `main`：新增 `EAX*To`（手写 `eaxCTR` + `eaxScratchPool` 消除 `[16]byte` 接口逃逸）、`Session.EncryptC2STo`/`DecryptS2CTo`（栈 `tmp[70]` 与每 `(dir,pType)` 保留近 3 代 `genID` 自动淘汰）、`C2SHeader.WriteTo`/`EncodeTo` 与 `ParseS2CTo`；`transport` TX/RX/Ping/Pong 全链路复用栈缓冲（`OnVoice` 文档化回调期有效并在 `voice_test` 拷贝）；Windows amd64 基准：`EncodeTo` `0 B / 0 allocs`、`ParseS2CTo` `0 B / 0 allocs`、`EAXEncryptTo`/`DecryptTo` 由 `672 B / 11 allocs` 降至 `512 B / 1 alloc`（仅剩标准库 `aes.NewCipher` 按包密钥展开）、`HandleVoiceEncrypted` `512 B / 1 alloc`、`SendVoiceEncrypted` `1190 B / 13 allocs` → `1031 B / 3 allocs`（其余 2 allocs 为 Windows `net.UDPConn.Write`）。 |
| TASK-013 | `transport` / `voice/codec` / `internal/gui` | `P3` | 边缘协议兼容性收敛：完成旧版 TS3 `< 3.1`（`initivexpand`）握手实测验证，并对不支持的 Speex/CELT 历史语音编码频道给出友好降级提示 | `全平台` | `-` | `-` | `已搁置` | 2026-12-24 新增；当前 `voice/codec/codec.go` 仅支持 `OpusVoice` / `OpusMusic`，历史协议兼容暂作低优先级储备。 |

---

## 7. UI 修复（UI）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| UI-001 | `cmd/ts3gui` | `P2` | 点击收藏后，空心五角星变为金色实心五角星 | `全平台` | `main` | `efcbd4a` | `已完成` | 2026-12-22 实机确认通过（重启持久化修复另见 `BUG-004`） |
| UI-002 | `cmd/ts3gui` | `P2` | 在设置中添加一个音频设置的入口 | `全平台` | `main` | `efcbd4a` | `已完成` | 2026-12-22 实机确认通过 |
| UI-003 | `internal/gui/components` / `internal/gui/store` | `P2` | 在频道树中为每个用户显示一个小头像 | `全平台` | `fix/ui-003-004-tree-avatar-drag` → `main` | `22b7a5a`<br>[PR #22](https://github.com/dplcz/wespeak/pull/22)<br>`e9fbfa3` (merge) | `已完成` | 2026-12-23 在 `channel_tree.go` 成员行复用 `AvatarBadge` + `AppStore.ClientAvatar`（桌面 22px / 移动端 26px，替代原状态圆点，保留说话/悄悄话光环），保持按需加载并在无头像/加载失败时回退首字；[CI](https://github.com/dplcz/wespeak/actions/runs/51292300452) 通过，2026-12-23 确认实机测试通过 |
| UI-004 | `internal/gui/components` / `internal/gui/store` | `P2` | 对有管理员权限的用户，将移动其他用户到指定频道的交互改为长按拖动，不再通过右键菜单选择，并移除成员右键菜单中的移动频道相关选项 | `全平台` | `fix/ui-003-004-tree-avatar-drag` → `main` | `22b7a5a`<br>[PR #22](https://github.com/dplcz/wespeak/pull/22)<br>`e9fbfa3` (merge) | `已完成` | 2026-12-23 移除成员右键菜单中的「拉到我所在频道」「移动到其他频道…」入口；透出 `ClientDTO.CanMove`（基于 `notifyclientpermhints` 的 `ClientPermissionHintMoveClient`，未下发时放行由服务端鉴权并提示「没有执行此操作的权限」）；桌面端直接复用 `ui.Outline` 原生 `DragRows`/`DragLabel` 支持按住拖动（拖至目标频道行或其成员行释放即可移动，`Escape` 取消），移动端长按进入目标频道点选移动模式（不劫持列表纵向滚动）；保留 `inspector.go` 详情面板「拉到当前频道」「移动频道」按钮作为辅助入口；[CI](https://github.com/dplcz/wespeak/actions/runs/51292300452) 通过，2026-12-23 确认实机测试通过 |
| UI-005 | `internal/gui/components` / `internal/gui/store` / `internal/gui/views` | `P2` | 所有编辑与设置界面中，内容有未保存修改时显示动画或颜色提示（保存成功后消除），且点击保存后不直接关闭界面 | `全平台` | `-` | `-` | `未完成` | 2026-12-24 新增；需统一排查 `ServerEditModal`（已有 `Dirty` 状态）、`ChannelEditorModal`（已有 `initial` 快照比对）、设置页及其他编辑弹窗（如成员数据库描述、书签/身份编辑等），保持保存后留在当前页面并同步重置未保存态与提示反馈。 |

---

## 8. 变更与归档记录（可选）

当某个版本正式发布后，可将已验收完成的条目从上方表格迁至此区域以保持主表精简。

| 归档版本 | 归档日期 | 涵盖条目 ID | 备注 |
| :--- | :--- | :--- | :--- |
| `v0.1.2` | `2026-12` | M1–M5 及 PR #1–#9 | 历史详情见 [DEVELOPMENT_PLAN.md](DEVELOPMENT_PLAN.md) 与 Git 提交历史 |
| `v0.2.0` | `2026-12-22` | `BUG-001`–`003`、`FEAT-002`–`004`、`FEAT-007`–`008`、`TASK-002`、`TASK-005`、`TASK-008`、`UI-001`、`UI-002` | 四端（Windows/Linux/macOS/Android）正式版发布；`FEAT-007`、`FEAT-008` 已确认完成；`FEAT-001`、`BUG-004` 已合入 `main`（PR #14–#15）待回归，`TASK-001` 待观察 CI 稳定后移除 `continue-on-error: true` |
| `v0.2.1` | `2026-12-23` | PR #16–#18、PR #20–#23；已完成：`BUG-004`–`005`、`FEAT-001`、`FEAT-006`、`FEAT-009`–`011`、`FEAT-013`–`014`、`FEAT-016`–`020`、`TASK-007`、`TASK-009`、`UI-003`–`004` | 四端正式版发布（`aaa37ab`），`latest.json` 首次覆盖全部四端（Android APK 仍为调试签名）；`TASK-001`、`TASK-004`、`TASK-011` 待测试。后续 `main`（2026-12-24 ~ 2026-12-25）已合入 PR #24–#29（含 PR #27 播放环整帧写入与对齐恢复、PR #28 PBFDAF+RES/NLP 重构、PR #29 `HostMessage`/`HostBanner`/`HostButton`；`BUG-006`–`008`、`FEAT-015`、`FEAT-017`–`021` 已全部确认测试通过，待随下一版本发布）。 |
