# XEHN Windows v4.6.16 发布说明

## 核心优化：智能路由与国内办公/内网直连加速

针对连接链式出口（如 `WARP → 自定义出口`）并启用系统代理后，国内办公软件（企业微信、微信、QQ、钉钉、飞书、WPS 等）及公司/本地内网变慢的问题，参考 `21stware/bowel` 的分流与开发者网络设计，完成以下优化：

1. **Windows 系统代理内网绕过列表扩展（`internal/core/proxy_windows.go`）**
   - 开启系统代理时，自动在 `ProxyOverride` 写入 `localhost`、`127.*`、`10.*`、`172.16.*`–`172.31.*`、`192.168.*`、`169.254.*` 以及 `*.local`、`*.lan`、`*.home`、`*.home.arpa`、`*.localdomain`、`*.intranet`、`*.corp`、`*.internal`、`*.ts.net` 等通配符（遵守 WinINET 2000 UTF-16 上限并与原有用户绕过项合并，写入受限时优雅降级为 `<local>`）。
   - 重复连接或异常恢复时自动剥离自身写入的绕过项，避免污染原始代理快照。

2. **内置 AI / Google Gemini / Antigravity / 开发代理规则与国内办公直连规则（`routing_rules.go`）**
   - 设置页「分流规则」新增开关：**内置 AI / Gemini / 开发代理规则**（默认开启，在「黑名单」和「绕过大陆」模式生效），内置 Google Gemini、Antigravity、Google 核心认证/API、OpenAI、Claude、Cursor、Copilot、Windsurf、GitHub、npm、Docker、PyPI 等服务域名。
   - 「绕过大陆」模式在 `GEOSITE,cn` 之前内置企业微信、微信、QQ、钉钉、飞书、WPS 等国内办公直连域名，避免因 `geosite:cn` 漏网子域名被送进慢速链式出口。
   - 自定义「直连域名」「代理域名」支持增强语法（完全兼容原有逗号分隔域名后缀）：
     - 域名后缀：`example.com`、`*.example.com`
     - 进程名：`app:Antigravity.exe`、`app:WeChat.exe`、`PROCESS-NAME,Cursor.exe`（存在进程规则时自动启用 `find-process-mode: strict`，无进程规则保持 `off`）
     - 关键词：`keyword:gemini`、`DOMAIN-KEYWORD,antigravity`
     - 精确域名：`full:api.example.com`、`DOMAIN,oa.corp.cn`
     - IP / CIDR：`10.20.0.0/16`、`192.168.50.10`
     - GeoSite：`geosite:openai`

3. **DNS 分流与 TUN 内网保护（`client.go`）**
   - 启用 `use-system-hosts: true`。
   - 「绕过大陆」与「黑名单」模式增加 `direct-nameserver` + `direct-nameserver-follow-policy: true`，并将内网后缀（`+.local`、`+.lan`、`+.corp`、`+.intranet`、`+.internal`、`+.ts.net` 等）的 `nameserver-policy` 指向 `system`（操作系统本地 DNS）。
   - 「黑名单」模式下，默认域名解析走国内 DoH（不经过慢速链式出口），仅用户「代理域名」和内置 AI/Gemini/Antigravity/开发域名通过 `nameserver-policy` 走海外 DoH 防污染。
   - TUN 模式新增 `route-exclude-address` 排除 RFC1918/回环/链路本地网段，扩展 `fake-ip-filter` 覆盖常见内网后缀。

## 推荐用法

- **场景：公司内网 + 国内办公软件全直连，只让 Gemini / Antigravity / AI / GitHub 走代理**
  1. 打开「设置」→「分流规则」→「规则预设」选择 **黑名单**。
  2. 保持 **内置 AI / Gemini / 开发代理规则** 为开启状态。
  3. 如需追加其他软件或域名，在「代理域名」填写如 `app:Antigravity.exe, custom.example.com`，重新连接即可生效。
- **场景：仅绕过国内与内网，其余海外站点默认走代理**
  - 「规则预设」选择 **绕过大陆**，国内办公/内网与大陆 IP 自动直连，Gemini/Antigravity/海外服务自动走代理。
