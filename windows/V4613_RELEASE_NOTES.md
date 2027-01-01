# XEHN Windows v4.6.13 — 托盘图标恢复、TEMP 兜底与 SmartScreen 说明

基线：v4.6.12。

## 1. 系统托盘图标失败

### 原因

- 日志 `创建托盘图标失败: Shell_NotifyIcon` 是 Windows API `Shell_NotifyIcon(NIM_ADD)` 返回失败。它通常发生在：
  - 当前 Windows 会话没有运行 Explorer（没有任务栏/通知区域），例如远程自动化会话、Server Core/精简系统、Explorer 正在重启；
  - 程序在任务栏尚未就绪时启动（例如开机自启早于 Explorer）；
  - 极少数情况下是桌面/安全软件限制了通知区域。
- 原实现只重试 5 次 × 400ms（约 2 秒），随后永久标记失败；如果 Explorer 稍后才启动，图标也不会再出现。同时日志把 Walk 的整段 goroutine 堆栈一起打印出来，看起来像程序崩溃。

### 修复

- 前 6 次按 0.4 / 0.8 / 1.6 / 3.2 / 5 / 5 秒退避重试；之后每 5 秒持续重试，Explorer 恢复后可自动补建托盘图标，并记录“系统托盘图标已创建”。
- 若当前会话没有 `Shell_TrayWnd`（任务栏窗口），日志明确写“未检测到 Windows 任务栏（Explorer 未运行）”，不再只显示 `Shell_NotifyIcon`。
- 日志只输出简短原因，不再附带整段堆栈。
- 没有托盘图标时 GUI 仍可正常使用，关闭窗口会直接退出（否则窗口隐藏后将无法找回）。
- 若你的正常桌面会话里仍然失败，请先确认任务管理器里存在 `explorer.exe`，或在命令行执行 `tasklist | findstr explorer`；若不存在，启动 `explorer.exe` 后程序会自动补建托盘图标。

## 2. TEMP 访问被拒绝

### 原因

- 日志中的 `xehn-geo-probe-*.yaml: Access is denied`、`mkdir ...\Temp\warp-probe...: Access is denied` 说明进程无法在系统 TEMP 下创建文件/目录。
- 这会连锁导致 Geo 数据校验失败、Core 能力探测误报“核心文件存在却无法运行时”、Geo 自动修复失败。

### 修复

- 启动时调用 `ensureWritableTempDir()`：实际尝试在系统 TEMP 创建临时目录；失败时依次尝试：
  1. `<WARP_CLIENT_HOME 或 exe 所在目录>\tmp`
  2. `<exe 目录>\tmp`
  3. `<用户缓存目录>\xehn\tmp`
- 找到可写目录后设置 `TMP` / `TEMP` / `TMPDIR`，后续 Geo 探测、Core 能力探测、OpenVPN 探测都使用该目录。
- 如果所有候选都不可写，则保持原样并继续报错（需要检查安全软件/磁盘权限）。

## 3. SmartScreen“Windows 已保护你的电脑 / 发布者未知”

这不是程序逻辑错误，而是 Windows 对**未签名且带网络来源标记（Mark-of-the-Web）**的 exe 的提示：

- 新下载的 ZIP 被浏览器写入“来自 Internet”标记，解压出的 `xehn.exe` 继承该标记；新版本哈希没有历史信誉，SmartScreen 就会提示“发布者未知”。
- 之前的版本没有弹窗，通常是因为旧 ZIP 已被解除锁定、旧 exe 已积累信誉，或当时没有经过会写入 MOTW 的下载路径。

### 解除方法（任选）

1. 在解压**之前**，右键 ZIP → 属性 → 勾选“解除锁定”→ 确定，再解压运行。
2. 已经解压时，在解压目录执行（PowerShell）：

   ```powershell
   Get-ChildItem -Path ".\XEHN" -Recurse -File | Unblock-File
   ```

3. 已出现 SmartScreen 弹窗时：点击“更多信息”→ “仍要运行”（仅在你信任文件来源时）。

### 长期方案

- 使用 Authenticode 代码签名证书对 `xehn.exe` 签名并加时间戳；OV/EV 证书可让 SmartScreen 显示发布者并逐步建立信誉。没有证书时无法从程序内部消除该提示。

## 验证状态

- 新增 `tempdir_test.go`，覆盖不可用 TEMP 的回退与可写检查。
- 托盘重试逻辑已静态复核；本机没有 Explorer 任务栏，无法实机验证托盘图标恢复。
- 本机没有 Go 工具链：未执行 `go test`、未编译 EXE、未做真机托盘/SmartScreen 验证，也未推送 GitHub。
