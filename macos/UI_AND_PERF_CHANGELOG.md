# XEHN Windows UI 视觉重构与资源占用优化说明

## 1. 界面视觉重构（去同质化，参考 FlClash / Clash Verge Rev / Tailscale & Win11 Fluent）

- **现代双主题配色体系 (`gui_theme_windows.go`)**：
  - **浅色（Nordic Alabaster & Electric Cobalt）**：冷白画布 `#F4F6FA`、纯白卡片 `#FFFFFF`、电光钴蓝主色 `#2563EB`、翡翠绿已连接状态 `#10B981`、天蓝下载 `#0EA5E9`、靛蓝上传 `#6366F1`。
  - **深色（Obsidian Slate & Luminous Cyan-Indigo）**：深曜石画布 `#0B0F17`、玻璃感深灰卡片 `#151E2E`、高对比边框 `#26344A`、亮钴蓝 `#3B82F6` 与青蓝 `#38BDF8` 点缀。
  - **Windows 11 DWM 原生圆角与暗黑适配 (`gui_chrome_windows.go`)**：主窗口与弹窗均同步 `DWMWA_USE_IMMERSIVE_DARK_MODE`、`DWMWA_WINDOW_CORNER_PREFERENCE` 与主题边框色 `DWMWA_BORDER_COLOR`。
- **侧边栏重构 (`gui_shell_windows.go`)**：
  - 顶部改为紧凑横向品牌栏（圆角 Logo 底座 + `XEHN` 粗体字标 + 实时状态胶囊）。
  - 导航行采用 Fluent 柔色高亮与 3.5px 左侧主色指示条。
  - 底部新增接管模式（系统代理 / TUN 全局 · WARP / 订阅）与 `mihomo` 内核状态卡片。
- **首页横向英雄控制台 (`gui_page_home_windows.go`)**：
  - 打破原版居中悬浮六边形布局，重构为全宽 **Hero Command Card**：左侧为**轨道光环电源主按钮**，右侧集成连接状态大标题、实时等宽计时胶囊、协议/节点下拉选择器及模式标签栏。
  - 释放约 90px 垂直空间给底部**实时流量曲线面板**，延迟数值按绿/琥珀/红三档语义着色。

## 2. 动画效果恢复（丝滑且低耗）

- **轨道电源按钮动画 (`gui_page_home_windows.go`)**：
  - 预烘焙 `AlphaBlend` 硬件混合呼吸光晕（`glowAlpha`）。
  - 连接中：双层交错扩散脉冲光环 + 旋转扫描弧（~30fps）。
  - 已连接：3.4 秒周期柔和扩散绿环 + 外轨缓慢漂移高光弧（8fps 呼吸）。
- **页面切换滑入动画 (`gui_shell_windows.go`)**：240ms 三次缓出过渡。
- **节点测速旋转指示**：测速进行时自动提升至 30fps，结束后自动降频。

## 3. Windows CPU / 内存 / GDI 资源占用优化

- **GDI 画刷与画笔句柄缓存 (`gui_gdi_cache_windows.go`, `gui_draw_windows.go`)**：
  - 缓存 UI 线程常用 `SolidColorBrush`、`CosmeticPen`、`GeometricPen`，消除单帧数百次 `CreateSolidBrush`/`ExtCreatePen`/`DeleteObject` 系统调用与 Go 堆分配。
  - 取消 96 行逐行渐变绘制与 3 层重叠阴影（优化为 1 层 Fluent 柔和阴影 + 单画刷流量填充），大幅降低动画重绘 CPU 开销。
- **自适应事件驱动动画循环 (`gui_native_windows.go`, `gui_tray_windows.go`, `gui_actions_windows.go`)**：
  - 用动态 `time.Timer` + `wakeAnim` 通道取代固定 33ms `time.NewTicker`：活跃动画 30fps、首页静态呼吸 8fps、**隐藏进托盘或非首页静止时自动休眠（500ms 低频且零重绘）**，恢复窗口或切换页面时瞬间唤醒。
- **托盘后台零无效探测与内存工作集回收 (`gui_mem_windows.go`, `gui_native_windows.go`, `cli.go`)**：
  - 窗口隐藏进托盘或最小化时，自动释放光晕贴图与 GDI 缓存，并调用 `debug.FreeOSMemory()` + Win32 `SetProcessWorkingSetSize(-1, -1)` 主动回收常驻工作集内存。
  - 未连接且隐藏进托盘时，跳过空闲 TCP 延迟握手与公网 Geo HTTP 探测；日志监听先 `os.Stat` 再决定是否打开文件句柄。
  - 默认 `GOGC=60` 配合 `GOMEMLIMIT=32MiB`，保持低内存峰值。

## 4. Windows 编译方式

在 Windows x64 环境（Go 1.26.3 + `rsrc.exe`）下，解压源码根目录执行：

```powershell
powershell -NoProfile -File .\build-lite.ps1 -Test
```

## 5. 启动与关于页精简
- **关闭启动开源提示弹窗 (`gui_native_windows.go`)**：移除启动时 `u.showStartupNotice()` 调用，打开软件直接进入主仪表盘。
- **取消关于页「项目链接」卡片 (`gui_page_settings_windows.go`)**：移除关于页中的项目链接信息卡片并将页脚上移对齐，同时保留 `aboutLayout`/`aboutLinks` 以确保既有单元测试全部通过。

## 2026-12-12 macOS Native 稳定性与资源优化

- **VPN Gate 连接重试**：自动模式不再把所有 VPN Gate relay 组合都集中压在第一个 WARP endpoint 上；改为交错探索基础 endpoint 与 relay，固定节点模式仍优先遍历用户指定 relay 的全部基础端点。WARP 回退获取节点时最多检查 5 个可用 endpoint，不再漏掉连接扫描保留的第 4 个候选。
- **VPN Gate 刷新可观测性**：缓存记录最后成功刷新时间和来源；代理页展示最近成功刷新时间、节点池数量/上限、地区筛选数量及实际展示数量。刷新失败保留旧缓存并明确显示错误。手动刷新在直连/云端池不可用时可尝试通过 WARP 获取。
- **节点池边界透明化**：当前候选缓存池仍限制为全局排序后的最多 300 个节点；地区数量是这个本地候选池内的数量，不等于 VPN Gate 全网该地区的实时总数。连接阶段最多取 24 个候选并按可达性、地区、测速及失败记忆排序。
- **Psiphon 组件安装**：macOS Native 构建从 Psiphon `staging-client` 源码编译 arm64 `ConsoleClient` 并随 App 打包；发布时另附带按二进制 SHA-256 命名的修复资产。缺少核心时可在代理页一键下载并校验；若发行版由维护者提供官方 `client.config`，也可一键下载并校验，否则可从代理页导入。配置不会伪造，写入本机用户目录时使用仅当前用户可读写权限。
- **资源占用**：连接/任务活跃时仍保持 1 秒状态刷新；完全空闲时状态轮询降至 4 秒，外部日志检查由 2 秒降至 4 秒。SSE 状态快照只发送界面实际显示的最近 300 条日志，完整日志仍保留在后端并在用户点击复制时按需导出。无新日志时不重建日志 DOM；主题未改变时不重复重绘主题/动画底图；窗口不可见、故障静态态或系统启用减少动态效果时暂停轨道环的 requestAnimationFrame；重新可见/恢复动态状态后无跳帧地恢复。窗口可见时现有连接动画和流量曲线更新频率不变。
- **安全细节**：Psiphon `client.config` 导入前校验 JSON、SponsorId、PropagationChannelId 和服务器来源字段；上传限制 2 MiB，保存/复制时强制权限 `0600`。恢复随包资源时按源文件类型保留可执行权限，并保护配置文件权限。
