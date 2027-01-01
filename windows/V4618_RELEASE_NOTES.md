# XEHN Windows v4.6.18 发布说明

## MASQUE 端点与 SNI 修复（借鉴 usque-app）

参考 [GeorgeXie2333/usque-app](https://github.com/GeorgeXie2333/usque-app) 的 MASQUE 端点策略，修复了实际验证中发现的问题：

1. **默认 SNI 改为 `speed.cloudflare.com`**
   - 旧值 `consumer-masque.cloudflareclient.com` 在 H3/QUIC 下可用，但在本机对官方端点 `162.159.198.2:443`、`162.159.199.2:443` 做 H2/TCP 握手时全部失败（`no MASQUE endpoint passed data`）。
   - 改为 usque-app 的 `DEFAULT_SNI = "speed.cloudflare.com"` 后，H2 与 H3 均通过实测（H2 可正常扫描、测速）。
   - 仍可用 `-masque-sni <HOST>` 覆盖默认值。

2. **补齐 MASQUE H3 IPv4 端点池**
   - 新增 `162.159.199.1/32`、`162.159.199.2/32`，与 usque-app `crates/usque-core/src/endpoints.rs` 的 Free 池（198/199 两段的 `.1`/`.2`）一致。
   - 之前 XEHN 只包含 `162.159.198.1`、`162.159.198.2`，漏掉可用的 199 段。

3. **重写 H2 候选地址生成（`masqueH2Candidates`）**
   - 固定 `.2` 端点始终优先：
     - IPv4：`162.159.198.2`、`162.159.199.2`
     - IPv6：`2606:4700:103::2`、`2606:4700:104::2`
   - 排除 `.1`：usque-app 说明 `.1` 在 TCP 上返回普通 HTTPS 证书，而不是 MASQUE 注册公钥。
   - 其余地址从 `.3`–`.252` 采样；`-full` 时覆盖完整 `.3`–`.252`。
   - 修复原实现默认仅随机抽取每 `/24` 5 个地址（GUI 连接默认 1 个）导致 H2 经常扫出 0/1 个结果的问题。

4. 新增 `masque_endpoints_test.go`。

## 实测说明

- 本机当前为 2.4 GHz WLAN（`RSR_2.4G`，信号 72%，链路速率 69 Mbps），不走代理直连 `speed.cloudflare.com` 的实测吞吐仅约 2.6–5.7 Mbps（单流 2.6、4 流 4.2–5.2、8 流 5.7 Mbps），直连 OVH 4 流约 2.6 Mbps。
- 因此当前网络无法验证“usque 前置节点稳定 ≥10 Mbps”；建议在有线 / 5 GHz 或更高带宽环境复测。本次先完成已验证的 SNI 修复、199 端点补齐与 H2 候选策略。
- 实测记录（XEHN 4.6.17 扫描、受本机带宽上限影响）：
  - 官方 H3 端点 13/14 组握手成功；官方 H2 修正 SNI 后 `162.159.199.2:443` 单流 2.9–4.7 Mbps。
  - 第三方列表 `masque.pages.dev/endpoint/3rd/warp-ipv4.txt` 的 4 个端点均可握手（HK/KR/DE/US，SNI `www.cloudflareaccess.com`），单流测速 0.6–3.6 Mbps。
  - 通过 mihomo 实际下载：H3 4 流合计约 3.3 Mbps，H2 4 流合计约 1.6–1.8 Mbps。
