# bt_test — Windows Bluetooth A2DP Sink Pure-Go PoC (Phase 1)

独立实验子模块（仿照 `wca_test/`），用于验证 WeSpeak 在 **`CGO_ENABLED=0`、零外部依赖** 条件下，通过纯 Go 直接调用 Windows WinRT `Windows.Media.Audio.AudioPlaybackConnection` 将电脑模拟为蓝牙音频接收设备（A2DP Sink），从而播放已配对手机的媒体音频。

## 环境要求

- **Windows 10 Version 2004 (Build 19041) 或更高版本 / Windows 11**
- 电脑具备可用蓝牙适配器，且手机已在 **Windows 设置 → 蓝牙和其他设备** 中完成配对
- Go 1.22+（`CGO_ENABLED=0`，无需任何 C/C++ 工具链）

## 构建与验证步骤

```powershell
cd bt_test
$env:CGO_ENABLED = "0"

# 1. 静态检查与基础单测
go vet ./...
go test -v ./...

# 2. 编译纯 Go 可执行文件
go build -o bt_test.exe .

# 3. 枚举支持 A2DP Sink 的已配对蓝牙设备
.\bt_test.exe -list

# 4. 连接第 1 台设备（默认启用 Core Audio 路由唤醒：OpenAsync 成功后自动短暂切换默认输出设备再切回）
.\bt_test.exe -index 1

# 5. 调整路由切换停留时间（默认 250ms；若部分声卡切换较慢可适当拉长到 400ms~500ms）
.\bt_test.exe -index 1 -bounce-delay 400ms

# 6. 对比测试：关闭 Core Audio 路由唤醒
.\bt_test.exe -index 1 -bounce-audio=false

# 可选：开启二次握手策略（默认关闭）
.\bt_test.exe -index 1 -double-open=true -reopen-delay 1200ms

# 可选：被动模式（只注册接收端，不主动发起连接，从手机蓝牙列表点选电脑连接）
.\bt_test.exe -index 1 -passive
```

> 整个生命周期（设备枚举、`StartAsync`、`OpenAsync`、Core Audio 路由唤醒与保活监听）均支持按 `Ctrl+C` 随时安全取消；即使在路由切换期间中断也会强制恢复原默认输出设备，并执行 `IClosable::Close()` 释放连接。

## Phase 1 重点验收项

1. **枚举正常**：`-list` 能正确列出已在 Windows 配对的手机设备名及 `DeviceId`。
2. **Core Audio 路由唤醒验证**：使用默认 `-bounce-audio=true` 连续重启程序，验证无需手动打开音量合成器即可稳定出声（注：需系统存在至少 2 个已启用的音频播放设备）。
3. **与 WeSpeak 并发混音**：同时运行 `WeSpeak.exe` 进行 TeamSpeak 语音通话，验证手机音频与 TS3 语音在电脑耳机中正常叠加、无爆音或崩溃。
4. **蓝牙耳机冲突观测**：若电脑同时连接蓝牙耳机并在 TS3 开麦（触发 HFP），记录是否出现卡顿或断流，作为 Phase 2 UI 警告提示的实测依据。
5. **干净退出**：任意阶段按下 `Ctrl+C` 后触发 `IAsyncInfo::Cancel()` / `IClosable::Close()` 与 `Release()`，手机媒体音频通道立即断开，无残留僵尸连接。
