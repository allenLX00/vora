package main

import (
	"time"

	"github.com/xhwarp/warp-client/internal/purity"
)

// Pure (GUI-independent) logic for the R11 node list and sidebar, so the
// rules can be tested on Linux without a Walk canvas. The Windows GUI maps
// each purityTone to a palette colour and each nodeRowStatus to a marker;
// the thresholds themselves always come from the purity package — nothing
// here redefines them to make colours agree.

// Row geometry in design units (scaled by the DPI factor at draw time).
const (
	// nodeRowHeight is the VPN Gate node row height, inside the 48-56 band.
	nodeRowHeight = 56.0
	// nodeRowSpacing is the node row gap, inside the 4-6 band.
	nodeRowSpacing = 6.0
)

// purityTone is the colour decision for one purity result. Unknown is grey;
// pass/over are the threshold verdicts; neutral and warn are IPure levels.
type purityTone int

const (
	toneUnknown purityTone = iota
	tonePass
	toneOver
	toneNeutral
	toneWarn
)

// ffraudTone: FFraud <= threshold is a pre-screen pass, above it is over.
func ffraudTone(f purity.NodeField) purityTone {
	if !f.Known || f.Score == nil {
		return toneUnknown
	}
	if *f.Score <= purity.FFraudThreshold {
		return tonePass
	}
	return toneOver
}

// ippureTone: IPPure < threshold is low risk, at or above it is over.
func ippureTone(f purity.NodeField) purityTone {
	if !f.Known || f.Score == nil {
		return toneUnknown
	}
	if *f.Score < purity.IPPureThreshold {
		return tonePass
	}
	return toneOver
}

// ipureTone colours the IPure risk level on its own scale.
func ipureTone(f purity.NodeField) purityTone {
	if !f.Known || f.Level == "" {
		return toneUnknown
	}
	switch f.Level {
	case "pristine", "clean":
		return tonePass
	case "neutral":
		return toneNeutral
	case "suspicious":
		return toneWarn
	case "risky", "dangerous":
		return toneOver
	default:
		return toneUnknown
	}
}

// nodeRowStatus is what a VPN Gate node row may claim about a node. Only a
// node confirmed from live connection state is ever connected; a pinned
// (manually selected) node is only selected.
type nodeRowStatus int

const (
	rowStatusNormal     nodeRowStatus = iota
	rowStatusSelected                 // manually pinned; shows a tick, never a green background
	rowStatusConnecting               // live state says this node is being connected
	rowStatusConnected                // live state says this node is connected
)

// nodeRowStatus derives the row state from real connection state.
// liveNodeID is the id of u.m.status.OpenVPNNode ("" when the live session
// has no OpenVPN node); pinID is the saved OpenVPNNode setting. The pin
// alone never proves a connection: it only names the intended node while
// the session is being established and the live state has not reported yet.
func nodeRowStatusFor(connected, connecting bool, liveNodeID, pinID, nodeID string) nodeRowStatus {
	if connected && liveNodeID != "" && liveNodeID == nodeID {
		return rowStatusConnected
	}
	if connecting {
		if liveNodeID != "" && liveNodeID == nodeID {
			return rowStatusConnecting
		}
		if liveNodeID == "" && pinID != "" && pinID == nodeID {
			return rowStatusConnecting
		}
	}
	if pinID != "" && pinID == nodeID {
		return rowStatusSelected
	}
	return rowStatusNormal
}

// liveOpenVPNNodeID is the id of the OpenVPN node in the live client state
// ("" when the session has no OpenVPN node).
func liveOpenVPNNodeID(st clientState) string {
	if st.OpenVPNNode == nil {
		return ""
	}
	return st.OpenVPNNode.id()
}

// sidebarBrandLayout returns the vertical layout of the sidebar brand block
// after the version pill was removed: the connection state sits directly
// under the brand name, with no blank placeholder where the pill was. The
// divider and the navigation follow from the state line.
func sidebarBrandLayout(nameY float64) (statusY, dividerY, navY float64) {
	statusY = nameY + 30
	dividerY = statusY + 30
	navY = dividerY + 16
	return
}

// nodeRowLine1 lays out the line-1 fields (slot name, server IP, FFraud,
// IPPure) left to right in the available width. When the scores do not fit,
// wrapScores is set and the caller draws them on line 2 instead of
// truncating them; the x positions are then relative to the line-2 start.
type nodeRowLine1 struct {
	wrapScores                   bool
	nameX, ipX, ffraudX, ippureX float64
}

func layoutNodeRowLine1(avail, nameW, ipW, ffraudW, ippureW, gap float64) nodeRowLine1 {
	total := nameW + gap + ipW + gap + ffraudW + gap + ippureW
	if total <= avail {
		return nodeRowLine1{
			nameX:   0,
			ipX:     nameW + gap,
			ffraudX: nameW + gap + ipW + gap,
			ippureX: nameW + gap + ipW + gap + ffraudW + gap,
		}
	}
	return nodeRowLine1{
		wrapScores: true,
		ffraudX:    0,
		ippureX:    ffraudW + gap,
	}
}

// cacheTimeLabel formats the newest cached measurement time for the row's
// cache marker ("11:20"); empty when nothing shown is cached.
func cacheTimeLabel(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("15:04")
}
