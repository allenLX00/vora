# XEHN Windows v4.6.11 — 自定义代理出口（强制 WARP 前置）

基线：上一轮交付的 **v4.6.10** 源码（基于 v4.6.9 + 夜间连接/守护稳定性修复）。

## 功能

在「设置 → 出口与启动」新增 **自定义代理出口**：

1. 打开“出口代理地址”输入框，填写形如以下任一格式：
   - `http://用户名:密码@服务器:端口`
   - `socks5://用户名:密码@服务器:端口`
   - `socks5h://用户名:密码@服务器:端口`
   - `socks://用户名:密码@服务器:端口`
2. 打开“自定义代理出口”开关，客户端会先建立 WARP 前置，再把远端 HTTP/SOCKS5 代理作为最终出口。
3. 该出口只支持 **WARP 模式 + IPv4 + 非嵌套基础协议**（wg / awg / masque）。订阅模式、WARP-in-WARP（GOOL）和 MASQUE-in-MASQUE 会禁用或拒绝该功能，避免出现“未经 WARP 前置”或第三层隧道。

## 强制经 WARP 前置

- 生成的 mihomo 配置中，WARP 基础出站作为独立 proxy 渲染；自定义 HTTP/SOCKS5 出站带 `dialer-proxy: "<WARP 基础 proxy 名>"`，因此连接远端代理服务器的 TCP 流一定先走 WARP，**没有从本机/中国大陆 IP 直连远端代理的路径**。
- 该流程不走订阅模式，也不接受嵌套协议；`DIRECT` 路由预设下验证会失败并报错，不会静默直连。
- 远端代理服务器建议直接填写 IPv4；解析器拒绝 IPv6 字面量，因为当前 WARP 前置按 IPv4 单栈验证。

## 验证与安全

- 接入既有隔离门禁：候选 WARP 基础 + 自定义出口在隔离入口上先完成真实 HTTPS、下载吞吐、出口 IPv4 核对；释放隔离组后再次独立核对出口 IP。
- 第三方 FFraud/IPure/IPPure 评分在可用时展示在状态/日志中，但不作为拦截用户自选代理的条件；出口 IP 一致性和真实数据面验证仍是强制的。若 IPPure 不可用，会保留仅含 IP 的证据对象，避免守护误判。
- 完整代理 URL（含账号密码）只保存在本机 `settings.json` 的 `custom_exit_url` 和当前会话 `state.json` 的 `repair_config.custom_exit_url` 中，供重连/守护恢复使用；界面、状态栏、日志、`relayRow` 和自定义出口状态字段只保存/显示脱敏后的 `scheme://host:port`。
- 地址解析错误不会回显原始 URL，避免把内嵌密码带进日志或弹窗；建议直接填写 IPv4 服务器地址。若填写域名，mihomo 可能通过 `proxy-server-nameserver` 解析该域名（DNS 查询本身可能走本机网络），但实际连接远端代理的 TCP 流仍由 `dialer-proxy` 强制经 WARP。
- 自定义出口纳入健康守护：`gatedSession`、`sameHealthSession`、L0 复查、出口 IP 变化后的门禁重放、`optionsFromState` 和 `giveUp` 清理均已接入；恢复时通过 `repairCustomExitWithOptions` 重新建立 WARP 前置 + 自定义出口，优先使用 WARP 端点缓存，失败后按既有策略重新扫描。

## CLI

新增 `-custom-exit <URL>` 参数，便于命令行或自动化验证：

```powershell
.\xehn.exe connect -p wg -custom-exit "socks5://user:pass@203.0.113.10:2299"
```

CLI 同时传入其它出口开关时，自定义出口优先（其它出口模式会在进入自定义出口流程前清除）。

## 测试与核验

- 新增 `custom_exit_test.go`：URL 解析（含 `%40` 密码转义）、非法输入拒绝、IPv6 字面量拒绝、脱敏 URL、WARP 前置 `dialer-proxy` 渲染、设置互斥与订阅模式禁用、会话标签/relay 行。
- 另外复核了 `client.go` 渲染/路由/门禁分支、`connect.go` 状态与收尾清理、`health*.go` 恢复路径、`r11_gate.go` 隔离组目标、GUI 设置页/仪表盘/连接参数。
- 本机没有 Go 工具链：未执行 `go test`、未编译 EXE、未做真实远端代理连通测试、未推送 GitHub。需在具备 Go 1.26.3 的环境或 GitHub Actions 中运行 `go test ./... -count=1` 后构建验证。

## 建议验收

1. 在 WARP 模式、IPv4、协议 wg/awg/masque 下，填写实际 HTTP 与 SOCKS5 两种代理地址，确认首页出口方式显示 `WARP → scheme://host:port`，状态行 `session=...-CustomExit`、`relay=scheme://host:port` 且不含凭据。
2. 断开 WARP 基础后确认自定义出口不可达，不会改走本机直连；查看生成配置中自定义出口块含 `dialer-proxy` 指向 WARP 基础 proxy。
3. 切换到订阅模式、GOOL、MASQUE-in-MASQUE，确认自定义出口开关禁用/连接被拒绝。
4. 连接后让守护运行一段时间，确认健康探测、出口 IP 变化后的复验和自动恢复不会丢失自定义出口模式。
5. 在 `settings.json` 中确认 `custom_exit`、`custom_exit_url` 持久化，重启 GUI 后能恢复显示（地址仍脱敏）并复用配置。
