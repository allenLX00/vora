# XEHN Windows 4.6.4 — 安全分级恢复修订候选

**基线**：用户提供的 XEHN-Windows-4.6.3-graded-recovery.zip。xehn.log 是 v4.6.2 的实机日志，并非 v4.6.3 或 v4.6.4 的实测证据。本包是独立源码候选，不含预编译程序或运行时账户、日志。

## 修改范围

| 重点 | 修改 |
|---|---|
| P0 门禁隔离 | OpenVPN/Psiphon 候选启动时，正式出口选择器以 REJECT 为初始项；验证使用随机端口的本机鉴权 listener，直接指向候选。每次新候选生成不同选择器成员名，避免旧选择缓存自动选中新候选。公开探测域也经过正式选择器。私有探测、既有质量门禁与实际下载等通过后才开放；开放后再检查真实正式入口及出口 IP。 |
| P1 核心复用 | 热重载前隔离并断开旧连接，校验 PUT/DELETE 和选择器 GET；控制器异常、热重载失败或核心退出时验证进程归属、清理旧核心，再冷启动。TUN 保持冷启动。 |
| P1 L1/L2/L3 | WARP + OpenVPN 与订阅 + OpenVPN 使用统一调度。L1 原基础+原中继，不预先刷新端点或中继池；10 秒为握手窗口，不是恢复总耗时。L2 最多四个本地缓存组合，L3 刷新后最多六个组合；尝试历史、基础证明与明确拒绝跨级共享。L0 原数据面复查通过时不修改核心。 |
| P1 出口纯净度 | 明确质量拒绝保存到 r11-purity.json，此外记录中继实际出口 IP 映射；24h 过期。缺测或 IPPure 地址错配本身不作为持久拒绝；缓存不是现时质量证明。 |
| P1 系统代理 | 恢复途中保留原 WinINET 快照，不重写用户或第三方代理。原会话代理丢失则暂停自动恢复，提供提示，恢复失败的最终断开保留既有恢复宿主机网络逻辑。 |
| P1 取消 | 新增可取消核心启动、等待端口、控制请求、SOCKS 握手及数据面自检，失败候选清理；自动恢复仍服从手动操作租约。 |
| 健康探测 | 正常探测间隔 5 秒，首次探测预算 3 秒，后续两次 2.5 秒，间隔 1 秒。连续三次全部超时，从首次探测开始理论约 10 秒；从实际断线算，加上下次轮询等待最多约 15 秒（不含调度/租约开销和 L0 复查）。 |
| 其他模式 | Psiphon 重启之后通过私有检查入口重新门禁，避免隔离时公开端口无法校验；专用 underlay SOCKS 规则按入口端口而非全部 SOCKS 类型匹配。Proton 继续原有 IPPure 观测政策，并使用新隔离入口及出口一致性复验。 |

## 验收（必须执行）

当前修改环境没有真正的 Go/gofmt 工具链。实际运行 go version 和 go test ./... -count=1 均返回 Unknown option；因此未完成编译或执行 Go 回归测试。已进行修改文件的静态词法、括号及导入检查，并检查压缩归档。**不要把本候选当成已通过测试的正式版本。**

在 Windows、Go 1.26.3（与 go.mod 一致）和目标 mihomo 核心上执行：

    go version
    go test ./... -count=1
    go test -run 'TestV464|TestHealth|TestCoreReload|TestNextRecoveryPair|TestRankVPNGateRecovery' -count=1
    $env:WARP_TEST_MIHOMO = 'C:\path\to\mihomo.exe'
    go test -run 'TestV464MihomoQuarantineIntegration|TestOpenVPNRender|TestMihomoAcceptsRenderedConfig' -count=1 -v
    .\pack.ps1 -Version v4.6.4 -MihomoPath $env:WARP_TEST_MIHOMO

新增 TestV464* 包含配置隔离（WARP/订阅、TUN/系统代理）、认证仅私有入口、持久拒绝/映射、组合跨级去重、控制器拒绝错误、真实 mihomo 本地 HTTP 集成验证。真实核心用例为本机合成网络，不会验证外部 VPN 实际链路，后者必须另行实测。

## Windows 实机验证矩阵

1. WARP + VPN Gate 与订阅 + VPN Gate，分别测试首次连接和热恢复。候选未通过前连续向公开 mixed-port 请求 HTTPS，包含以往直达探测域，均不得使用未检验的出口；私有入口无认证不得成功。
2. 人为终止核心、控制器不响应、PUT/DELETE 非 2xx：日志应显示回退冷启动或明确失败，不能探测到旧进程或误报成功。
3. 原中继失效而基础可用：L1 不先刷新节点池，L2 不访问外部目录，不重复 L1 组合；L3 保留已证明基础。订阅手选前置不得被自动改变。
4. FFraud、IPPure、IPure 或 Ping0 明确拒绝、服务缺测、退出 IP 不同：确认门禁拒绝及缓存行为，重启应用后验证实际出口映射仍有效。
5. L1/L2/L3、门禁查询、核心启动之间分别进行手动断开/切换。确认没有残留核心、Psiphon 进程或错误系统代理状态。
6. 系统代理被关闭或改为其他程序端口时，确认暂停恢复且不抢回代理。TUN 模式检查路由/DNS 清理及重新接管。
7. 测量故障发生→确认、L0/L1/L2/L3、热重载/冷启动、门禁、恢复后二次校验，每项分开记录；对比 v4.6.2 日志，不把握手窗口当作总耗时。

## 兼容性边界与设计选择

- 新鉴权 listener 与指定 DNS 代理使用 Mihomo 配置语义（参考 https://wiki.metacubex.one/config/inbound/listeners/ 和 https://wiki.metacubex.one/config/dns/）。目标核心必须通过真实配置解析和隔离集成测试，特别是 listeners 的 users/proxy、热重载选择持久化、DNS #proxy-name 和 TUN。
- 隔离只针对应当经正式代理出口的业务流量；原有分流规则明确允许的 DIRECT 流量、主动使用专用 underlay/控制 API 的本机程序、Windows 不经系统代理的应用，并非操作系统范围 kill switch。本地进程能读取本地配置或控制接口时也不属于此隔离的信任边界。
- 24 小时明确拒绝有效期、开放前及开放后各 5 秒独立探测预算、L0 额外复查是在未指定精确参数时选择的保守默认值。质量服务或网络较慢时总恢复耗时可能增加；不承诺 10 秒恢复。
- 本次统一分级调度针对两种 OpenVPN 模式；普通 WARP、Proton、Psiphon 保留各自的恢复逻辑，不能宣称它们均已实现完全相同的 L1/L2/L3 特性。
- 源码未用 gofmt 格式化，正式发布前应运行 gofmt/Go 测试并收集实机日志。
