# VORA Android：WARP WireGuard 基础隧道 + 端点测速优选实施任务书（DSH 专用）

> **背景与目标**：当前 Android 版（基于 `usque 0.3.5` Rust 内核）基础隧道仅支持 Cloudflare MASQUE（`H3 / H2`），真机走 Anycast 节点 RTT 约 `168–184 ms`，导致套链式出口（HTTP/SOCKS5）后首包延迟与吞吐显著慢于 Windows 版（Windows 版使用 `WireGuard + 优选 45 ms 端点`）。  
> 本任务书指导 DSH（在具备 `rustc / cargo / Android NDK / Flutter` 的云端环境中）为 Android 补齐 **独立 WARP WireGuard 基础隧道** 与 **并发端点测速优选**，使 Android 端链式出口达到与 Windows 同级别的低延迟高吞吐体验。

---

## 一、已合入本次源码包的前置补丁（已就绪，可直接编译）

在 `VORA-Android-R15-source.zip` 中已预先合入以下两项低风险精确补丁：
1. **`crates/usque-transport/src/proxy_exit.rs`（含 `tests.rs` 同步）**：
   - `http_connect()` 补充 `Proxy-Connection: Keep-Alive` 与显式 `stream.flush().await`，兼容 `\r\n\r\n` / `\n\n` 与非严格响应头，并在失败时输出 `tracing::warn!` 明确诊断信息（目标、已读字节数、状态码），解决混合端口 HTTP 代理（如 `43.231.190.208:9182`）静默 502 问题。
2. **`crates/usque-transport/src/l4/mod.rs`**：
   - 保持 `contracts` 单测断言（`active=128 / pending=64 / buffers=64MiB`）不变的前提下，将 Android 64 位 L4 流窗口提升至 `initial_connection=8MiB / maximum_connection=48MiB / initial_stream=1MiB / maximum_stream=24MiB`，缓解高 RTT 场景的吞吐限制。

---

## 二、核心架构改造：补齐 WARP WireGuard 基础隧道

### 1. `crates/usque-core`（协议枚举与端点池）
- **扩展 `TransportPolicy`**（`crates/usque-core/src/config/` 及 `proto/` 对应枚举）：
  - 新增 `TransportPolicy::WireGuard`（`wireguard`），与 `Automatic` / `Http3` / `Http2` 并列。
- **新增 WARP WireGuard 端点候选池**（参考 Windows `XEHN-Windows-4.6.19/warp.go` & `discovery.go`）：
  - IPv4 优选前缀：`162.159.192.0/24`、`162.159.193.0/24`、`162.159.195.0/24`、`188.114.96.0/24`、`188.114.97.0/24`、`188.114.98.0/24`、`188.114.99.0/24`、`8.35.211.0/24`、`8.39.125.0/24`、`8.39.204.0/24`、`8.39.214.0/24`。
  - 主端口：`2408, 500, 1701, 4500`；扩展备选端口：`854, 859, 864, 878, 880, 890, 891, 894, 903, 908, 2371, 2506, 3138, 3476, 3581, 3854, 4177, 4198, 4233, 5279`。
  - 复用 `usque-core/src/warp_wireguard.rs` 的加密凭据存储（Android Keystore `ProfileCipher`），严禁明文落盘私钥。

### 2. `crates/usque-transport`（物理 UDP WireGuard Base Tunnel + 端点测速优选器）
- **新增 `WireGuardBaseTransport`**（复用现有 `crates/usque-transport/src/wireguard.rs` 的 `boringtun` 用户态加密与 `smoltcp` 栈）：
  - 直接通过 `SocketProtector::protect()` 绑定物理网络 UDP Socket（绕过 `tun1`，防路由环路）。
  - 对外实现与 MASQUE `PacketStack` 一致的 **`InternalNetwork` / `DataPlaneRuntime` 抽象**：
    - 当用户未开启链式代理时，直接把 Android `tun1` 读写对接到 `WireGuardBaseTransport`（MTU 建议 `1280` 或动态探测 `1360`）。
    - 当用户开启链式代理（HTTP / SOCKS5 / VPN Gate / Proton）时，`ProxyDialer` 通过 `WireGuardBaseTransport` 提供的 `InternalNetwork` 建立到远端代理（如 `43.231.190.208:9182`）的 TCP/UDP 连接——**彻底摆脱 MASQUE 184 ms Anycast 瓶颈**。
- **新增 `WarpWgEndpointScanner`（端点测速优选）**：
  - 并发度控制（Android 端建议 `24–32` 并发 UDP Socket，全部经 `SocketProtector::protect()` 保护）。
  - **禁止用假 TCP ping 代替 WireGuard 握手**：对每个候选 `IP:Port` 发送真实 WireGuard `Handshake Initiation`（含 WARP `reserved` 3 字节 client_id），实测收到 `Handshake Response` 的 **真实握手 RTT** 与丢包率。
  - 选出 Top 3 低延迟节点后，可选执行轻量级下行测速（如经隧道拉取 `256 KB` Cloudflare 测速样本，超时 `3s`），按 `RTT + 稳态吞吐` 综合排序并写入本地缓存（有效期 `6 小时`，切换 Wi-Fi/5G 时自动失效重测）。

### 3. `crates/usque-android` & `apps/usque_gui`（JNI 桥接与 Flutter UI）
- **`crates/usque-android`**：
  - 当 `profile.transport == TransportPolicy::WireGuard` 时，在 `android_runtime.rs` 启动 `WireGuardBaseTransport` 替代 MASQUE `PacketStack`；若首次缺少 WARP WireGuard 注册材料，自动调用注册接口并加密保存至 Keystore。
  - 暴露 JNI 端点测速指令（`scan_warp_endpoints`），实时回调候选数量、已完成数、Top 节点及延迟（ms）。
- **`apps/usque_gui/lib/xehn_transport_modes.dart` & 首页选择器**：
  - 将 `XehnMobileMode.wireGuard` 的 `nativeBaseAvailable` 改为 `true`，映射至 `TransportPolicy.wireGuard`。
  - 在「连接模式 · WARP 基础隧道」及「高级网络设置 → 端点」中新增 **「一键优选端点」** 按钮与节点延迟列表（展示 `IP:Port · RTT ms · 地区`），对齐 Windows 端体验。

---

## 三、CI 与真机验收清单（DSH 执行）

1. **Rust 单元测试与静态检查**：
   ```bash
   cargo clippy --workspace --all-targets -- -D warnings
   cargo test -p usque-core -p usque-transport
   ```
   重点确认：`proxy_exit::tests::http_connect_*`、`l4::contracts::*` 及新增 `warp_wg_scanner` / `wireguard_base` 测试全部通过。
2. **Android ARM64 构建**：
   ```bash
   # 编译 libusque_android.so (arm64-v8a) 并打 Release APK
   cd apps/usque_gui
   flutter analyze
   flutter build apk --release --target-platform android-arm64
   ```
3. **真机验收指标（`adb` 实测）**：
   - [ ] `WARP WireGuard` 端点优选耗时 ≤ 5 秒，能自动挑出 `< 80 ms` 的低延迟节点（对标 Windows 45 ms 级）。
   - [ ] `WARP WireGuard → HTTP 出口 (43.231.190.208:9182)` 一次连上，出口 IP 显示 `43.231.190.208`，无假已连接 / 502。
   - [ ] `WARP WireGuard → SOCKS5 / HTTP` 单流下行吞吐达到 Windows 同网络环境下 ≥ 70% 水平。
   - [ ] 切换 Wi-Fi ↔ 5G 及锁屏 10 分钟后自动恢复，无泄漏（Kill Switch 生效）。
