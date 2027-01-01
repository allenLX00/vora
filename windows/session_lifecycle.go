package main

import (
	"context"
	"fmt"
	"path/filepath"
	"time"
)

const (
	foregroundLock = "session-foreground.lock"
	operationLock = "session-operation.lock"
	supervisorLock = "session-supervisor.lock"
	healthRepairBudget = 6 * time.Minute
)

func trySessionLock(name string) (func(), bool, error) {
	home, err := appDir()
	if err != nil { return nil, false, err }
	return trySessionFileLock(filepath.Join(home, name))
}

func acquireSessionLock(ctx context.Context, name string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil { return nil, err }
		unlock, ok, err := trySessionLock(name)
		if err != nil { return nil, err }
		if ok { return unlock, nil }
		select {
		case <-ctx.Done(): return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// Intent precedes the mutation lock. A recovery observes intent and cancels,
// but its cleanup must finish before a new foreground command may mutate.
func beginManualOperation(ctx context.Context) (func(), error) {
	intent, err := acquireSessionLock(ctx, foregroundLock)
	if err != nil { return nil, err }
	op, err := acquireSessionLock(ctx, operationLock)
	if err != nil { intent(); return nil, err }
	return func() { op(); intent() }, nil
}

func sessionLockBusy(name string) bool {
	unlock, ok, err := trySessionLock(name)
	if err != nil || !ok { return true }
	unlock()
	return false
}

func foregroundActive() bool { return sessionLockBusy(foregroundLock) }
func guardRunning() bool { return sessionLockBusy(supervisorLock) }

func beginGuardOperation(parent context.Context, st clientState) (context.Context, func(), bool) {
	if parent.Err() != nil || foregroundActive() { return nil, nil, false }
	unlock, ok, err := trySessionLock(operationLock)
	if err != nil || !ok { return nil, nil, false }
	if foregroundActive() || !healthSessionCurrent(st) {
		unlock()
		return nil, nil, false
	}
	ctx, cancel := context.WithTimeout(parent, healthRepairBudget)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(200 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done(): return
			case <-ticker.C:
				if foregroundActive() { cancel(); return }
			}
		}
	}()
	return ctx, func() { cancel(); <-done; unlock() }, true
}


// A candidate with no persisted PID cannot be disconnected or repaired safely.
func commitConnectedState(ctx context.Context, st clientState) error {
	err := ctx.Err()
	if err == nil { err = saveState(st) }
	if err != nil {
		stopActiveProtonAgent()
		rollbackRepair(st, stageMsg)
		return fmt.Errorf("提交连接状态失败: %w", err)
	}
	return nil
}
