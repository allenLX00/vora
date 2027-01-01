# Changelog

All notable changes to **XEHN Windows** will be documented in this file.

## v4.6.19 托盘与系统代理权限提示

- 点击「−」或「×」将窗口收进系统托盘，连接保持运行。左键点击托盘图标可恢复窗口，右键菜单中的「退出」可结束程序。
- 托盘图标沿用主窗口图标。创建或显示失败时，「−」仍能最小化到任务栏，「×」会直接退出，避免窗口隐藏后无法找回。
- 若程序处于 Windows 低完整性级别且无法创建托盘图标，界面和日志会提示原因，避免反复重试。Explorer 启动较晚时仍会自动重试。
- 若同时出现托盘创建失败和设置系统代理时要求授权，请把可信的完整便携包重新解压到当前用户的普通目录，例如 `%LOCALAPPDATA%\XEHN`，退出旧版后从新目录启动。低完整性目录可能让程序无法写入当前用户的代理设置。此版本保留 Windows 权限检查，TUN 模式和受策略限制的代理操作仍可能需要授权。

## v4.6.18 MASQUE 端点与 SNI 修复（借鉴 usque-app）

- 将 MASQUE 默认 SNI 从 `consumer-masque.cloudflareclient.com` 改为 `speed.cloudflare.com`（与 usque-app `DEFAULT_SNI` 一致）：实测旧 SNI 下官方 `.2` 端点经 H2/TCP 握手全部被拒（`no MASQUE endpoint passed data`），新 SNI 下 H2/H3 均可正常通过数据面。
- 补齐 MASQUE H3 IPv4 端点池：新增 `162.159.199.1/32`、`162.159.199.2/32`，与 usque-app `endpoints.rs` 的 Free 池候选（198/199 两段的 `.1`/`.2`）对齐，修复此前只扫描 198 段漏掉可用 199 端点的问题。
- 重写 MASQUE H2 候选地址生成（`masqueH2Candidates`）：始终优先包含固定 `.2` 端点（`162.159.198.2`、`162.159.199.2` 及 IPv6 `2606:4700:103::2`、`104::2`），排除只提供普通 HTTPS 证书的 `.1` 地址，并从每个 `/24` 的 `.3`–`.252` 范围采样；`-full` 时覆盖完整 `.3`–`.252`。修复原先默认随机抽 5 个 `/24` 地址导致 H2 扫描常出现 0/1 个结果、且可能抽中 `.1` 的问题。
- 新增 `masque_endpoints_test.go` 覆盖默认 SNI、199 H3 端点与 H2 候选（固定 `.2`、排除 `.1`、sample/full 数量与 IPv6 固定端点）。
- 说明：本机当前 2.4 GHz WLAN 直连 Cloudflare 实测上限约 2.6–5.7 Mbps，尚无法在本地验证 ≥10 Mbps；本次发布先修复与 usque-app 的已验证差异。

## v4.6.17 单实例唤醒修复（“已在运行”但无托盘/无窗口）

- 修复开启多份/残留后台进程时再次启动 XEHN 只弹出“XEHN 已在运行（可能在系统托盘中），请在托盘图标上点左键打开窗口”而无窗口、无托盘图标可点的死路问题：`claimSingleInstance` 在互斥量被占用时不再仅靠固定标题 `FindWindow`，改用 `EnumWindows` 枚举顶层窗口，同时匹配 `xehn*.exe` 进程与隐藏/最小化窗口，恢复显示并通过 `AttachThreadInput`、`SetForegroundWindow` 与短暂置顶强制唤起窗口。
- 当互斥量被占用但确实找不到窗口（残留后台进程、窗口尚未创建或旧进程卡死）时，不再直接退出：短暂轮询等待正在退出的实例释放互斥量；仍失败则列出其他 `xehn*.exe` 进程，弹窗询问“是否结束残留进程并重新打开 XEHN？”，结束残留进程后自动接管单实例互斥量并继续启动；若残留进程为管理员权限无法结束，则提示以管理员身份运行或强制打开新窗口。
- 修复提权重启（切换到 TUN 模式时 `relaunchElevated`）和自更新重启（`finishUpdate`）时旧进程尚未退出、新进程即被旧互斥量挡住的竞态：交接前主动释放 `xehn-single-instance` 互斥量；更新重启前设置 `u.quitting = true` 确保窗口真正关闭退出而不是再次隐藏进托盘。
- 新增 `instance_windows_test.go` 覆盖 `isXEHNProcessName` 对 `xehn.exe`、`xehn (1).exe`、`XEHN-v4.6.17-windows-amd64.exe` 等进程名的识别。

## v4.6.16 智能路由与国内办公/内网直连优化

- Windows 系统代理绕过列表扩展：`SetSystemProxy` 自动写入 `localhost`、`127.*`、`10.*`、`172.16.*`–`172.31.*`、`192.168.*`、`169.254.*` 以及 `*.local`、`*.lan`、`*.home`、`*.home.arpa`、`*.localdomain`、`*.intranet`、`*.corp`、`*.internal`、`*.ts.net` 等通配符（遵守 WinINET 2000 UTF-16 上限并合并用户原有绕过项，受限时优雅降级至 `<local>`），避免本地与公司内网绕行 `127.0.0.1:7890`。
- 新增 `routing_rules.go`：内置 AI / Google Gemini / Antigravity / 开发代理服务规则（参考 `21stware/bowel`），并在设置页「分流规则」提供「内置 AI / Gemini / 开发代理规则」开关（默认开启，适用于黑名单与绕过大陆模式）；同时在绕过大陆模式内置企业微信、微信、QQ、钉钉、飞书、WPS 等国内办公直连规则。
- 自定义规则语法增强：「直连域名」「代理域名」兼容原有逗号分隔域名后缀，并新增支持 `app:Antigravity.exe` / `PROCESS-NAME,...` 进程规则（命中时自动启用 `find-process-mode: strict`）、`keyword:` 关键词、`full:` 精确域名、`IP/CIDR` 与 `geosite:`。
- DNS 分流与 TUN 内网保护：启用 `use-system-hosts: true`；绕过大陆与黑名单模式增加 `direct-nameserver` + `direct-nameserver-follow-policy: true` 并将内网后缀走 `system` 本地 DNS；黑名单模式下默认域名改走国内 DoH、仅代理域名与内置 AI/Gemini/开发域名走海外 DoH；TUN 模式新增 `route-exclude-address` 排除私网段。
- 新增 `routing_rules_test.go` 与 `V4616_RELEASE_NOTES.md`。

## v4.6.15 自定义出口低速重试与速度门槛

- 自定义出口连接不再接受首个“能通但很慢”的结果：实测出口速度低于 384 KB/s 时，继续按 WARP 原始速度顺序尝试下一个更快前置；候选不足 3 个时重复尝试最快前置，最多 3 次验证，最终取实测最快的可用路径。
- 重试期间延迟设置系统代理，选定最快路径后再统一接管，避免浏览器/系统流量短暂落到低速出口；若最后一次尝试比之前更慢或失败，会恢复此前实测最快的核心配置后再提交连接。
- 该改动针对 v4.6.14 日志中“WARP 前置 12~15 Mbps、但自定义出口实测 71/95 KB/s”的场景：前置已经很快，低速来自自定义代理路径的瞬时拥塞，重新建立路径可恢复到 489~555 KB/s 一档；若代理持续低于门槛，3 次后仍会选择其中最快的一次连接，不会无限重试。

## v4.6.14 端点列表修复与 WARP 测速口径修正

- 扫描缓存改为跟随便携目录：`cache.DefaultPath()` 在设置 `WARP_CLIENT_HOME` 时使用 `<WARP_CLIENT_HOME>\cache.json`，不再固定写 `%APPDATA%\xehn\cache.json`。修复受限会话/便携目录下扫描结果无法持久化，导致每次连接重复扫描、模式页“WARP 端点 0 / 可用 0”的问题。
- 扫描缓存写入失败不再静默忽略：新扫描与测速缓存写回失败都会在日志中明确记录具体错误，便于判断是权限、占用还是安全软件拦截。
- 修正 WARP 原始速度的统计口径：`speedTestMulti` 之前返回的是 4 条并发流各自的单流中位数，日志显示 1.1–3.3 Mbps 实际对应约 4.4–13.2 Mbps 的聚合 WARP 吞吐；现改为乘以并发流数后输出聚合 Mbps，与 Speedtest 口径一致。端点快慢排序相对关系不变，仅修正显示数值与比较基准。
- 新增 `speed_aggregate_test.go`、`internal/cache/defaultpath_test.go`。

## v4.6.13 托盘图标恢复与临时目录兜底

- 系统托盘创建失败不再只重试约 2 秒：前 6 次按 0.4/0.8/1.6/3.2/5/5 秒退避，之后每 5 秒持续重试；Explorer/任务栏稍后启动或重启后可自动补建图标并记录“系统托盘图标已创建”。若当前会话根本没有 Explorer/任务栏，日志会明确提示“未检测到 Windows 任务栏（Explorer 未运行）”，GUI 仍可正常使用，关闭窗口会直接退出。
- 托盘错误日志不再输出 Walk 的整段 goroutine 堆栈，只保留简短原因；`SetVisible` 失败时释放半成品 NotifyIcon 后进入同一重试流程。
- 启动时检查系统 TEMP 是否真正可创建目录/文件；若 `%TEMP%` 被重定向到不可写位置或 ACL 异常，自动切换到 `<应用目录>\tmp`、`<exe目录>\tmp` 或用户缓存目录，并同步设置 `TMP/TEMP/TMPDIR`。修复此前 TEMP 不可写导致的 Geo 数据校验失败、Core 能力探测误报“核心存在却无法运行”、Geo 自动修复失败等连锁错误。
- 新增 `tempdir.go`、`tempdir_test.go`；托盘与临时目录改动均不涉及代理/自定义出口链路。
- 说明：Windows SmartScreen 的“已保护你的电脑 / 发布者未知”是系统对未签名且带网络来源标记（Mark-of-the-Web）exe 的提示，不是程序逻辑错误；解除方法见 `V4613_RELEASE_NOTES.md`。长期消除需要 Authenticode 代码签名证书。

## v4.6.12 自定义出口速度优先（WARP 前置测速）

- 自定义出口连接默认强制 `endpoint_rank=speed`：建立自定义出口前先由现有 WARP 端点测速流程测量候选前置（最多 5 个）的原始稳态吞吐（多流中位数，写入端点扫描缓存 6 小时），按原始 WARP 吞吐从高到低选择前置，再在其上接自定义 HTTP/SOCKS5 出口；避免“首个可用但较慢”的 `8.47.69.72` 抢占更快的 `8.39.125.161`。
- 对未测得原始 WARP 吞吐的候选（例如测速失败或超出前 5 个测速名额），使用 `custom-exit-bases.json` 中按“WARP 端点 + 脱敏出口地址”记录的自定义出口端到端历史速度兜底；该文件只含端点、速率和时间，不含代理凭据。
- 自定义出口验证载荷由通用 128 KiB 提高到 512 KiB（超时 25 秒），减少高 RTT 双跳链路下 TCP 慢启动导致的测速低估；连接成功日志同时显示所选 WARP 前置、出口地址、出口 IP 与实测速度。
- 新增 `custom_exit_speed.go`、`custom_exit_speed_test.go`，覆盖原始 WARP 速度优先排序、未测端点兜底、按代理隔离的速度记忆与探测参数。

## v4.6.11 自定义代理出口（WARP 前置）

- 「设置 → 出口与启动」新增“自定义代理出口”：支持填写 `http://user:pass@host:port`、`socks5://user:pass@host:port`、`socks5h://...`、`socks://...` 形式的远端代理地址，支持用户名/密码认证；界面、状态和日志只显示脱敏后的 `scheme://host:port`，完整地址保存在本机设置与本次会话的修复配置中。
- 自定义出口始终经 WARP 前置出站：生成的 mihomo 配置把远端 HTTP/SOCKS5 代理的 `dialer-proxy` 指向当前 WARP 基础出站，不提供直连中国大陆 IP 的路径；订阅模式、WARP-in-WARP/MASQUE-in-MASQUE 嵌套协议和 DIRECT 模式均拒绝启用。
- 自定义出口接入既有隔离验证、真实 HTTPS/下载验证与出口 IPv4/独立复验；第三方 FFraud/IPure/IPPure 评分只展示，不因评分阻断用户自选代理，但保留出口 IP 一致性与隔离门禁。连接成功后可被自动健康守护检查和分级恢复，恢复优先使用本机 WARP 端点扫描缓存并支持重新扫描。
- 新增 `-custom-exit <URL>` 命令行参数，供 CLI/自动化验证使用；新增 `custom_exit_test.go`，覆盖地址解析、认证与脱敏、WARP 前置渲染、设置互斥和订阅模式禁用。

## v4.6.10 夜间连接与守护稳定性

- 后台健康守护改用轻量存活探测：依次尝试 `http://api.ipify.org`（明文 HTTP 返回出口 IP）、`https://speed.cloudflare.com/meta`（HTTPS 元数据兜底），最后才用 `http://www.gstatic.com/generate_204` 做无元数据存活兜底；2xx 且无出口 IP 的 204 也视为数据面存活，不再把慢速失败误判为断线。出口 IP 会在探测源返回时更新；受门禁保护的会话若长时间拿不到出口 IP，守护每 2 分钟补做一次要求返回 IP 的复核，以维持出口一致性检查；L0 复查与恢复复验仍要求现有质量证据匹配当前出口，证据缺失时强制走要求返回 IP 的验证。连接阶段的完整 HTTPS/下载/纯净度验证不变。
- OpenVPN 单次连接尝试上限由 6 组提高到 8 组；同一基础端点连续出现 2 次传输类失败后，先自检并切换备用基础端点，再继续尝试未用中继。AUTH_FAILED、纯净度拒绝、速度拒绝属于中继级结果，不计入基础端点失败次数。
- 分级恢复在 L2/L3 尝试未验证基础端点前先做轻量转发自检，避免对无法转发数据的端点白等 32 秒冷握手；同一基础端点连续 2 次传输失败后也会切换备用基础端点。恢复仍保留原 L1/L2/L3 顺序、尝试历史和实时门禁。
- R11 同地区预筛为近 2 小时内本机成功连接过的中继预留少量实测名额（即使此前实测速度低于 150 KiB/s）；这些候选仍须通过实时 TCP、FFraud/IPure 预筛及完整数据面与质量门禁。
- 新增 `connect_resilience_test.go`、`stability_v4610_test.go`，覆盖备用基础端点选择、顺序调整、轻量 204 存活探测、R11 近期成功候选预留和尝试上限。

## v4.6.9 首页信息精简

- 地图状态卡片移除 “协议 · 来源 · 延迟” 副标题行（如 WireGuard · VPN Gate · 311 ms），仅保留地区标题与 IPPure 纯净度行；延迟仍由下方“节点延迟”指标卡展示。
- 状态卡片黑框由固定宽 425px 改为按标题/纯净度文字实测宽度自适应收缩（最小 168px、最大保留右上角外观按钮空间），高度随是否有纯净度行收紧为 44 / 64px。
- 右下角实时流量卡移除“流量占比 · 按应用类别”标题、堆叠占比条及图例，保留实时流量曲线、最近 60 秒窗口与下载/上传累计及峰值统计；图表因此获得该区域原占用的 40px 高度。
- 新增 dashboardMapCardWidth 回归测试；其余连接、恢复、探测、测速阈值与节点策略逻辑均未改动。

## v4.6.8 恢复出口测速阈值

- 按要求保持出口测速下限为 150 KB/s 不变（4.6.7 曾下调至 100 KB/s，现已恢复）；恢复 OpenVPN 快速连接/候选排序对 150 KB/s 的判定口径。
- 保留 v4.6.7 的健康探测预算、L0 复查与 OpenVPN 握手窗口优化；v467_tuning_test.go 增加断言锁定 150 KB/s 阈值。

## v4.6.7 连接稳定性与判定阈值优化

- 针对 4.6.6 可移植版运行日志（35 分钟、5 次无谓自动恢复）调整判定预算：健康探测初始/确认超时由 3s / 2.5s 提升至 5s / 3.5s，探测对冲间隔由 200ms 放宽至 800ms，避免把 1–3s 的正常探测尾延迟误判为断网，也不再每 5 秒向隧道并发三条 TLS 探测。
- 自动恢复前的 L0 复查改用完整 5s 预算，拥塞但仍可用的隧道优先原地通过，不再立刻进入 L1/L2 重载。
- OpenVPN 中继握手窗口：L1 由 10s、热握手由 12s 统一放宽至 15s（成功握手实测 7–10s），握手预热请求超时同步调整，减少可用中继被 10–12s 窗口误杀后重复尝试的耗时。
- 新增 v467_tuning_test.go 守护上述阈值范围；既有健康判定、恢复候选与分级恢复测试保持不变。

## v4.6.6 macOS 风格 UI 重构（源码候选）

- 首页改为全宽地图、独立轨道连接控制、四张会话指标卡及实时流量图；窄窗口自动改为两列指标，协议/出口选择器重新定位，统一侧栏、卡片与深色配色。
- 保留原轨道、地图、图表及页面过渡动画算法、动画时钟和帧率；地图静止后仅刷新下方动态区域，复用命中区域及图表缓存，增加有界文字测量缓存，减少常驻动画重绘。
- 保持已有主题/语言设置和 VPN Gate 官方优先、连接质量门禁、分级恢复等业务逻辑。新安装默认深色。
- 增加布局及局部刷新回归测试，尚未运行 Go 编译或 Windows 实机验收。详见 V466_RELEASE_NOTES.md。

## v4.6.5 官方 VPN Gate 目录优先（2026-12-20）

- 手动、后台、WARP 与订阅前台/L3 刷新全面改为官方 API（`https://www.vpngate.net/api/iphone/`，HTTPS no-cache）优先、云端镜像降级；同级官方路径保持并发（快速合并窗口 1.5 秒），无有效官方结果时才启用云端镜像；L1/L2 自动恢复不重新抓取目录。
- 来源与时效：官方来源记 `source=official` 及客户端实际收取时间 `seen_at` / 本地 `listed_at`；云端来源必须携带原始快照时间（`seen_at` 取快照时间与节点原始时间较早者，云端原始记录最多 6 小时）；旧缓存缺字段显示「历史来源未确认」，不自动标记为官方。
- 目录按 IP / TCP-UDP / 端口去重，仍有效的官方配置与官方公布分数优先于云端快照；保留已知历史分类、速度与纯净度信息作为选点提示，实际连接仍执行原有质量门禁。本地收录最多 3 小时，过期节点逐项清理。
- 目录复用与刷新预算：最近成功批次 10 分钟内或 15 分钟内有有效官方记录时优先复用；官方直连/本机代理单请求最长 6 秒，手动 WARP 最长 50 秒、前台 WARP 35 秒、手动订阅 35 秒、云端镜像共用最多 8 秒；后台总预算 18 秒、普通订阅前台刷新 45 秒。
- 取消整池 TCP 测速，官方 CSV 后的 IP 分类仅作提示（最多 4 秒）；保留明确手动固定节点与 L1 原会话重试策略。
- Windows 界面节点行新增来源标签，悬停显示来源及本地时区采集时间；日志记录获取路径与各来源数量；新增 `v465_vpngate_sources_test.go` 回归测试，详见 `V465_RELEASE_NOTES.md`。

## v4.6.4 安全分级恢复（2026-12-20）

- 双模式 OpenVPN（WARP + VPN Gate、订阅 + VPN Gate）共用分级恢复调度（L1 原基础 + 原中继 → L2 本地缓存备用 → L3 刷新后重试），基础证明、尝试历史与明确拒绝跨级共享。
- 候选启动阶段以 REJECT 为初始出口并配合随机端口本机鉴权 listener 实施隔离门禁；经私有探测、既有质量门禁与实际下载验证后才开放正式入口，开放后再复验真实出口。
- 非 TUN 模式复用 mihomo 核心热重载（PUT /configs?force=true、DELETE /connections）；控制器异常、热重载失败或核心退出时校验进程归属、清理旧核心并回退冷启动；TUN 保持冷启动。
- 明确质量拒绝持久化至 r11-purity.json 并记录中继实际出口 IP 映射（24h 过期）；缺测或 IPPure 地址错配本身不作为持久拒绝。
- 恢复途中保留原 WinINET 系统代理快照，不重写用户或第三方代理；原会话代理丢失时暂停自动恢复。新增可取消的核心启动、端口等待、控制请求与数据面自检。
- 健康探测：正常间隔 5 秒；首次探测预算 3 秒，后续两次 2.5 秒、间隔 1 秒；连续三次全部超时触发恢复。
- Psiphon 重启后通过私有检查入口重新门禁；Proton 使用新隔离入口及出口一致性复验。
- 新增 v463_recovery_test.go、v464_recovery_test.go 及 Windows 实机验收矩阵，详见 V463_RELEASE_NOTES.md、V464_RELEASE_NOTES.md。

## v4.6.3 极速连接 + 分级自愈（源码候选）

- 原成功连接快速恢复 L1 → L2 → L3 分级自愈；L1 失败并完成基础端点自检后才将故障中继写入失败记忆。
- 健康探测错峰多源并行并收紧探测预算与复查间隔；新增毫秒级诊断日志（diag_log.go）写入 xehn.log。
- internal/purity/cache.go 持久化 FFraud / IPure 拒绝；新增 vpngate_history.go 按历史成功率、纯净度等级与实测速度排序候选。
- 双层连接快速筛选：透传基础端点证明、nextRecoveryPair 优先使用已验证基础端点、fastRelaysForConnect 提供近期合格备用节点。
- 新增 core_reuse.go 复用 mihomo 进程（ControllerReady、ReloadConfigContext、CloseAllConnectionsContext）。
- 详见 V463_RELEASE_NOTES.md。

## v4.6.2 (2026-12-20)

- 统一后台健康守护入口（`health_supervisor.go`）：同一数据目录以系统文件锁保证仅运行一个守护者，CLI 与 GUI 共用同一自动恢复流程；新增会话生命周期与互斥锁（`session_lifecycle.go`、`session_lock_windows.go` / `session_lock_other.go`），用户手动连接、切换、断开优先并可取消后台恢复。
- 健康检查在任意协议疑似故障后切换为 2 秒间隔快速复查，连续 3 次失败才触发重建；核心进程已退出时快速确认失败；探针并发验证双栈路径。
- 恢复时优先尝试近期验证候选与既有接力顺序，单次恢复总预算 6 分钟；缓存内失败中继置后，认证拒绝/质量拒绝不在同轮重复；保留原有出口验证、地区顺序、质量门禁与握手超时。
- 系统代理被用户关闭或被第三方代理占用时暂停自动恢复、不抢占，捕获恢复后继续检查；出口变化或门禁证据失效时重新隔离并复检。
- 新增快速连接路径（`fast_connect.go`）：已取得足够可用端点时提前取消剩余扫描，优先尝试近期验证基础端点与同地区 VPN Gate 出口，失败后回退完整优选；仍以实时质量门禁为准。
- 新增回归测试 `fast_connect_test.go`、`health_recovery_test.go`，并更新健康守护、PORT 状态、订阅与界面相关测试。
- 详见 `AUTO_RECOVERY.md`、`FAILOVER-HOTFIX.md`、`FAST_CONNECT.md`。

## v4.6.1 快速连接专项源码补丁（候选）

- 连接扫描提前停止移至所有协议分支前；已取得足够可用端点时取消剩余探测。
- 近期已验证基础端点和同地区 VPN Gate 出口快速尝试，失败恢复完整优选；不替代实时质量门禁。
- 候选连接 HTTPS 错峰探测和下载/IPv6/DNS 并发验证，收紧上下文截止时间和取消清理。
- 增加单候选及全流程耗时日志和模拟传输回归测试；待 Windows Go 工具链验证。参见 FAST_CONNECT.md。

## v4.6.1 (2026-12-16)

- VPN Gate 节点目录上限提高到 1000。按地址、协议及端口跨批次去重，新列表优先，旧节点按各自收录时间最多保留 3 小时。抓取失败时仍可用上一次成功的列表。
- 启用 VPN Gate 后，Windows 界面会在空闲时更新目录。WARP 未连接时约 15 分钟一次，已连接时约 10 分钟一次。已连接时只通过当前本地代理更新，订阅模式未连接时保持手动刷新。自动刷新不进行节点握手、测速或纯净度查询。
- 指定地区自动选择会优先保留部分近期测速合格的候选。最多按需抽取三批，每批最多 20 个。候选不足或连续三次握手超时会请求提前刷新，待前台操作结束后执行。
- VPN Gate 握手后并行核对出口地址、验证真实下载并检测出口质量。DNS 复核仅作提示。系统代理仍在全部必要检查通过后切换。
- 自动连接优先尝试不同的出口。指定地区优选会利用近期成功记录和实测速率，跳过缓存中已确定不合格的候选，按需补测同地区节点。保留手动固定节点的尝试顺序。
- 在连接日志中显示握手后各阶段耗时，取消或更换节点时一并取消该次探测。
- 自动选点时，实测速度低于门槛的出口在测速完成后立即更换，不再等待出口质量检测。固定节点及已决定接受偏慢出口时保持原行为。
- 后台目录更新连续失败时，重试间隔依次为 2、4、8、15 分钟，只在第一次失败时写日志，成功后恢复正常间隔。

### 合并自 v4.5.1 / v4.5.2 / v4.6.0（本源码包基线为 v4.5.0，以下修复一并保留）
- **Proton 人机验证**：本地桥接代理转发 `pcaptcha` 请求头；Proton API 客户端挂载 `CookieJar`（保存验证流程的 `Session-Id`），修复拼图匹配后仍提示「您没有通过验证」。
- **VMess + WebSocket (+TLS)**：`vmess://` 分享链接（base64 JSON 与 query 两种形式）调用 `normalizeTransport` 把 `host`/`path` 折叠进 `ws-opts`，修复节点导入后无法连通。
- **节点手动添加与编辑**：节点页「+ 添加」新增「手动添加节点」表单；订阅节点行右侧新增编辑按钮（支持 VMess / VLESS / Trojan / SS / SOCKS5 / HTTP 常见字段，改名同步选中 / 固定 / 收藏引用）。

## v4.5.0 (2026-12-15)

### Features
- **Proton 人机验证改为 app 内嵌 WebView2 窗口**（新增 `protonvpn_captcha_window_windows.go`；`protonvpn_captcha.go`、`protonvpn_captcha_windows.go`、`go.mod`；内嵌 `third_party/go-webview2`、`third_party/go-winloader`）:
  - 9001 人机验证不再弹系统默认浏览器，改为在本进程内开一个 WebView2（Edge Chromium）窗口加载本地桥接页（`http://127.0.0.1:<port>/`），体验与 usque-app 的内嵌验证窗口一致；
  - 收到验证回调（`/done`）或等待超时后自动关闭该窗口；用户手动关闭窗口会立即结束等待并报「人机验证窗口已关闭，未完成验证」；
  - WebView2 运行时缺失或启动失败时自动回退到系统浏览器，不阻塞流程；WebView2Loader 已随包内嵌（MIT/BSD 许可）。

## v4.4.10 (2026-12-15)

### Bug Fixes
- **修复 Proton 人机验证页在本地 iframe 中被浏览器拦截（「已阻止此内容」）** (`protonvpn_captcha.go` · `proxyProtonCaptchaRequest`):
  - Proton 的 `/core/v4/captcha` 页面自带 CSP：`frame-ancestors https://vpn.proton.me`、`frame-src https:`、`connect-src https: wss:`；
  - 经本地 `http://127.0.0.1:<port>` 代理后，页面内的相对 iframe（`/captcha/v1/assets/?purpose=signup&token=…`）变成 `http:` 地址，被 `frame-src https:` 拦截（截图里的「已阻止此内容」），其 XHR 也被 `connect-src` 拦截；
  - 原实现只剥离了 `frame-ancestors`（且仅此一项不够）。现改为转发时直接丢弃 `Content-Security-Policy`（含 report-only）与 `X-Frame-Options` 响应头，其余头原样透传，验证页可在本地 iframe 内正常加载与回调。

## v4.4.9 (2026-12-15)

### Bug Fixes
- **修复 Proton VPN 免费游客 / 证书同步在未连接状态下必然 TLS 超时** (`connect_proton.go` · `buildWARPProtonCarrier`):
  - 为访问 Proton API 而起的临时 WARP 隧道（carrier）此前带 `noDNS = true`：生成的 mihomo 配置既没有 `dns:` 段，WireGuard 出站也不带 `remote-dns-resolve` / `dns`，核心于是回退到系统 DNS；
  - 在 DNS 污染环境下 `vpn-api.proton.me` 被解析到假地址（如 `31.13.80.169`），经 WARP 隧道去连这个假 IP，请求全部以 `net/http: TLS handshake timeout` 失败——表现为未连接时点「免费游客刷新」报「创建 Proton 匿名会话失败: Post https://vpn-api.proton.me/auth/v4/sessions: net/http: TLS handshake timeout」；
  - 改为与正常 WARP 会话一致的 DNS 加固（`dnsLeak = true`：DoH 走隧道、`respect-rules`、DNS 服务器路由规则），carrier 隧道内可正确解析并访问 Proton API。

## v4.4.8 (2026-12-15)

### Bug Fixes
- **修复连接后本机 127.0.0.1 TCP 卡死导致的「数据面验证失败」** (`connect.go`, `connect_proton.go`, `connect_sub.go`, `gui_native_windows.go`, `gui_page_settings_windows.go`；移除 `cc_windows.go`、`cc_other.go`):
  - 移除连接前及切换「拥堵调度算法」时执行 `netsh int tcp set supplemental ... CongestionProvider=bbr2` 修改 Windows 全局 TCP 模板的逻辑；
  - 该设置会触发 Windows 11 BBR2 的环回接口缺陷（「环回大 MTU」启用时，本机 `127.0.0.1` TCP 连接发出第一个小段后后续数据全部阻塞），导致 mihomo mixed 端口（`127.0.0.1:7890`）上的 HTTPS 数据面探测全部超时，表现为 WARP 握手成功却一直停在「数据面验证失败: HTTPS 请求超时/失败（且隧道内 DNS 不可用）」；
  - 「拥堵调度算法」现在仅作用于 mihomo 协议层（`congestion-controller`），不再改动 Windows 系统 TCP 设置；设置页与切换日志文案同步更新。

## v4.4.7 (2026-12-15)

### Bug Fixes
- **Proton VPN 9001 人机验证自动桥接（纯 Captcha，无邮箱/短信验证）** (`protonvpn.go`, `protonvpn_captcha.go`, `protonvpn_captcha_windows.go`, `gui_proton_windows.go`):
  - 解析 Proton API 返回的 `Code: 9001` 响应体 `Details.HumanVerificationToken`，在免费游客注册（`/auth/v4/credentialless`）或账号登录触发人机验证时，自动启动一次性本地回环服务（`127.0.0.1:0`）并打开系统默认浏览器展示 Proton 官方 `/core/v4/captcha` 拼图验证页（不内置 WebView2，不索要邮箱或短信验证码）；
  - 本地代理复用当前抗封锁传输链路（DoH + 干净 IP + TLS 分片或临时 WARP 隧道）并剥离 `frame-ancestors` 限制，完成拼图后通过 `pm_captcha` 回调自动捕获验证令牌、携带 `x-pm-human-verification-token` 与 `x-pm-human-verification-token-type: captcha` 自动重试原请求并立即释放本地端口；
  - 将账号弹窗与节点刷新的超时延长至 180 秒，为浏览器完成拼图预留充足时间。

## v4.4.6 (2026-12-15)

### Bug Fixes
- **Proton VPN 免费游客获取与登录修复** (`protonvpn.go`, `gui_proton_windows.go`):
  - 直连 `vpn-api.proton.me` 新增加密 DoH 解析（`223.6.6.6` / `1.12.12.12`）、Proton AG 官方干净 IP 池（`185.159.159.148..151`）与 TLS ClientHello 分片，彻底解决国内 DNS 污染导致的连接超时（如 `31.13.76.65:443 i/o timeout`）；
  - 将账号弹窗的「免费游客刷新」与「登录 Proton 账号」改为后台异步执行，并在直连仍受阻时自动拉起临时 WARP 基础隧道代理完成注册与节点拉取。

### Features
- **全局拥堵调度算法配置与系统 TCP 联动** (`cc_windows.go`, `gui_page_settings_windows.go`, `connect.go`, `connect_sub.go`, `connect_proton.go`):
  - 在「设置 → 连接与接管」新增 **拥堵调度算法** 选项，支持 `BBR`（默认推荐）、`BBRv3`、`CUBIC`、`NewReno`；
  - 对所有连接模式（WARP / AWG / MASQUE / Psiphon / OpenVPN / Proton VPN / 订阅节点）全局生效，并在具备权限时自动同步切换 Windows 系统 TCP 拥堵调度算法（`bbr2` / `ctcp` / `cubic` / `newreno`）。

## v4.4.5 (2026-12-14)

### Bug Fixes
- **WARP 首次运行注册修复** (`register.go`, `register_resilience.go`): 修复新装或无本地账号文件时直接连接失败的问题：
  - 新增国内加密 DoH 解析（`223.6.6.6` / `1.12.12.12`）与 Cloudflare / Vercel 干净 Anycast IP 优选池；
  - 对直连与中继请求加入 TLS ClientHello 分片，绕过 DNS 污染与 SNI 干扰；
  - 修复新装无 `warpPrivateKey` 时 `registerViaTunnel` 循环探测并重复报错 6 次的问题。

### UI & Performance Improvements
- **实时流量图丝滑化** (`gui_draw_windows.go`, `gui_page_home_windows.go`, `gui_native_windows.go`):
  - 采用 Fritsch-Carlson 单调三次样条替代 Catmull-Rom，消除流量骤降时的零点过冲回弹；
  - 基于采样时间戳实现亚秒级连续左移滚动与 Y 轴峰值缓动缩放；
  - 将逐列矩形拼接填充替换为单次 Win32 GDI `Polygon` 绘制，彻底消除锯齿并大幅降低 GDI 绘制开销。

### Features & Cleanup
- **永久移除「远程控制」功能**: 删除远程控制模块（`control*.go`）、控制码生成与本地存储、停用拦截弹窗、后台定时轮询线程及关于页对应卡片，减少后台常驻占用。
- **仓库与发布自动化对齐** (`version.go`, `.github/workflows/build-windows.yml`): 更新仓库归属至 `allenLX00/XEHN-Windows`，GitHub Actions 发布 Release 时自动从 `CHANGELOG.md` 提取对应版本的更新日志。

## v4.4.4 (2026-12-14)

### Features
- **macOS 风格主页世界地图与连接动画**: 集成 Natural Earth 110m 矢量世界地图与轨道流光连接动效，采用 Win32 `AlphaBlend` DIB 缓存与自适应帧率（隐藏窗口 0fps），保持低 CPU/RAM 占用。
- **Proton VPN 出口**: 移除 URnetwork 出口，新增 Proton VPN 访客认证、证书签发、地区选择与 WireGuard 配置渲染，并与 macOS v4.4.4 后端对齐。
- **GitHub Actions 自动构建**: 新增 Windows amd64 自动测试、图标/清单注入、`mihomo` 内核打包及 Release 发布工作流。
