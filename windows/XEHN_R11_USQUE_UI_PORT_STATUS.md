# XEHN Windows Lite — Usque UI 阶段候选源码

基线：委托方上传的 xehn-main.zip 原 Windows 工程。界面参考 R11 中的 apps/usque_gui/lib/core/usque_theme.dart 和 screens/home_screen.dart，使用原生 Walk/GDI，未嵌入 Flutter 或 WebView。保留原工程 go.mod/go.sum、第三方 Walk 补丁、测试和已有数据面。未完成 Android R11 全功能移植；原 Windows 连接逻辑保持不变。

## 本阶段实际修改
- gui_theme_windows.go：采用 Usque 暖白/深色背景、橙色操作主题及青蓝/紫色流量配色。
- gui_page_home_windows.go：静态圆环取代渐变六边形；保留连接、取消、断开交互及代理丢失警示，代理丢失时不显示成功勾号。
- gui_shell_windows.go / gui_native_windows.go / gui_actions_windows.go：单层平面背景，无页面滑动动画；GUI 动画检查 16ms 改为 250ms，仅可见且正在操作时触发动画重绘。普通状态刷新仍按原策略执行。并非所有 GUI 活动均为事件驱动。
- gui_traffic_windows.go：连接列表分类查询 2s 改为 5s，首页隐藏时跳过；通过连接 epoch 丢弃过期结果。返回首页后分类和总量可能延迟最多一个轮询周期加请求耗时刷新。
- gui_lite_policy.go / gui_lite_policy_test.go：独立调度规则及测试。
- build-lite.ps1：单独构建原生 EXE 的脚本，未在 PowerShell/Windows 实机验证。完整便携打包仍可使用原 pack.ps1，并提供真实 mihomo、psiphon 等组件。

## 验证边界
实际执行两项独立 Go 测试（含可见/忙碌/测速状态组合），均通过。gofmt 成功，所有原测试保留。完整 go test 和 GOOS=windows go build 实际尝试，均因本机 Go 1.23.2 低于 go.mod 要求的 1.26.3 失败；自动下载工具链同样因 DNS 失败。未运行 Windows GUI，未测量整机 CPU/内存，不声称达到 1%。未提供新 EXE。项目源码完整保留，但 Go 模块依赖并未全部 vendor，仍需要可用的工具链和模块源；原 VPN 数据面依赖的独立核心不在源包内。没有移植 R11 Proton、IPure/FFraud 等未验证功能，也没有声称已实现完整功能等价。
