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
| BUG-001 | `voice/audio` | `P2` | `linux-core-test` 的 `TestPulseLoopback` 偶发 `PulseAudio initialization timed out`（`pulse_devices_linux.go` 硬编码 3s 超时，且未区分 context/operation/stream 阶段与状态码；CI 启动 `pulseaudio` 后未等待 `pactl info` 就绪） | `Linux` / `CI` | `-` | `-` | `未完成` | 重跑 CI 可通过（2026-12-20）；建议给 `await()` 增加阶段与状态日志、适当放宽超时并在 CI 增加就绪检查 |
| BUG-002 | `voice/pipeline` | `P1` | RNNoise 降噪下大音量麦克风突变会导致过度下压与失真 | `全平台` | `fix/rnnoise-loud-mic-ducking-distortion` → `main` | `9759174` (PR #10) | `已完成` | 通过净空缩放、温和下压上限、快速释放与单次软限幅修复，已随 `v0.2.0-rc.1` 打包 |
| BUG-003 | `voice` / `service` | `P1` | 取消试麦或切换设备后，迟到完成的旧设备打开请求可能泄露音频流 | `全平台` | `feat/macos-linux-audio-ptt` → `main` | `ba90e6a` (PR #11)<br>`c370c1d` (merge) | `已完成` | 已补充竞态测试并合入 `main` |

---

## 5. 新特性（FEAT）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| FEAT-001 | `client` / `service` / `cmd/ts3gui` / `cmd/ts3cli` | `P2` | 支持已连接后在线兑换权限密钥（接入 `tokenuse` / `privilegekeyuse` 与 `virtualserver_ask_for_privilegekey` 自动弹窗提示） | `全平台` | `-` | `-` | `未完成` | 当前已支持连接时通过 `client_default_token` 携带密钥；协议结构与 `book.AskForPrivilegekey` 已就绪，仅缺上层接线与 UI |
| FEAT-002 | `voice/audio` / `cmd/ts3gui` | `P1` | 原生 macOS 音频后端（Core Audio + Audio Queue）、Quartz 全局按住说话与临时签名 `.app` 构建 | `macOS` | `feat/macos-linux-audio-ptt` → `main` | `352fd40`<br>`5da37ed`<br>`c370c1d` (PR #11)<br>`71f6dca` (`v0.2.0-rc.1`) | `待测试` | 已通过 CI 离线渲染与签名校验；缺真机验证麦克风/输入监控 TCC 弹窗、Metal UI、耳返、设备热插拔与蓝牙耳机切换 |
| FEAT-003 | `voice/audio` / `voice/btaudio` / `cmd/ts3gui` | `P1` | 原生 Linux 音频后端（PulseAudio/PipeWire）、X11/Wayland Portal 按住说话与 BlueZ 手机蓝牙音频接收 | `Linux` | `feat/macos-linux-audio-ptt` → `main` | `74ad2b8`<br>`25af3bd`<br>`71c2f79`<br>`c370c1d` (PR #11) | `已完成` | Linux 实机主流程已测试通过；实体手机蓝牙 A2DP 播放与各发行版 Wayland 弹窗表现可按需补充记录 |
| FEAT-004 | `cmd/ts3android` / `internal/gui` / `voice/audio` | `P2` | Android 平台接入（基于 `egoist/mygo v0.11.1` 加速路径：Phase A1 抽离 `internal/gui/`、新增零插件 `cmd/ts3android/` 入口与 CI APK 打包；后续推进 Phase A2 AAudio 原生音频 + Kotlin 前台保活与 Phase A3 触控 UI） | `Android` | `feat/android-phase-a1` | `0b02052`<br>`c8d4894` (Phase A1) | `进行中` | 方案见 [ANDROID_INTEGRATION_PLAN.md](ANDROID_INTEGRATION_PLAN.md)；Phase A1 路径 2 迁移、契约门禁与 `android-build` CI 已落代码，待 CI 产出首个 `WeSpeak-android-arm64` APK 并做横屏/平板真机冒烟；与 `TASK-006`（`mygo v1.0` 迁移）解耦 |
| FEAT-005 | `protocol` / `service` / `cmd/ts3gui` | `P3` | M7 远期扩展：TCP 文件与头像传输（端口 `30033`）、频道与权限管理 UI、多会话并发与语音焦点切换、AEC 回声消除、外部音效包 | `全平台` | `-` | `-` | `已搁置` | 规划详见 [DEVELOPMENT_PLAN.md](DEVELOPMENT_PLAN.md)，按实际需求拆分为独立 `FEAT` 条目后再启动 |

---

## 6. 其他待处理事项（TASK）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| TASK-001 | `ci` / `release` | `P1` | 跟进 `v0.2.0-rc.1` Pre-release 三端构建与 `macos-audio` BlackHole 虚拟回环、冒烟启动日志；确认稳定后移除 `ci.yml` 中两处 `continue-on-error: true` | `macOS` / `CI` | `main` | `71f6dca` (`v0.2.0-rc.1`) | `待测试` | macOS 临时签名包首次打开提示测试者执行 `xattr -cr /Applications/WeSpeak.app` |
| TASK-002 | `docs` | `P3` | 清理 `docs/DEVELOPMENT_PLAN.md` 中过时的 `*.wav` 被 `.gitignore` 忽略待办说明（29 个提示音与例外规则已入库） | `文档` | `-` | `-` | `未完成` | 核实位置：`docs/DEVELOPMENT_PLAN.md` M6 待收尾项 |
| TASK-003 | `scripts` / `release` | `P2` | 评估并接入 macOS Developer ID 代码签名与 Apple 公证流程，消除 Gatekeeper 拦截提示 | `macOS` | `-` | `-` | `未完成` | 当前 `scripts/build-macos.sh` 仅做本地临时签名（`codesign --sign -`）；需 Apple Developer 账号与 CI Secrets |
| TASK-004 | `service` / `scripts` | `P2` | 扩展应用内更新清单 `latest.json` 与自更新适配至 macOS / Linux（当前仅收录 `windows-amd64`） | `macOS` / `Linux` | `-` | `-` | `未完成` | 需同步调整 `scripts/release_manifest.go` 与 `service/update_service.go` |
| TASK-005 | `ci` / `release` | `P1` | 新增 macOS `TestCoreAudioLoopback`（BlackHole）、`.app` Artifact 上传、可选 `VERSION` 注入及三端 GUI 自动发布流水线 | `CI` / `全平台` | `main` | `71f6dca` | `已完成` | 所有 CI 任务已通过，已推送 `v0.2.0-rc.1` 触发预发布构建 |
| TASK-006 | `cmd/ts3gui` / `internal/gui` / `ci` | `P2` | `egoist/mygo` 框架大版本迁移（`v0.11.1` → `v1.0.0-beta.14+` / `v1.0`）：从立即模式 `*ui.Context` + `win.Invalidate()` 重构至 Retained 树 + `ui.Signal` + `style` 属性，同步将 Linux 构建/CI 升级至 GTK 4 + Vulkan 并启用 `-tags mygo_nowebview` | `全平台` / `CI` | `-` | `-` | `未完成` | 与 `FEAT-004` Phase A1 加速路径解耦，独立分支实施：`mygo migrate-ui -write` 批量改写 + 手工处理根视图 `Revision` Signal、焦点/热键捕获、双向绑定控件与 `Tester` 测试；完成后可为 Android 解锁 `mygo.PresentSheet`、`VelocityTracker`/TalkBack 修复及 `android.gradle.mirror` |

---

## 7. UI 修复（UI）

| ID | 模块 | 优先级 | 事项描述 | 影响平台 | 分支 | Commit | 状态 | 负责人/备注 |
| :--- | :--- | :---: | :--- | :--- | :--- | :--- | :---: | :--- |
| UI-001 | `cmd/ts3gui` | `P2` | 点击收藏后，空心五角星变为金色实心五角星 | `全平台` | `main` | `efcbd4a` | `待测试` | 已通过单测与无头渲染测试，待实机确认视觉效果 |
| UI-002 | `cmd/ts3gui` | `P2` | 在设置中添加一个音频设置的入口 | `全平台` | `main` | `efcbd4a` | `待测试` | 已通过单测与无头渲染测试，待实机确认跳转与布局 |

---

## 8. 变更与归档记录（可选）

当某个版本正式发布后，可将已验收完成的条目从上方表格迁至此区域以保持主表精简。

| 归档版本 | 归档日期 | 涵盖条目 ID | 备注 |
| :--- | :--- | :--- | :--- |
| `v0.1.2` | `2026-12` | M1–M5 及 PR #1–#9 | 历史详情见 [DEVELOPMENT_PLAN.md](DEVELOPMENT_PLAN.md) 与 Git 提交历史 |
