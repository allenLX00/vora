package main

import (
	"testing"
	"time"
)

// The failure counter is the difference between a session that shakes off a
// hiccup and one that throws away a working endpoint: a torn-down endpoint
// shows up here as the same generic error a single DNS timeout does, so the
// counting is what tells them apart. These lock that down.
func TestJudgeHealthTransientFailureDoesNotRotate(t *testing.T) {
	cases := []struct {
		name       string
		fails      int
		ok         bool
		wantFails  int
		wantRepair bool
		wantRecov  bool
	}{
		{"healthy stays healthy", 0, true, 0, false, false},
		{"one failure counted, no rotation", 0, false, 1, false, false},
		{"two failures counted, no rotation", 1, false, 2, false, false},
		{"third failure rotates", 2, false, 0, true, false},
		{"recovered after one failure clears it", 1, true, 0, false, true},
		{"recovered after two failures clears it", 2, true, 0, false, true},
		{"counting restarts after a rotation", 0, false, 1, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := judgeHealth(tc.fails, tc.ok)
			if got.fails != tc.wantFails || got.repair != tc.wantRepair || got.recovered != tc.wantRecov {
				t.Fatalf("judgeHealth(%d,%v) = %+v, want fails=%d repair=%v recovered=%v",
					tc.fails, tc.ok, got, tc.wantFails, tc.wantRepair, tc.wantRecov)
			}
		})
	}
}

// A whole bad streak then one good answer: the endpoint must survive it. This
// is the case a heavier hand gets wrong - the failures are real, they just
// stopped being true.
func TestJudgeHealthStreakThenRecovery(t *testing.T) {
	fails := 0
	for i := 0; i < healthFailLimit-1; i++ {
		v := judgeHealth(fails, false)
		if v.repair {
			t.Fatalf("rotated after %d failures", i+1)
		}
		fails = v.fails
	}
	v := judgeHealth(fails, true)
	if v.repair || v.fails != 0 || !v.recovered {
		t.Fatalf("judgeHealth(%d,true) = %+v, want cleared and reported recovered", fails, v)
	}
}

// processAlive must not claim liveness for pids that cannot be ours: ownership
// is decided by this answer, and a wrong "alive" keeps a session unmonitored.
func TestProcessAliveRejectsImpossiblePids(t *testing.T) {
	for _, pid := range []int{0, -1} {
		if processAlive(pid) {
			t.Fatalf("processAlive(%d) = true, want false", pid)
		}
	}
}


// All modes confirm a suspected outage faster than healthy polling.
func TestHealthCheckDelay(t *testing.T) {
	for _, tc := range []struct{ fails int; want time.Duration }{
		{0, healthInterval}, {1, healthRetryInterval}, {2, healthRetryInterval},
	} {
		if got := healthCheckDelay(tc.fails); got != tc.want {
			t.Errorf("healthCheckDelay(%d) = %v, want %v", tc.fails, got, tc.want)
		}
	}
}

// A detached guard starts with an empty private-key global. Its account must
// be ready even when runCachedScan would return immediately from a warm cache.
func TestOpenVPNRepairLoadsSavedAccount(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	path, err := accountPath()
	if err != nil {
		t.Fatal(err)
	}
	a := account{
		PrivateKey:    "test-private-key",
		PeerPublicKey: "test-public-key",
		IPv4:          "172.16.0.2",
	}
	if err := saveAccount(path, a); err != nil {
		t.Fatal(err)
	}
	prevPriv, prevPub, prevV4, prevV6 := warpPrivateKey, warpPublicKey, warpAddress, warpAddressV6
	prevMasque, prevOuter := masqueAcct, outerAcct
	t.Cleanup(func() {
		warpPrivateKey, warpPublicKey, warpAddress, warpAddressV6 = prevPriv, prevPub, prevV4, prevV6
		masqueAcct, outerAcct = prevMasque, prevOuter
	})
	warpPrivateKey = ""
	opts := optionsFromState(clientState{OpenVPNMode: true, Proto: protoWG, Family: famV4})
	if err := loadOpenVPNRepairAccount(opts); err != nil {
		t.Fatalf("load saved identity: %v", err)
	}
	if warpPrivateKey != a.PrivateKey || warpPublicKey != a.PeerPublicKey {
		t.Fatal("saved identity was not applied")
	}
}

// Missing local credentials must not be treated as a failed remote relay or
// cause the repair path to silently register a replacement identity.
func TestOpenVPNRepairMissingSavedAccount(t *testing.T) {
	t.Setenv("WARP_CLIENT_HOME", t.TempDir())
	opts := optionsFromState(clientState{OpenVPNMode: true, Proto: protoWG, Family: famV4})
	if err := loadOpenVPNRepairAccount(opts); err == nil {
		t.Fatal("expected missing account error")
	}
}
