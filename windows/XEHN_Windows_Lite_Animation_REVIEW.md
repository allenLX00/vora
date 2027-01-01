# XEHN Windows Lite — Usque UI 轻量动画复核报告

## 交付状态

这是基于用户上传的 `xehn-main.zip` 以及上一轮 `XEHN_Windows_Lite_Usque_UI_Source_Candidate.zip` 的完整 Windows Go 项目源码候选版，而非外挂控制器。原 Windows 客户端的 GUI、连接状态机、测试和数据面控制代码均保留。Android R11 的全功能等价移植并未完成，本轮不新增 Proton、IPure/FFraud 等此前未移植的能力。依赖的实际 mihomo、Psiphon 等独立运行组件不在源码包内；Go 模块依赖保留版本锁定但未完整 vendor。没有交付新的 Windows 客户端 EXE。

完整构建**尚未通过验证**：环境只有 Go 1.23.2，项目要求 Go 1.26.3，自动下载失败（DNS）。没有降低 go.mod 版本、删测试、修改依赖或添加空实现来绕过编译。报告中的 PASS 仅适用于实际执行项目。

## 本轮变更（相对上一轮）

| 文件 | 变更 |
|---|---|
| `gui_lite_policy.go` | 增加 UI 线程专属动画状态、有限时间成功强调、12 相位旋转弧。保留 250ms 动画检查与 5s 流量分类周期。 |
| `gui_native_windows.go` | 只对可见且相关页面的活动动画请求重绘；使用 atomic.Bool 限制至多一个待执行动画回调；上下文结束时停止，不修改连接状态机。 |
| `gui_page_home_windows.go` | 保留静态 Usque 圆环与悬停反馈；操作中绘制单段旋转弧，健康连接成功时绘制约一秒淡出内环；断线、代理丢失、取消提示仍由原状态决定。 |
| `gui_lite_policy_test.go` | 原有两项测试不变，增加五个顶层测试（含五个取消场景子测试）。 |
| `build-lite.ps1` | 更新候选版标识，Go test/build 使用 -mod=readonly；仍需要真实 rsrc.exe 和 Go 工具链。脚本未在 PowerShell 下执行。 |

动画计时器为 250ms，即最多每秒四次动画驱动的重绘请求，忙碌时仍然是全窗口绘制；鼠标、窗口系统消息和原有状态刷新可能另行触发绘制。成功内环在 UI 线程观察到从非健康到健康的可见首页状态后开始，持续约一秒，允许一次清除重绘；隐藏、离开首页、断开或代理丢失立即（下一次检查）清除。非首页只保留节点测速转动提示。隐藏/稳定状态仍有低频检查，不声称完全没有后台任务。动画检查最多只积压一个回调，网络检查与安全逻辑没有降低频率。本次没有恢复高频渐变、粒子、背景光晕或持续呼吸效果。

## 实际验证

- 7 个动画策略顶层测试（含 5 个子测试）：全部通过，Go 1.23.2，显式 `GO111MODULE=off`，只编译指定的两个标准库 Go 文件，不代表完整模块构建。
- 动画策略 `go test -race`、`go vet`：通过；单独策略 Windows amd64 测试程序交叉编译：成功（PE32+），没有在 Windows 上运行。
- 原有 `internal/cache` 3 项、`internal/core` 8 项：Linux 下全部通过，使用 `GO111MODULE=off`，没有测试真实远端隧道。
- 251 个 Go 源文件逐个用 Go parser 解析：通过；这不是全工程类型检查。
- 用户原始 ZIP 的 277 个文件均保留，35 个原始 Go 测试文件逐字节不变。上一版 281 个文件均保留，本轮修改 5 个，增加本报告。go.mod、go.sum、Walk go.mod、图标、manifest、pack.ps1 与原始 ZIP 一致。
- 对此前凭证的 12 个选定敏感字符串进行精确扫描：零命中；未包含 client.config。该检查不是对所有可能凭证形式的形式化证明。
- 完整 `go test ./...` 与 Windows x64 `go build`：真实尝试均失败于 Go 版本门槛，未执行完整编译/测试。自动获取 Go 1.26.3 同样 DNS 失败。
- Windows 原生 GUI、GDI 资源、安装/免安装运行、VPN 联网和 CPU/内存 1% 目标：尚未实测。

## Windows 完整编译验收步骤

在 Windows x64 环境安装项目要求的 Go 1.26.3（或兼容的更新工具链），准备可访问的 Go 模块源或完整模块缓存。确保 `rsrc.exe` 可用（原项目说明：`go install github.com/akavel/rsrc@latest`；若不在 PATH 中，用 -RsrcPath 指定实际位置）。在解压后的工程根目录执行：

```powershell
powershell -NoProfile -File .\build-lite.ps1 -Test
```

脚本生成 `rsrc_windows_amd64.syso`，先执行模块模式只读的 `go test -mod=readonly ./...`，通过后生成 `dist/build/xehn.exe`。若 rsrc 不在 PATH：

```powershell
powershell -NoProfile -File .\build-lite.ps1 -Test -RsrcPath "C:\path\to\rsrc.exe"
```

原始 `pack.ps1` 保留，用于提供真实运行核心后执行便携打包。外部核心、配置、签名与网络服务使用授权由部署方准备。不要使用旧 EXE 作为此次构建成功的依据。真实验收还应覆盖连接、取消、断开、代理丢失、最小化恢复、窗口缩放、节点测速、长时间托盘运行以及空闲/低负载全进程 CPU 与内存。

结论：动画功能源代码和独立测试已复核通过，完整项目编译门禁尚未解除，因此本版仍标记为源码候选版，不能称为全工程编译通过版。
