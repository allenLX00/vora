# XEHN Windows v4.6.14 — 端点列表修复与 WARP 测速口径修正

基线：v4.6.13（含托盘/TEMP 修复；用户日志中的 12-28 运行仍来自 v4.6.12，因此仍出现旧的 TEMP/托盘报错）。

## 1. 为什么“WARP 节点一个都没有”

- 模式页的 WARP 端点列表来自 `cache.json` 的 `scan-<proto>-v4` 条目，由 `applyEndpoints()` 读取。
- `cache.DefaultPath()` 之前固定使用 `%APPDATA%\xehn\cache.json`，不跟随便携模式 `WARP_CLIENT_HOME`。
- 用户日志中每次连接都显示“读取/扫描 WARP 基础端点…”并重新测速（没有出现“使用缓存端点…”），而 `C:\Users\RSR1\AppData\Roaming\xehn\cache.json` 最后修改时间停在 12-26 11:52，说明 12-28 扫描结果没有写入成功；`runCachedScan()` 又忽略了 `store.Put` 错误，所以 UI 读到的是过期/空缓存，表现为 **WARP 端点 0、可用 0**，并且每次重连都要重新扫描+测速，速度自然更慢。
- v4.6.14 修改：`cache.DefaultPath()` 在设置 `WARP_CLIENT_HOME` 时返回 `<WARP_CLIENT_HOME>\cache.json`，便携目录（exe 目录可写）里的扫描结果可正常持久化，UI 端点列表随之恢复；缓存写入失败也会在日志中明确报错，不再静默。

## 2. 为什么日志里的 WARP 前置只有 1.1–3.3 Mbps

- `rankEndpointsBySpeed` 使用 `speedTestMulti(ctx, rankStreams)`，其中 `rankStreams=4`：同时开 4 条下载流，`collectSegments` 记录每条流的稳态片段，最后取的是**单流片段的中位数**。
- 旧代码把这个单流中位数直接当成“稳态吞吐 Mbps”写入 `cachedEndpoint.Speed` 和日志；实际聚合吞吐约等于该值 × 4。例如日志中 3.3 Mbps 实际约为 13.2 Mbps，和 12-26 纯 WARP Speedtest 的 10.81 Mbps 同一量级。
- v4.6.14 在 `speedTestMulti` 末尾用 `aggregateStreamMbps(median, streams)` 换算成聚合 Mbps 后再返回/记录；排序时所有候选同乘常数，前后顺序不变，但日志/比较基准不再把 10 Mbps 的 WARP 链路误显示为 2.5 Mbps。
- 说明：测速结果仍受当前时段、Cloudflare 边缘和本地网络影响；若聚合值本身低于预期，可用纯 WARP 的 Speedtest 复核运营商/时段因素。

## 3. 验证状态

- 新增 `speed_aggregate_test.go`：校验聚合换算。
- 新增 `internal/cache/defaultpath_test.go`：校验 `WARP_CLIENT_HOME` 下缓存路径及可写性。
- 本机没有 Go 工具链：未执行 `go test`、未编译 EXE、未做真机端点列表/测速验证，也未推送 GitHub。
