# XEHN Windows R11 功能对照与纯净度移植阶段报告

**状态：完整 Windows 项目源码候选；未达到 R11 全功能等价验收，未完成主程序编译。** 不得用本报告的专项测试替代整机验收。

基线：委托方 xehn-main.zip、Android R11 合并源码、上一轮 Usque UI Animation Windows 工程。保留 Go 1.26.3 与原模块版本，不以降级依赖规避构建。保留原动画策略和原始测试。

## 源码对照
- Android `apps/usque_gui/lib/xehn_ffraud_prescreen.dart`：FFraud ≤10；IPure 风险级别 suspicious/risky/dangerous 否决；未测不等于干净；并发 8、每请求 5s、总预算 20s、候选池 20、短名单 16。
- Android `xehn_gate_policy.dart`、`xehn_gate_failover.dart`、`screens/vpn_gate_chain_editor.dart`：指定地区 TCP 实测、候选分类、10 分钟失败冷却、缓存排序、仅显式自动优选会话的同地区风险换点，有限尝试、无候选时保留可用连接。手动固定节点不因速度/分数自动换点。
- Android `crates/usque-core/src/exit_probe.rs`、`crates/usque-transport/src/internal_network.rs`：真实出口 IPPure 查询，独立 IPv4 核对；分数 <10 低风险，>=10 风险。
- Android `crates/usque-core/src/speed_gate.rs`：Psiphon 256 KiB/20s/150 KiB/s，慢速最多一次重启。

## 本轮实际实现（集成代码未完成完整类型检查/编译）
- `internal/purity/` 四个文件：三家协议解析、HTTP 限流/上限及取消、独立缓存、候选预筛、14 项独立测试。未知、失败、过期不冒充零分。缓存 TTL 7 天，单服务最多 500 条。测试使用本地服务和真实 TLS CONNECT 代理，不访问真实第三方 API。
- `r11_purity.go`：指定国家 WARP 自动选择时独立基础隧道 TCP 实测及预筛；连接后的 IPv4 实际出口 IPPure 检测；缓存合并及节点标签。没有为纯净度请求启用物理 HTTP 回退。设计差异：适用于指定国家的自动选择，而不是精确复刻 Android 界面的一键会话；全局自动、订阅、修复及手动不进入新预筛。候选目录原有 200 上限未完全移植到按国家上限。
- `client.go`：状态持久化和失效处理，实际出口探针两个精确域名优先经最终出口（显式 DIRECT 模式除外），属于有意的分流例外；Psiphon 速度参数对齐上述 R11。无 IPv4 或 IPv4 不一致时不显示已测分数。
- `connect.go`：指定国家自动连接前接入预筛并推迟关闭旧核心；连接后测分；Psiphon 速度重启后再次数据面验证、清除旧出口数据与空闲 HTTP 连接；不保证重启选到不同服务器。当前连接流程仍可能先断后连，未实现完整保留旧连接的事务式切换。
- `psiphon_health.go`：重启前清理旧出口证据。`vpngate.go`：强证据节点类别及纯净度缓存标签。`gui_native_windows.go`、`gui_page_home_windows.go`：首页实际出口分数、节点缓存标签；无持续第三方轮询。IPPure 住宅/广播字段可解析，完整 R11 UI 字段展示仍未完成。
- `r11_purity_test.go`：3 项主程序集成测试，尚未运行。`build-lite.ps1`：候选版本标识。

## 功能差距（不宣称完成）
| 功能 | 状态 |
|---|---|
| WARP WG/AWG/MASQUE、原 Windows GUI/代理/TUN | 原项目已有，完整回归未跑 |
| VPN Gate 实时目录/缓存/节点测试 | 原项目已有；R11 国家分组、目录新鲜度及故障回退仍需逐项移植 |
| FFraud/IPure 预筛 | 指定国家 WARP 自动路径接入；尚未 Windows 联网验证 |
| IPPure 实际出口检测 | 真实代理请求代码已接入；尚未 Windows 联网验证 |
| >=10 自动同国换点、最多三次、无候选保留连接 | 尚未接入完整生命周期；当前只显示风险/保存结果，不声称自动纯净度门禁已完成 |
| VPN Gate 手动固定、速度优选 | 原项目已有，完整行为等价未验证 |
| Psiphon WARP 上游、地区列表 | 原项目已有；速度参数与出口复验调整；实际连接、地区列表覆盖待验 |
| Proton VPN 登录/SRP/验证/会话续期及真实出口 | 未移植 |
| Kill Switch、DNS/IPv6 防泄漏、Windows WFP 等价保护 | 未完成等价审核/实现；原 Windows 失败恢复行为不等同 Android fail-closed |
| 完整 R11 设置与 UI | 未完成 |
| Windows 整体 CPU/内存 <=1% | 未实测；不保证 |

## 实际验证
- 独立 Go 纯净度模块 14/14、race、vet、Windows x64 测试程序交叉编译通过；测试程序未在 Windows 执行。
- 动画策略 7/7、原 cache/core 11/11，共 32 项实际运行通过。均为可独立测试范围，非全量测试。
- 所有 257 个 Go 源文件语法解析通过；这不是类型检查。
- 完整 go test / Windows go build 实际尝试，均在工具链版本检查失败：本机 Go 1.23.2，要求 1.26.3；自动下载 DNS 失败。无完整 EXE，未真实访问供应商、未测试真实 VPN 或 Windows 资源占用。
- 原始测试文件逐字节核对、凭证扫描、ZIP 完整性及 SHA256 见随附审计日志。凭证外置，不交付 client.config。

## 验收阻塞
必须在 Go 1.26.3 及完整模块依赖环境先执行 `go test ./...` 和 `powershell -NoProfile -File .\build-lite.ps1 -Test`，修正实际发现的类型/编译问题。然后实现 Proton、纯净度换点事务及剩余 R11 功能；以 Windows 实际 VPN 连接、三家真实检测、固定节点保护、连接失败无泄漏、120 秒资源测试验证。不能以本包作为全功能发布版。
