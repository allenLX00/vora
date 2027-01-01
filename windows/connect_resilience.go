package main

import (
	"context"
	"fmt"
)

// openvpnBaseRotateAfter is the number of transport failures on one base
// endpoint before a connect or recovery loop tries another base. Relay-level
// rejections (AUTH_FAILED, purity gate, slow speed) prove the base forwards
// traffic and are deliberately not counted here.
const openvpnBaseRotateAfter = 2

// nextAlternateBase picks a base other than current that has not been marked
// dead. Unproven bases are offered first so a congested but proven base does
// not hide a healthy alternative; already-proven bases remain the fallback.
func nextAlternateBase(cands []cachedEndpoint, current string, dead, proven map[string]bool) (cachedEndpoint, bool) {
	for pass := 0; pass < 2; pass++ {
		for _, ce := range cands {
			if ce.Endpoint == "" || ce.Endpoint == current || dead[ce.Endpoint] {
				continue
			}
			if pass == 0 && proven[ce.Endpoint] {
				continue
			}
			if pass == 1 && !proven[ce.Endpoint] {
				continue
			}
			return ce, true
		}
	}
	return cachedEndpoint{}, false
}

func moveBaseToFront(cands []cachedEndpoint, endpoint string) {
	for i := range cands {
		if cands[i].Endpoint != endpoint {
			continue
		}
		if i == 0 {
			return
		}
		ce := cands[i]
		copy(cands[1:i+1], cands[:i])
		cands[0] = ce
		return
	}
}

// rotateOpenVPNBase probes at most two alternative bases and moves the first
// healthy one to the front of cands. probeBaseEndpoint is cheap compared with
// a 32s cold relay handshake against a base that cannot forward packets.
func rotateOpenVPNBase(ctx context.Context, cands []cachedEndpoint, current string, dead, proven map[string]bool, opts options, run protoRun, logf func(string)) (string, bool) {
	for attempt := 0; attempt < 2; attempt++ {
		alt, ok := nextAlternateBase(cands, current, dead, proven)
		if !ok {
			return "", false
		}
		if !proven[alt.Endpoint] {
			logf(fmt.Sprintf("基础端点 %s 连续异常，自检备用基础端点 %s…", current, alt.Endpoint))
			if berr := probeBaseEndpoint(ctx, opts, alt, run); berr != nil {
				if ctx.Err() != nil {
					return "", false
				}
				if localCoreError(berr) {
					logf("备用基础端点自检本地失败: " + berr.Error())
					return "", false
				}
				dead[alt.Endpoint] = true
				markEndpointDead(opts, alt)
				logf(fmt.Sprintf("备用基础端点 %s 未通过自检: %v", alt.Endpoint, berr))
				continue
			}
			proven[alt.Endpoint] = true
			logf(fmt.Sprintf("备用基础端点 %s 自检通过", alt.Endpoint))
		}
		moveBaseToFront(cands, alt.Endpoint)
		logf(fmt.Sprintf("基础端点 %s 连续异常，切换基础端点到 %s", current, alt.Endpoint))
		return alt.Endpoint, true
	}
	return "", false
}
