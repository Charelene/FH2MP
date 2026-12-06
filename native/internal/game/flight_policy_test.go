package game

import (
	"strings"
	"testing"
)

// FH2MP_SPEED_POLICY and FH2MP_FLIGHT_POLICY are separate switches (2026-12-06: speed alone stops kicking on prod, flying still kicks). Each one's
// "log" writes its line without ending the connection, "kick" ends it, "off" writes nothing; the other check is not affected.
func TestSpeedAndFlightPolicies(t *testing.T) {
	oldSpeed, oldFlight := SpeedPolicy, FlightPolicy
	t.Cleanup(func() { SpeedPolicy, FlightPolicy = oldSpeed, oldFlight })
	drive := func(speed, flight string, climb float64) (line string, kicked bool, lines []string) {
		SpeedPolicy, FlightPolicy = speed, flight
		r := newLoadRig(t, 1)
		r.w.Hub = &Hub{Trusted: map[uint64]float64{}}
		p := r.peers[0]
		mid := int64(1234)
		p.ModelID = &mid
		x, y := 0.0, 0.0
		for i := 0; i < 6; i++ {
			r.clk.t = 1000 + float64(i)
			r.w.TrackSpeed(p, [3]float64{x, y, 0}, nil, nil)
			if climb > 0 {
				y += climb
				x += 10
			} else {
				x += 130 // 468 km/h, over the hard cap
			}
		}
		for _, l := range r.log {
			if strings.Contains(l, "SPEED:") || strings.Contains(l, "FLIGHT:") {
				line = l
			}
		}
		return line, p.KickReason != nil, r.log
	}
	for _, c := range []struct {
		name, speed, flight string
		climb               float64
		want                string // the line's start, "" = none
		kicked              bool
	}{
		{"speed under log (prod)", "log", "kick", 0, "SPEED:", false},
		{"flight under kick while speed logs (prod)", "log", "kick", 60, "FLIGHT:", true},
		{"speed under kick", "kick", "log", 0, "SPEED:", true},
		{"flight under log", "kick", "log", 60, "FLIGHT:", false},
		{"speed off, flight still kicks", "off", "kick", 60, "FLIGHT:", true},
		{"speed off writes nothing", "off", "kick", 0, "", false},
		{"flight off writes nothing", "kick", "off", 60, "", false},
	} {
		line, kicked, lines := drive(c.speed, c.flight, c.climb)
		if c.want == "" {
			if line != "" || kicked {
				t.Errorf("%s: line %q kicked %v", c.name, line, kicked)
			}
			continue
		}
		if !strings.Contains(line, c.want) || kicked != c.kicked {
			t.Errorf("%s: line %q kicked %v, log %q", c.name, line, kicked, lines)
			continue
		}
		if ends := strings.HasSuffix(line, ": ending the connection"); ends != c.kicked {
			t.Errorf("%s: line %q", c.name, line)
		}
	}
}
