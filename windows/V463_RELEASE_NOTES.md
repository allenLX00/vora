# XEHN Windows 4.6.3 — 极速连接 + 分级自愈 + 高可靠故障恢复

基于 `XEHN-Windows-4.6.2-auto-recovery-hotfix` 源码包（原始目录 `XEHN-Windows-4.6.1`，默认版本号已更新为 `4.6.3`）针对 v4.6.2 实测日志完成以下六项专项优化，全程保留原有出口纯净度门禁（IPPure / FFraud / IPure / Ping0）和真实数据面校验。

## 六项专项优化

1. **原成功连接快速恢复（L1 → L2 → L3 分级自愈）**（P0）
   - `L1`：触发自动恢复时优先对原 `(基础端点, 中继)` 做一次快速热重载自愈（OpenVPN 窗口 `10s`，跳过已被纯净度缓存拒绝的出口）；仅在 L1 失败且完成基础端点自检后才将故障中继写入 `vpnGateFailTTL` 失败记忆，避免重连跳回刚故障的节点。
   - `L2`：纯内存排序的优质缓存备用节点（最多 4 次，零宿主机直连 TCP 阻塞）。
   - `L3`：缓存均未通过时触发一次端点/节点池刷新重试（最多 6 次）。
   - 每一级恢复成功后仍执行 `verifyRecoveredSession` 独立复验与必要时的重新门禁；手动断开/操作抢占逻辑保持不变。
2. **健康探测超时优化**（P0）
   - `healthProbe` 改用错峰多源并行探测（`healthProbeHedge = 200ms`，首源快答仍只发 1 次请求）。
   - 常规探测预算收紧为 `4s`，疑似故障复查预算收紧为 `2.5s`，`healthRetryInterval` 由 `2s` 收紧为 `1s`（两次复查理论确认窗口约 `7s`，满足 5～10s 目标）。
3. **恢复候选节点排序 & 纯净度拒绝持久化**（P0）
   - `internal/purity/cache.go` 新增 `RememberFFraud` / `RememberIPure`，`r11MeasureWithEcho` 即使提前取消也会持久化 `FFraud` 与 `IPure` 结果，防止高风险节点在恢复或重连时反复入选。
   - 新增 `vpngate_history.go`（`vpngate-history.json`），记录各中继历史成功/失败次数与最近成功时间，结合纯净度等级、TCP 优先、实测速度与历史可靠性排序；恢复路径彻底移除宿主机直连 `measureVPNGateLatency` 阻塞。
4. **双层连接快速筛选**（P0）
   - `r11GateAutoCandidatesWithBase` 透传 R11 握手阶段已证明可用的基础端点，使首个组合直接使用 `12s` 快窗（不再白等 `32s` 冷窗）。
   - `nextRecoveryPair` 保证已证明可用的基础端点优先承载其余中继（修复第 4 次盲目切向未验证基础端点并退回冷窗的问题）。
   - `fastRelaysForConnect` 最多提供 2 个近期合格同地区备用节点；`r11_purity.go` 保留到 3 个合格可达节点即提前结束补测；`warmupOpenVPN` 剩余 `<3s` 时不再发起无效尾请求；连续 2 次超时即提前请求后台刷新节点池。
5. **核心进程重复启动优化**（P1）
   - `internal/core/core.go` 新增 `ControllerReady`、`ReloadConfigContext`（`PUT /configs?force=true`）与 `CloseAllConnectionsContext`（`DELETE /connections`）。
   - 新增 `core_reuse.go`（`coreSession`），在非 TUN 模式下跨候选重试及 L1/L2/L3 恢复热重载复用现有 `mihomo.exe` 进程，失败或退出时自动回退冷启动或回收进程。
6. **毫秒级诊断日志**（P1）
   - 新增 `diag_log.go`，为 `stageMsg`、`statusLine`、`health guard`、L1/L2/L3 阶段转换、探测耗时、热重载/冷启动耗时、候选失败原因补充 `15:04:05.000` 毫秒级时间戳并写入 `xehn.log`。

## GitHub Actions / Windows 构建与验收建议

```powershell
go test ./... -count=1
go test -run "Test(PurityCachePersists|RankVPNGateRecovery|NextRecoveryPair|HealthProbeUsesFastConfirm|DiagLogWritesMillisecond|CoreReloadAndCloseConnections|Health|JudgeHealth|ManualOperation|GuardRejects|SupervisorOwnership|RecoveryKeeps|RelayRepair|SubscriptionQuarantine|FastRelay|ConnectProbe)" -count=1
```

建议按以下指标进行 Windows 实机回归：单层快连、双层冷启动、双层热启动、异常后故障确认耗时、原节点 L1 快速自愈、L2/L3 自动恢复、纯净度门禁拦截、手动断开抢占。
