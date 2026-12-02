package rivals

import (
	"fmt"
	"testing"
	"time"

	"fh2mp/internal/cardb"
	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

func TestStormIslandMonthlyRotation(t *testing.T) {
	t.Setenv("FH2MP_MAINLAND_ISLAND_WEATHER", "0")
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := d.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}

	exec("CREATE TABLE tracks (id bigint, mediatrack bigint)")
	exec("CREATE TABLE v_tracks (id bigint, route bigint, length_m double precision, active int, closed int)")
	exec("CREATE TABLE routes (track_id bigint, length_m double precision, start_finish_m double precision)")
	exec("CREATE TABLE WeatherPreset (Id bigint, Name text)")
	exec("INSERT INTO WeatherPreset VALUES (0, 'Clear'), (9, 'CloudyFog'), (11, 'StormTropicalCloudyA')")

	c := New(cardb.New(d), d)
	c.Today = func() time.Time { return time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC) }
	c.names = &Names{Track: map[int64][2]string{
		1033: {"Forest Brawl", "Forest Brawl"},
		1050: {"West Hill Cross Country Circuit", "West Hill"},
		1027: {"Temple Brawl", "Temple Brawl"},
		1051: {"Temple Dash Cross Country Circuit", "Temple Dash"},
	}}
	c.usable, c.haveUsable = []*Theme{{Kind: "open", Title: "Open Dash", Phrase: "Any car"}}, true
	c.combos, c.haveCombos = [][3]any{{int64(0), nil, nil}, {int64(9), nil, nil}, {int64(11), nil, nil}}, true
	for i := int64(800); i < 812; i++ {
		exec("INSERT INTO tracks VALUES (?,542)", i)
		exec("INSERT INTO v_tracks VALUES (?,?,2000,1,1)", i, i)
		c.names.Track[i] = [2]string{fmt.Sprint(i), ""}
	}
	// An island route remains exclusive to its slot even if a later catalog
	// export includes its geometry in v_tracks.
	exec("INSERT INTO tracks VALUES (1033,549)")
	exec("INSERT INTO v_tracks VALUES (1033,650,2597,1,1)")

	checkRotation := func(events []*Event, fogTrack, stormTrack int64) {
		t.Helper()
		if len(events) != 12 {
			t.Fatalf("got %d events, want 12", len(events))
		}
		for _, e := range events[:10] {
			if e.Track < 800 || e.Track >= 812 || (e.Weather != nil && *e.Weather != 0) {
				t.Fatalf("unexpected mainland event: %+v", e)
			}
		}
		for _, expected := range []struct {
			event                      *Event
			track, class, weather, car int64
			restriction                string
			moisture                   float64
		}{
			{events[10], fogTrack, 2, 9, 34, "BodyFamilyId", 0},
			{events[11], stormTrack, 3, 11, 1494, "ModelId", 1},
		} {
			e := expected.event
			car, _ := e.Attrs.Get(expected.restriction)
			cls, _ := e.Attrs.Get("CarClassId")
			if e.Track != expected.track || e.Laps != 1 || e.Length < 1500 || e.Length > 3700 ||
				e.Weather == nil || *e.Weather != expected.weather || e.Wetness == nil || *e.Wetness != expected.moisture ||
				e.Precip == nil || *e.Precip != expected.moisture || car != expected.car || cls != expected.class {
				t.Fatalf("unexpected island event: %+v", e)
			}
		}
	}

	events, err := c.Events()
	if err != nil {
		t.Fatal(err)
	}
	checkRotation(events, 1033, 1050)
	t.Setenv("FH2MP_MAINLAND_ISLAND_WEATHER", "1")
	preview, err := c.generateRotation(11, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) != 12 {
		t.Fatalf("preview has %d events, want 12", len(preview))
	}
	for i, want := range []struct {
		weather int64
		wetness float64
	}{{9, 0}, {11, 1}} {
		e := preview[9-i]
		if e.Track != events[9-i].Track || !attrsEqual(e.Attrs, events[9-i].Attrs) ||
			e.Weather == nil || *e.Weather != want.weather || e.Wetness == nil || *e.Wetness != want.wetness ||
			e.Precip == nil || *e.Precip != want.wetness {
			t.Fatalf("unexpected mainland preview: %+v", e)
		}
	}
	t.Setenv("FH2MP_MAINLAND_ISLAND_WEATHER", "0")
	oldID := events[10].ID
	events, err = c.Rotate()
	if err != nil {
		t.Fatal(err)
	}
	checkRotation(events, 1027, 1051)
	old, err := c.ByID(oldID)
	if err != nil || old == nil || old.Track != 1033 {
		t.Fatalf("archived island event = %+v, %v", old, err)
	}
}
