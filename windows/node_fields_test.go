package main

import (
	"testing"

	"github.com/xhwarp/warp-client/internal/purity"
)

func intp(v int) *int { return &v }

func TestFFraudToneBoundary(t *testing.T) {
	cases := []struct {
		score *int
		want  purityTone
	}{
		{nil, toneUnknown},
		{intp(0), tonePass},
		{intp(10), tonePass},
		{intp(11), toneOver},
		{intp(100), toneOver},
	}
	for _, c := range cases {
		f := purity.NodeField{Known: c.score != nil, Score: c.score}
		if got := ffraudTone(f); got != c.want {
			t.Fatalf("ffraud score %v: got %v want %v", c.score, got, c.want)
		}
	}
	// Unknown must stay gray even with a score pointer present: Known is the
	// only thing that says a result exists.
	if got := ffraudTone(purity.NodeField{Score: intp(3)}); got != toneUnknown {
		t.Fatalf("unknown ffraud with score: got %v", got)
	}
}

func TestIPPureToneBoundary(t *testing.T) {
	cases := []struct {
		score *int
		want  purityTone
	}{
		{nil, toneUnknown},
		{intp(0), tonePass},
		{intp(9), tonePass},
		{intp(10), toneOver},
		{intp(100), toneOver},
	}
	for _, c := range cases {
		f := purity.NodeField{Known: c.score != nil, Score: c.score}
		if got := ippureTone(f); got != c.want {
			t.Fatalf("ippure score %v: got %v want %v", c.score, got, c.want)
		}
	}
}

func TestIPureToneLevels(t *testing.T) {
	cases := []struct {
		level purity.Level
		want  purityTone
	}{
		{"", toneUnknown},
		{"pristine", tonePass},
		{"clean", tonePass},
		{"neutral", toneNeutral},
		{"suspicious", toneWarn},
		{"risky", toneOver},
		{"dangerous", toneOver},
		{"bogus", toneUnknown},
	}
	for _, c := range cases {
		f := purity.NodeField{Known: c.level != "", Level: c.level}
		if got := ipureTone(f); got != c.want {
			t.Fatalf("ipure level %q: got %v want %v", c.level, got, c.want)
		}
	}
}

func TestNodeRowStatus(t *testing.T) {
	const node, other, pin = "jp-192.0.2.1-443", "jp-192.0.2.2-443", "jp-192.0.2.1-443"
	cases := []struct {
		name                  string
		connected, connecting bool
		live, pinID           string
		want                  nodeRowStatus
	}{
		{"connected live match", true, false, node, "", rowStatusConnected},
		{"connected live match beats pin", true, false, node, other, rowStatusConnected},
		{"connected live mismatch", true, false, other, pin, rowStatusSelected},
		{"connected live empty", true, false, "", pin, rowStatusSelected},
		{"connected nothing", true, false, "", "", rowStatusNormal},
		{"connecting live match", false, true, node, "", rowStatusConnecting},
		{"connecting pin fallback", false, true, "", pin, rowStatusConnecting},
		{"connecting unknown target", false, true, "", "", rowStatusNormal},
		{"connecting live mismatch", false, true, other, pin, rowStatusSelected},
		{"pinned only", false, false, "", pin, rowStatusSelected},
		{"idle", false, false, "", "", rowStatusNormal},
		{"pin mismatch", false, false, "", other, rowStatusNormal},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := nodeRowStatusFor(c.connected, c.connecting, c.live, c.pinID, node); got != c.want {
				t.Fatalf("got %v want %v", got, c.want)
			}
		})
	}
}

func TestSidebarBrandLayoutNoVersionPill(t *testing.T) {
	// The connection state sits directly under the brand name: exactly one
	// 30-unit line below it. The version pill used to occupy the line in
	// between (status was nameY+56); any reintroduction must move this.
	nameY := 100.0
	stY, divY, navY := sidebarBrandLayout(nameY)
	if stY != nameY+30 || divY != stY+30 || navY != divY+16 {
		t.Fatalf("status %v divider %v nav %v", stY, divY, navY)
	}
}

func TestNodeRowLayoutWrap(t *testing.T) {
	// Everything fits: name, IP, FFraud, IPPure on line 1, no wrap.
	l := layoutNodeRowLine1(400, 60, 90, 60, 70, 8)
	if l.wrapScores {
		t.Fatal("scores wrapped although they fit")
	}
	if !(l.nameX == 0 && l.ipX == 68 && l.ffraudX == 166 && l.ippureX == 234) {
		t.Fatalf("positions %+v", l)
	}
	// Too narrow: the scores wrap to line 2 instead of being truncated.
	l = layoutNodeRowLine1(200, 60, 90, 60, 70, 8)
	if !l.wrapScores {
		t.Fatal("scores did not wrap although they do not fit")
	}
}

func TestNodeRowConstants(t *testing.T) {
	if nodeRowHeight < 48 || nodeRowHeight > 56 {
		t.Fatalf("row height %v outside 48-56", nodeRowHeight)
	}
	if nodeRowSpacing < 4 || nodeRowSpacing > 6 {
		t.Fatalf("row spacing %v outside 4-6", nodeRowSpacing)
	}
}
