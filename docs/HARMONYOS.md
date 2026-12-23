# WeSpeak 在 HarmonyOS NEXT 上的前台语音预览

[FEAT-011](ISSUE_TRACKER.md) 面向 arm64 手机。工程使用 HarmonyOS 5.1.0（API 18）编译，最低兼容版本声明为 5.0.0（API 12）。云端已生成并检查未签名 HAP，**尚未在鸿蒙真机安装或通话**。最低兼容版本、设备音频和公网连接都需要实测。此版本不进入正式 Release。

## 目前能做什么

- 输入 TS3 地址、昵称和可选的服务器密码。默认仅收听，无需麦克风授权。首次连接时在应用私有目录 `filesDir` 创建身份，后续连接沿用该身份。清除应用数据会删除它。
- 需要发言时，在连接前打开「连接后开麦」。拒绝授权仍可收听。通话中的「闭麦」停止发送语音，采集设备可能仍处于打开状态。要释放麦克风，请退出通话。
- 在「成员」查看发言和闭麦状态，在「频道」加入公开或带密码的频道。一次只能连接一台服务器。
- 退出、切到后台或页面隐藏时取消连接并释放音频设备。返回前台需手动重连。若上次连接仍在解析域名或关闭设备，请稍后再试。

页面使用 ArkUI，通过异步 Node-API 调用 Go 服务层。OHAudio 使用系统默认设备，以 48 kHz、16 位 PCM 采集单声道、播放双声道。原生回调通过环形缓冲区与 Go 语音引擎交换音频。当前没有后台保活、手动音频路由、聊天、身份导入或服务器管理界面。

## 在 Windows 或 macOS 上准备真机调试

1. 在 [HarmonyOS 工作流](https://github.com/dplcz/wespeak/actions/workflows/harmony.yml) 选择对应提交的成功构建，下载 `WeSpeak-harmonyos-arm64-unsigned` 并解压。构建产物保留 14 天。**未签名 HAP 不能直接安装**。
2. 检出同一提交。用 ZIP 工具打开 `WeSpeak-harmonyos-arm64-unsigned.hap`，把其中的 `libs/arm64-v8a/` 解压到 `cmd/ts3harmony/entry/libs/arm64-v8a/`。确认目录下同时有 `libwespeak.so` 和 `libwespeak_core.so`。如果修改了 Go 或 C 代码，先重建原生库。
3. 在 DevEco Studio 打开 `cmd/ts3harmony/`，安装工程所需的 SDK 并同步依赖。连接已开启开发者模式和 USB 调试的 arm64 手机。使用自己的开发者账号及匹配应用标识的调试签名，在 IDE 中构建并运行 `entry`。示例包名为 `org.wespeak.client`，若使用自己的应用标识，需在本地同步修改 `AppScope/app.json5`。
4. 调试签名、证书、密码和设备信息仅留在本机。提交代码前检查 `build-profile.json5` 等工程文件，避免提交 IDE 写入的私有配置。

## 在 Linux x86_64 上构建

准备 Bash、JDK 17、Python 3、curl、tar、unzip、binutils 和常用构建工具。预留约 10 GiB 磁盘空间。首次运行需联网下载工具链和 Go 依赖。在仓库根目录执行

```sh
bash scripts/setup-harmony.sh "$PWD/build/harmony"
bash scripts/build-harmony.sh
```

工具链默认安装在 `build/harmony/`，不替换系统 Go。安装脚本对[华为命令行工具 5.1.0.840](https://repo.huaweicloud.com/openharmony/ohpm/5.1.0/) 和 [Go-HMOS 1.27.5-hmos.2](https://github.com/ZxillyFork/go-hmos-build/releases/tag/go1.27.5-hmos.2) 的下载文件核对 SHA-256。Go-HMOS 是社区维护的实验性 Go 分支。已有相同工具链时可设置 `HARMONY_TOOLS` 指向 `command-line-tools` 目录，`HARMONY_GO` 指向该分支的 `go` 可执行文件，跳过安装步骤。

构建脚本只为原生库设置 `GOOS=openharmony`、`GOARCH=arm64` 和 `CGO_ENABLED=1`，使用 `ohos,osusergo` 标签。它会把两个库放进 `entry/libs/arm64-v8a/`，调用 Hvigor 编译 ArkTS，再检查 HAP。输出为 `dist/WeSpeak-harmonyos-arm64-unsigned.hap`。重新核对产物可运行

```sh
python3 scripts/verify-harmony.py dist/WeSpeak-harmonyos-arm64-unsigned.hap
```

## 验收清单

云端使用模拟 TS3 服务、虚拟设备、页面逻辑测试和 C 队列测试覆盖连接、切换、取消、权限降级及音频帧传递。打包检查覆盖权限、ArkTS 字节码、arm64 原生库依赖和导出符号。以上检查不能验证设备能否加载原生库或实际听到声音。

真机验收请使用获准测试的服务器及第二个客户端，记录设备型号、系统版本、提交号、音频设备和结果。请勿附上服务器密码、身份私钥或签名文件。

| 场景 | 通过条件 |
| --- | --- |
| 冷启动与网络 | 安装后能打开首页。分别用 IP 和域名连接，错误密码有提示，修正后能进入。重启再连时服务器看到同一身份。 |
| 仅收听 | 默认不弹麦克风授权框。主动打开开麦选项后拒绝授权，仍能听见对端，对端听不到本机声音。 |
| 双向通话 | 授权后与第二个客户端互相说话，确认双向可听。闭麦后对端听不到，重新开麦后恢复。 |
| 切换频道 | 验证公开频道、错误和正确的频道密码。失败时保留原频道，成功后成员和声音切换到新频道。 |
| 中断与恢复 | 插拔耳机、发生系统音频中断、断网或服务端断开时检查声音及界面状态，确认可以退出并再次连接。 |
| 前后台 | 在授权、连接中和通话中分别取消或切后台，再测试锁屏。核对系统麦克风指示和服务器在线列表，确保旧请求不会重新开麦，回到前台需手动重连。 |
