package game

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"fh2mp/internal/catalog"
	"fh2mp/internal/diag"
	"fh2mp/internal/prereq"
	"fh2mp/internal/pyrand"
)

type fakeClock struct{ t float64 }

func (c *fakeClock) Mono() float64 { return c.t }
func (c *fakeClock) Wall() float64 { return 1.7e9 + c.t }

type outRow struct {
	t    float64
	addr Addr
	data []byte
}

type fakeSock struct {
	mu   sync.Mutex
	clk  *fakeClock
	sent []outRow
}

func (s *fakeSock) SendTo(data []byte, addr Addr) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, outRow{s.clk.t, addr, append([]byte(nil), data...)})
	return nil
}

type traceEvent struct {
	Name   string  `json:"name"`
	Expect string  `json:"expect"`
	Kind   string  `json:"kind"`
	T      float64 `json:"t"`
	Addr   []any   `json:"addr"`
	Hex    string  `json:"hex"`
	Text   string  `json:"text"`
}

type traceOut struct {
	T    float64 `json:"t"`
	Addr []any   `json:"addr"`
	Hex  string  `json:"hex"`
}

type trace struct {
	Env      map[string]string `json:"env"`
	Roadtrip bool              `json:"roadtrip"`
	Log      []string          `json:"log"`
	Events   []traceEvent      `json:"events"`
	Out      []traceOut        `json:"out"`
}

func toAddr(a []any) Addr { return Addr{a[0].(string), int(a[1].(float64))} }

func runTrace(t *testing.T, name string, seed uint64) { runTraceN(t, name, seed, 0) }

// runTraceN replays a trace; workers > 0 runs the hub with that many worker goroutines (manual stepping, so the run is deterministic).
func runTraceN(t *testing.T, name string, seed uint64, workers int) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "game_"+name+".json"))
	if err != nil {
		t.Fatal("the recorded trace is part of the repository:", err)
	}
	var tr trace
	if err := json.Unmarshal(raw, &tr); err != nil {
		t.Fatal(err)
	}
	// The traces were recorded with the local data files (<repo>/data, not in the public repository; FH2MP_TEST_DATA_DIR names another folder): without them
	// the test is UNAVAILABLE (a failure under ENCORE_REQUIRE_DATA=1 or CI=true, see internal/prereq), never a pass.
	data := prereq.DataDir()
	need := []string{filepath.Join(data, "trafficcars.txt")}
	for _, v := range tr.Env {
		if v == "@gamedata" {
			need = append(need, filepath.Join(data, "gamedata.sqlite"))
		}
	}
	for _, f := range need {
		if _, err := os.Stat(f); err != nil {
			prereq.Missing(t, prereq.Data, "local data file missing: %s", f)
		}
	}
	t.Setenv("FH2MP_CLOCK_OFFSET_MS", "5000000")
	t.Setenv("FH2MP_WEATHER_START", "1")
	t.Setenv("FH2MP_UDP_AUTH", "off")
	for k, v := range tr.Env {
		if v == "@gamedata" {
			v = filepath.Join(data, "gamedata.sqlite")
		}
		t.Setenv(k, v)
	}
	t.Setenv("FH2MP_TRAFFIC_CARS", filepath.Join(data, "trafficcars.txt"))
	// The traces were recorded when King and Infection lasted 240 s; the server default is 300 s now.
	for _, tm := range TagModes {
		old := tm.Seconds
		tm.Seconds = 240
		defer func(tm *TagMode, old float64) { tm.Seconds = old }(tm, old)
	}
	// The traces were recorded when a car players cannot get was kicked; the server default is "events" now (it drives in Free Roam only).
	oldCarPolicy := CarPolicy
	CarPolicy = "kick"
	defer func() { CarPolicy = oldCarPolicy }()
	diag.ResetRateLimits()
	clk := &fakeClock{t: 1000.0}
	sock := &fakeSock{clk: clk}
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	var lastCtl string
	var gotLog []string
	logSink := func(chunk string) error {
		for _, ln := range strings.FieldsFunc(chunk, func(r rune) bool { return r == 10 }) {
			if len(ln) > 9 && ln[2] == ':' && ln[5] == ':' && ln[8] == ' ' {
				if strings.HasPrefix(ln[9:], "date ") {
					continue
				}
				gotLog = append(gotLog, ln[9:])
			} else if strings.TrimSpace(ln) != "" {
				gotLog = append(gotLog, ln)
			}
		}
		return nil
	}
	prevReliable := Reliable
	Reliable = tr.Env["FH2MP_RELIABLE"] == "1"
	t.Cleanup(func() { Reliable = prevReliable })
	prevResend := StartResend
	StartResend = tr.Env["FH2MP_START_RESEND"] == "1" // the traces were recorded with one start message per race
	t.Cleanup(func() { StartResend = prevResend })
	prevPopFR := PopFreeRoam
	PopFreeRoam = tr.Env["FH2MP_POP_FREEROAM"] == "1" // the traces' pop replies were recorded without the Free Roam list
	t.Cleanup(func() { PopFreeRoam = prevPopFR })
	prevRtClass := RtClassMode
	RtClassMode = "off" // the traces were recorded before the Road Trip class check
	if v := tr.Env["FH2MP_RT_CLASS"]; v != "" {
		RtClassMode = v
	}
	t.Cleanup(func() { RtClassMode = prevRtClass })
	prevStandinStock := StandinStock
	StandinStock = tr.Env["FH2MP_STANDIN_STOCK"] == "1" // the traces were recorded when the placeholder stand-in kept the custom car's tune
	t.Cleanup(func() { StandinStock = prevStandinStock })
	// The traces were recorded before the livery/tune lines and the 2026-11-11 car select hold changes (early pickers, late release).
	prevLook, prevEarly, prevLate := EventCarLook, CarselPickedBeforeStart, CarselLateRelease
	EventCarLook, CarselPickedBeforeStart, CarselLateRelease = false, false, false
	t.Cleanup(func() { EventCarLook, CarselPickedBeforeStart, CarselLateRelease = prevLook, prevEarly, prevLate })
	// The traces were recorded when finishers who left the results screen kept ParticipatingInRace after the event ended (TestRaceFlag* cover the clear).
	prevRaceFlag := RaceFlagClear
	RaceFlagClear = false
	t.Cleanup(func() { RaceFlagClear = prevRaceFlag })
	// ... and with the 20 s invite window, its join grace and the car check after loading only (TestEventFlow* cover the new flow).
	prevFlow := EventFlowV2
	EventFlowV2 = false
	t.Cleanup(func() { EventFlowV2 = prevFlow })
	prevRandCounter, prevAsyncGM := RandomServerCounter, AsyncGamemode
	RandomServerCounter, AsyncGamemode = false, false
	t.Cleanup(func() { RandomServerCounter, AsyncGamemode = prevRandCounter, prevAsyncGM })
	hub, err := NewHub(HubConfig{Roadtrip: tr.Roadtrip, CtlSend: func(d []byte, _ Addr) { lastCtl = string(d) }, Port: 0, Clock: clk, Rng: pyrand.New(seed), Sock: sock, Out: NewLogOut(logSink), Catalog: cat,
		Sinks: &Sinks{Gamemode: func(int, []uint64) (string, string, error) { return "session-1", "template-1", nil }}})
	if err != nil {
		t.Fatal(err)
	}
	if workers > 0 {
		hub.StartWorkers(workers, true)
		t.Cleanup(hub.StopWorkers)
	}
	picks := 0
	hub.PickRng = func() Rand { picks++; return pyrand.New(uint64(1000 + picks)) }
	for _, ev := range tr.Events {
		clk.t = ev.T
		switch ev.Kind {
		case "dgram":
			data, _ := hex.DecodeString(ev.Hex)
			hub.HandleDatagram(data, toAddr(ev.Addr))
		case "ctl":
			lastCtl = ""
			hub.Stop(func() { hub.ControlText(ev.Text, &Addr{"127.0.0.1", 1}) })
			if lastCtl != ev.Expect {
				t.Errorf("%s: control %q replied %q, want %q", name, ev.Text, lastCtl, ev.Expect)
			}
		case "query":
			var got string
			hub.Stop(func() {
				switch ev.Name {
				case "pop":
					got = hub.populationsText()
				case "lobbies":
					got = jsonDumps(hub.lobbyStatus())
				case "positions":
					got = jsonDumps(hub.mapStatus())
				}
			})
			if got != ev.Expect {
				t.Errorf("%s: query %s: want %s got %s", name, ev.Name, ev.Expect, got)
			}
		}
		if workers > 0 {
			hub.Stop(func() {})
			hub.StepWorkers(clk.t)
			hub.StepHub()
		} else {
			hub.Step()
		}
	}
	// compare per receiving address, in order
	want := map[Addr][]string{}
	for _, o := range tr.Out {
		a := toAddr(o.Addr)
		want[a] = append(want[a], o.Hex)
	}
	got := map[Addr][]string{}
	for _, o := range sock.sent {
		got[o.addr] = append(got[o.addr], hex.EncodeToString(o.data))
	}
	bad := 0
	for a, w := range want {
		g := got[a]
		n := len(w)
		if len(g) < n {
			n = len(g)
		}
		for i := 0; i < n; i++ {
			if w[i] != g[i] {
				t.Errorf("%s: datagram %d to %v differs\n want %s\n  got %s", name, i, a, w[i], g[i])
				bad++
				break
			}
		}
		if len(g) != len(w) {
			t.Errorf("%s: %v got %d datagrams, want %d", name, a, len(g), len(w))
			bad++
		}
		if bad > 6 {
			return
		}
	}
	for a := range got {
		if _, ok := want[a]; !ok {
			t.Errorf("%s: unexpected datagrams to %v: %d", name, a, len(got[a]))
		}
	}
	if workers > 0 {
		compareLogsByTag(t, name, tr.Log, gotLog)
	} else {
		compareLogs(t, name, tr.Log, gotLog)
	}
	t.Log(fmt.Sprintf("%s: %d inputs, %d datagrams, %d log lines compared", name, len(tr.Events), len(tr.Out), len(tr.Log)))
}

func TestJoinRelayTrace(t *testing.T)  { runTrace(t, "join_relay", 7) }
func TestControlTrace(t *testing.T)    { runTrace(t, "control", 3) }
func TestRaceTrace(t *testing.T)       { runTrace(t, "race", 11) }
func TestPartsTrace(t *testing.T)      { runTrace(t, "parts", 5) }
func TestTicketsTrace(t *testing.T)    { runTrace(t, "tickets", 9) }
func TestCarMeetTrace(t *testing.T)    { runTrace(t, "carmeet", 13) }
func TestTagTrace(t *testing.T)        { runTrace(t, "tag", 17) }
func TestBucketlistTrace(t *testing.T) { runTrace(t, "bucketlist", 19) }
func TestTrafficTrace(t *testing.T)    { runTrace(t, "traffic", 23) }
func TestSpeedTrace(t *testing.T)      { runTrace(t, "speed", 29) }
func TestCapacityTrace(t *testing.T)   { runTrace(t, "capacity", 31) }
func TestEventfullTrace(t *testing.T)  { runTrace(t, "eventfull", 61) }
func TestBotsTrace(t *testing.T)       { runTrace(t, "bots", 37) }
func TestRentalTrace(t *testing.T)     { runTrace(t, "rental", 41) }
func TestReliableTrace(t *testing.T)   { runTrace(t, "reliable", 43) }

func tagOf(l string) string {
	if i := strings.Index(l, "] "); i >= 0 {
		return l[:i+1]
	}
	return ""
}

// compareLogsByTag compares the lines of each log tag in order; lines of different worlds may interleave differently with workers.
func compareLogsByTag(t *testing.T, name string, want, got []string) {
	t.Helper()
	group := func(in []string) map[string][]string {
		m := map[string][]string{}
		for _, l := range in {
			k := tagOf(l)
			if strings.HasPrefix(l, "WARN ") || strings.HasPrefix(l, "ERROR ") {
				k = tagOf(strings.SplitN(l, " ", 2)[1])
			}
			m[k] = append(m[k], l)
		}
		return m
	}
	w, g := group(want), group(got)
	for k := range w {
		compareLogs(t, name+" "+k, w[k], g[k])
	}
}

func compareLogs(t *testing.T, name string, want, got []string) {
	t.Helper()
	filter := func(in []string) []string {
		var out []string
		for _, l := range in {
			if strings.HasPrefix(l, "[idle] hub listening") {
				continue
			}
			out = append(out, l)
		}
		return out
	}
	want, got = filter(want), filter(got)
	for i := 0; i < len(want) && i < len(got); i++ {
		if want[i] != got[i] {
			t.Errorf("%s: log line %d differs: want %s got %s", name, i, want[i], got[i])
			return
		}
	}
	if len(want) != len(got) {
		more, extra := want, "missing"
		if len(got) > len(want) {
			more, extra = got, "extra"
		}
		n := minInt(len(want), len(got))
		t.Errorf("%s: %d log lines, want %d; first %s line: %s", name, len(got), len(want), extra, more[n])
	}
}
func TestRoadTripTrace(t *testing.T) { runTrace(t, "roadtrip", 47) }
func TestEdgeTrace(t *testing.T)     { runTrace(t, "edge", 53) }
func TestCarselTrace(t *testing.T)   { runTrace(t, "carsel", 59) }

var allTraces = []struct {
	name string
	seed uint64
}{{"join_relay", 7}, {"control", 3}, {"race", 11}, {"parts", 5}, {"tickets", 9}, {"carmeet", 13}, {"tag", 17}, {"bucketlist", 19}, {"traffic", 23},
	{"speed", 29}, {"capacity", 31}, {"bots", 37}, {"rental", 41}, {"reliable", 43}, {"roadtrip", 47}, {"edge", 53}, {"carsel", 59}, {"eventfull", 61}}

// TestTracesWithWorkers replays every scenario with the worlds on 1, 2 and 4 worker goroutines: the output per receiver and the log must not change.
func TestTracesWithWorkers(t *testing.T) {
	for _, n := range []int{1, 2, 4} {
		for _, tr := range allTraces {
			tr, n := tr, n
			t.Run(fmt.Sprintf("%s/w%d", tr.name, n), func(t *testing.T) { runTraceN(t, tr.name, tr.seed, n) })
		}
	}
}
