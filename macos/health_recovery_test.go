package main

import (
	"context"
	"testing"
	"time"
)

func TestRecoveryKeepsSessionPolicy(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	st := clientState{
		Connected: true, CorePID: 123, Proto: protoAWG, Endpoint: "192.0.2.2:2408",
		NoProxy: true, AllowLan: true, PsiphonMode: true, Family: famV4,
		ProxyMode: modeBypass, DNS: "1.1.1.1", DNSLeak: true,
		RepairConfig: &sessionRepairConfig{LanAuth: "user:example", MTU: 1280, NoDNS: true, CorePath: "custom.exe", PsiphonExe: "custom-psiphon.exe"},
	}
	if err := saveState(st); err != nil { t.Fatal(err) }
	got, err := loadState()
	if err != nil { t.Fatal(err) }
	o := optionsFromState(got)
	if !o.noProxy || !o.psiphonMode || !o.allowLan || o.lanAuth != "user:example" ||
		o.mtu != 1280 || !o.noDNS || o.corePath != "custom.exe" || o.psiphonExe != "custom-psiphon.exe" ||
		!o.noGuard || !o.sessionLease || !o.recovery || o.proxyMode != modeBypass || !o.dnsLeak {
		t.Fatal("recovery dropped session policy")
	}
}

func TestManualOperationPreemptsGuard(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	st := clientState{Connected: true, CorePID: 123, StartedAt: "session-a", Proto: protoWG}
	if err := saveState(st); err != nil { t.Fatal(err) }
	parent, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	ctx, finish, ok := beginGuardOperation(parent, st)
	if !ok { t.Fatal("guard did not acquire lease") }
	finished := false
	defer func() { if !finished { finish() } }()
	type result struct { release func(); err error }
	manual := make(chan result, 1)
	go func() {
		unlock, err := beginManualOperation(parent)
		manual <- result{unlock, err}
	}()
	select {
	case <-ctx.Done():
		if ctx.Err() != context.Canceled { t.Fatalf("guard was not canceled by foreground: %v", ctx.Err()) }
	case <-time.After(3*time.Second): t.Fatal("foreground did not cancel recovery")
	}
	select {
	case r := <-manual:
		if r.release != nil { r.release() }
		t.Fatal("manual changed lifecycle before guard cleanup finished")
	default:
	}
	finish()
	finished = true
	select {
	case r := <-manual:
		if r.err != nil { t.Fatal(r.err) }
		defer r.release()
		if _, _, ok := beginGuardOperation(parent, st); ok { t.Fatal("guard took foreground lease") }
	case <-parent.Done(): t.Fatal("manual could not acquire released lease")
	}
}

func TestGuardRejectsOldSessionSnapshot(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	old := clientState{Connected: true, CorePID: 123, StartedAt: "old"}
	current := old
	current.StartedAt = "new"
	if err := saveState(current); err != nil { t.Fatal(err) }
	if _, finish, ok := beginGuardOperation(context.Background(), old); ok {
		finish()
		t.Fatal("stale probe acquired mutation lease")
	}
	setHealthPhase(old, healthSuspect)
	if got := readHealthPhase(current); got != "" { t.Fatalf("old marker leaked into new session: %q", got) }
}

func TestSupervisorOwnershipReleased(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	release, ok, err := trySessionLock(supervisorLock)
	if err != nil || !ok { t.Fatalf("supervisor lock: %v", err) }
	if _, acquired, _ := trySessionLock(supervisorLock); acquired { t.Fatal("two supervisors acquired the same lock") }
	release()
	if guardRunning() { t.Fatal("supervisor lock not released") }
}

func TestRelayRepairPrefersAlternativesWithoutLosingLastResort(t *testing.T) {
	old := vpnGateNode{IP:"192.0.2.1", Port:443, CountryShort:"JP", Profile:"old"}
	next := vpnGateNode{IP:"192.0.2.2", Port:443, CountryShort:"JP", Profile:"next"}
	order := repairRelayOrder([]vpnGateNode{old, next}, &old)
	if len(order) != 2 || order[0].id() != next.id() || order[1].id() != old.id() {
		t.Fatal("old relay not moved to final fallback")
	}
}

func TestSubscriptionQuarantineGroups(t *testing.T) {
	for _, o := range []options{
		{connMode:"subscription", psiphonMode:true},
		{connMode:"subscription", openvpnMode:true},
		{connMode:"subscription", protonMode:true},
	} {
		if g, _ := gateQuarantineTarget(o); g != subExitGroup { t.Fatalf("wrong subscription group %q", g) }
	}
}
