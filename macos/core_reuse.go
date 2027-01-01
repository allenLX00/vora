package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/xhwarp/warp-client/internal/core"
)

// coreSession lets a connect or recovery loop reuse one live mihomo process
// across candidate retries via PUT /configs?force=true instead of tearing down
// and respawning the 61MB binary (plus geodata load and port release wait) on
// every attempt. TUN sessions opt out so wintun routing state starts clean.
type coreSession struct {
	core       *core.Core
	pid        int
	apiPort    int
	mixedPort  int
	bin        string
	configPath string
	tun        bool
	attached   bool // true when reusing an existing process started outside this loop
}

func newCoreSession(tun bool) *coreSession {
	if tun {
		return nil
	}
	return &coreSession{}
}

// attachCoreSession binds to an already-running core process recorded in state
// (used by the health guard to hot-reload during L1/L2/L3 recovery without
// killing mihomo first). Returns nil if the recorded core cannot be reused.
func attachCoreSession(st clientState, bin, cDir string) *coreSession {
	if st.TUN || st.CorePID <= 0 || st.APIPort <= 0 || st.MixedPort <= 0 {
		return nil
	}
	if !processAlive(st.CorePID) {
		return nil
	}
	return &coreSession{
		pid:        st.CorePID,
		apiPort:    st.APIPort,
		mixedPort:  st.MixedPort,
		bin:        bin,
		configPath: filepath.Join(cDir, core.ConfigName),
		attached:   true,
	}
}

func (s *coreSession) canReuse(opts options) bool {
	return s != nil && !s.tun && !opts.tunMode && s.pid > 0 && s.apiPort == opts.apiPort &&
		s.mixedPort == opts.mixedPort && processAlive(s.pid) && (s.core != nil || core.PIDMatchesExecutable(s.pid,s.bin))
}

func (s *coreSession) active() bool {
	return s != nil && s.pid > 0 && processAlive(s.pid)
}

func (s *coreSession) writeConfigAtomic(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("core: workdir: %w", err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// apply writes configYAML and either hot-reloads the running mihomo instance or
// falls back to a clean cold start. It returns the active PID and whether the
// existing process was reused.
func (s *coreSession) apply(ctx context.Context, opts options, configYAML []byte, bin, cDir, label string, logf func(string)) (int, bool, error) {
	if err := ctx.Err(); err != nil {
		return 0, false, err
	}
	if s.pid > 0 {
		t0 := time.Now()
		var reloadErr error
		if s.canReuse(opts) && core.ControllerReadyContext(ctx, s.apiPort) {
			cfgPath := s.configPath
			if cfgPath == "" { cfgPath = filepath.Join(cDir, core.ConfigName) }
			// Quarantine the old selection before changing the outbound. Failure
			// to prove isolation forces a cold start, never a speculative reload.
			if opts.gate.valid() {
				group, _ := verifiedExitChoice(opts)
				reloadErr = quarantineSelector(ctx, s.apiPort, group)
			}
			if reloadErr == nil { reloadErr = s.writeConfigAtomic(cfgPath, configYAML) }
			if reloadErr == nil { reloadErr = core.ReloadConfigContext(ctx, s.apiPort, cfgPath) }
			if reloadErr == nil { reloadErr = core.CloseAllConnectionsContext(ctx, s.apiPort) }
			if reloadErr == nil && opts.gate.valid() {
				group, _ := verifiedExitChoice(opts)
				reloadErr = core.CheckSelectionContext(ctx, s.apiPort, group, "REJECT")
			}
			if reloadErr == nil && processAlive(s.pid) && ctx.Err() == nil {
				s.configPath, s.bin = cfgPath, bin
				logf(fmt.Sprintf("核心热重载完成 (PID=%d, %dms)", s.pid, time.Since(t0).Milliseconds()))
				return s.pid, true, nil
			}
			if reloadErr == nil { reloadErr = errors.New("核心退出或热重载取消") }
		} else { reloadErr = errors.New("核心控制接口不可用或端口不匹配") }
		logf(fmt.Sprintf("核心不可复用 (%v)，清理旧进程后回退冷启动…", reloadErr))
		if err := s.stopChecked(); err != nil { return 0, false, fmt.Errorf("core: start: 无法停止旧核心: %w", err) }
		if err := ctx.Err(); err != nil { return 0, false, err }
	}

	t0 := time.Now()
	c, err := core.New(core.Config{
		BinaryPath:      bin,
		WorkDir:         cDir,
		MixedPort:       opts.mixedPort,
		APIPort:         opts.apiPort,
		TUN:             opts.tunMode,
		TieCoreToClient: opts.coreLog != nil,
		LogWriter:       opts.coreLog,
	})
	if err != nil {
		return 0, false, err
	}
	if c.Running() {
		return 0, false, fmt.Errorf("core already running - disconnect first")
	}
	stageMsg(fmt.Sprintf("[%s] 生成并写入 Clash 配置…", label))
	if err := c.WriteConfig(configYAML); err != nil {
		return 0, false, err
	}
	if opts.tunMode {
		reapOwnTunAdapters(func(msg string) { stageMsg(fmt.Sprintf("[%s] %s", label, msg)) })
	}
	stageMsg(fmt.Sprintf("[%s] 启动 Clash 核心…", label))
	if err := c.StartContext(ctx); err != nil {
		return 0, false, err
	}
	stageMsg(fmt.Sprintf("[%s] Core 已启动 (PID=%d)，等待隧道就绪…", label, c.PID()))
	waitFor := 15 * time.Second
	if opts.psiphonMode {
		waitFor = 8 * time.Second
	}
	waitCtx, cancel := context.WithTimeout(ctx, waitFor)
	defer cancel()
	if err := c.WaitReady(waitCtx); err != nil {
		_ = c.Stop()
		var crash *core.CrashError
		if errors.As(err, &crash) {
			stageMsg(fmt.Sprintf("[%s] %s", label, crash.Hint()))
		}
		return 0, false, err
	}
	if opts.gate.valid() {
		group, _ := verifiedExitChoice(opts)
		if err := core.CheckSelectionContext(ctx, opts.apiPort, group, "REJECT"); err != nil {
			_ = c.Stop(); return 0, false, fmt.Errorf("core: config: 初始隔离失败: %w", err)
		}
	}
	logf(fmt.Sprintf("核心冷启动就绪 (PID=%d, %dms)", c.PID(), time.Since(t0).Milliseconds()))
	if s != nil {
		s.core = c
		s.pid = c.PID()
		s.apiPort = opts.apiPort
		s.mixedPort = opts.mixedPort
		s.bin = bin
		s.configPath = c.ConfigPath()
		s.tun = opts.tunMode
		s.attached = false
	}
	return c.PID(), false, nil
}

// stop terminates the tracked core (whether spawned by this loop or attached).
func (s *coreSession) stop() {
	if err := s.stopChecked(); err != nil { stageMsg("停止候选核心失败: " + err.Error()) }
}
func (s *coreSession) stopChecked() error {
	if s == nil { return nil }
	var err error
	if s.core != nil { err = s.core.Stop() } else if s.pid > 0 && processAlive(s.pid) {
		if s.bin == "" { return fmt.Errorf("核心路径未知") }
		err = core.KillByPID(s.pid, s.bin)
	}
	if err != nil { return err }
	if s.pid > 0 && processAlive(s.pid) { return fmt.Errorf("旧核心 PID %d 仍在运行", s.pid) }
	s.core = nil
	s.pid = 0
	s.attached = false
	return nil
}

// closeIfUncommitted stops a core we spawned if the loop returned without
// committing a winning candidate, including an attached core whose configuration
// may have been changed by the failed attempt.
func (s *coreSession) closeIfUncommitted(committed *bool) {
	if s == nil || (committed != nil && *committed) {
		return
	}
	s.stop()
}
