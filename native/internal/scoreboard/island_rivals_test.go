package scoreboard

import (
	"testing"

	"fh2mp/internal/cardb"
	"fh2mp/internal/db"
	"fh2mp/internal/dbtest"
)

func TestIslandRivalsUseTrackGeometry(t *testing.T) {
	d, err := db.Open(dbtest.New(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	// An existing server catalog has the routes table, but lacks Storm Island geometry.
	if _, err := d.Exec("CREATE TABLE routes (track_id integer PRIMARY KEY, length_m double precision, start_finish_m double precision)"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec("INSERT INTO routes VALUES (1050, 3450, 30)"); err != nil {
		t.Fatal(err)
	}
	cars := cardb.New(d)
	scores := New(d, nil, []cardb.PoolCar{{ID: 1000, Class: 0, PI: 0.4}})
	scores.RouteLength = cars.RouteLength

	// East Trail Rampage: 7.36 km. Even the fastest generated D-class target
	// is over four minutes, far above the generic target for an unknown route.
	target, err := scores.RivalFor(1, 1, 1, 1029, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if target == nil || target.Track != 1029 || !target.Fake || target.Score < 240 || target.Score > 450 {
		t.Fatalf("unexpected East Trail Rampage target: %+v", target)
	}
	if length, ok := cars.RouteLength(1050); !ok || length != 3450 {
		t.Fatalf("catalog override = %v, %v; want 3450 m", length, ok)
	}
	if !cars.IsCircuit(1051) || cars.IsCircuit(1029) {
		t.Fatal("expected a closed route for Temple Dash and a sprint for East Trail Rampage")
	}
	if _, ok := cars.RouteLength(1030); ok {
		t.Fatal("Storm Island Large Arena is outside the Rivals route list")
	}
}
