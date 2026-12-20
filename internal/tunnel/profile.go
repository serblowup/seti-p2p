package tunnel

import (
	"math"
	"net"
	"strings"
	"time"
)

const emaAlpha = 0.2

type RelayProfile struct {
	NodeID              []byte
	Successes           uint64
	Failures            uint64
	EMASuccess          float64
	EMALatencyMs        float64
	LastSeenMs          uint64
	ConsecutiveFailures uint32
	Subnet              string
}

func (p *RelayProfile) OnSuccess(latencyMs float64, now time.Time) {
	p.Successes++
	if p.Successes+p.Failures == 1 {
		p.EMASuccess = 1.0
		p.EMALatencyMs = latencyMs
	} else {
		p.EMASuccess = emaAlpha*1.0 + (1-emaAlpha)*p.EMASuccess
		p.EMALatencyMs = emaAlpha*latencyMs + (1-emaAlpha)*p.EMALatencyMs
	}
	p.ConsecutiveFailures = 0
	p.LastSeenMs = uint64(now.UnixMilli())
}

func (p *RelayProfile) OnFailure(now time.Time) {
	p.Failures++
	if p.Successes+p.Failures == 1 {
		p.EMASuccess = 0.0
	} else {
		p.EMASuccess = (1 - emaAlpha) * p.EMASuccess
	}
	p.ConsecutiveFailures++
	p.LastSeenMs = uint64(now.UnixMilli())
}

func (p *RelayProfile) Score(now time.Time) float64 {
	if p.Successes == 0 && p.Failures == 0 {
		return 0.5
	}
	ageSec := 0.0
	if p.LastSeenMs > 0 {
		ageSec = now.Sub(time.UnixMilli(int64(p.LastSeenMs))).Seconds()
		if ageSec < 0 {
			ageSec = 0
		}
	}
	agePenalty := math.Exp(-ageSec / 120.0)
	latencyPenalty := math.Exp(-p.EMALatencyMs / 1000.0)
	failPenalty := math.Exp(-float64(p.ConsecutiveFailures) / 3.0)
	return p.EMASuccess * agePenalty * latencyPenalty * failPenalty
}

func SubnetOf(host string) string {
	if host == "" {
		return ""
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "host:" + strings.ToLower(host)
	}
	if v4 := ip.To4(); v4 != nil {
		base := []byte{v4[0], v4[1], v4[2], 0}
		return net.IP(base).String() + "/24"
	}
	v6 := ip.To16()
	if v6 == nil {
		return "host:" + strings.ToLower(host)
	}
	base := make([]byte, 16)
	copy(base, v6[:6])
	return net.IP(base).String() + "/48"
}
