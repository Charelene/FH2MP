package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	"fh2mp/internal/catalog"
	"fh2mp/internal/dbtest"

	"github.com/jackc/pgx/v5"
)

func TestColumnType(t *testing.T) {
	for _, c := range []struct {
		kinds    []string
		declared string
		want     string
		mixed    bool
	}{
		{nil, "INTEGER", "BIGINT", false},
		{nil, "REAL", "DOUBLE PRECISION", false},
		{nil, "FLOAT", "DOUBLE PRECISION", false},
		{nil, "BLOB", "BYTEA", false},
		{nil, "", "TEXT", false},
		{[]string{"integer"}, "", "BIGINT", false},
		{[]string{"real"}, "", "DOUBLE PRECISION", false},
		{[]string{"integer", "real"}, "", "DOUBLE PRECISION", false},
		{[]string{"blob"}, "", "BYTEA", false},
		{[]string{"text"}, "", "TEXT", false},
		{[]string{"text", "integer"}, "", "TEXT", true},
		{[]string{"blob", "text"}, "", "TEXT", true},
	} {
		kinds := map[string]bool{}
		for _, k := range c.kinds {
			kinds[k] = true
		}
		got, mixed := columnType(kinds, c.declared)
		if got != c.want || mixed != c.mixed {
			t.Errorf("columnType(%v, %q) = %s, %v; want %s, %v", c.kinds, c.declared, got, mixed, c.want, c.mixed)
		}
	}
}

func TestViewSQL(t *testing.T) {
	in := `CREATE VIEW "V_Car" AS SELECT "MakeID", CAST(substr(s.name, 3) AS INTEGER) AS n FROM "Data_Car" s`
	want := `CREATE VIEW "v_car" AS SELECT "makeid", game.sid(s.name) AS n FROM "data_car" s`
	if got := viewSQL(in); got != want {
		t.Errorf("viewSQL:\n got %s\nwant %s", got, want)
	}
}

// A small bundle goes into a database of its own: the types follow the data, mixed columns become text, the primary key and the index are made,
// the view works with game.sid, and a second load replaces the first.
func TestLoadSmallBundle(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bundle.sqlite")
	rw, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE Data_Car (Id INTEGER PRIMARY KEY, Name TEXT, Mass REAL, Mix, Img BLOB)`,
		`INSERT INTO Data_Car VALUES (1, '_&12', 1500, 7, x'0102'), (2, 'plain', 1500.5, 'seven', NULL)`,
		`CREATE TABLE Loose (A INTEGER, B TEXT)`,
		`INSERT INTO Loose VALUES (5, 'x')`,
		`CREATE VIEW V_Car AS SELECT Id, CAST(substr(Name, 3) AS INTEGER) AS Sid FROM Data_Car`,
	} {
		if _, err := rw.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	rw.Close()
	src, err := catalog.OpenRO(path)
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	dsn := dbtest.New(t, "")
	for i := 0; i < 2; i++ {
		msg, err := load(ctx, src, dsn)
		if err != nil {
			t.Fatal(err)
		}
		if want := "loaded 2 tables (3 rows), 1 views into schema game; mixed-type columns stored as text: Data_Car.Mix"; msg != want {
			t.Errorf("load %d: %q, want %q", i, msg, want)
		}
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	var types string
	if err := conn.QueryRow(ctx, `SELECT string_agg(column_name || ':' || data_type, ',' ORDER BY ordinal_position) FROM information_schema.columns
		WHERE table_schema='game' AND table_name='data_car'`).Scan(&types); err != nil {
		t.Fatal(err)
	}
	if want := "id:bigint,name:text,mass:double precision,mix:text,img:bytea"; types != want {
		t.Errorf("data_car columns %s, want %s", types, want)
	}
	var pk, idx int
	if err := conn.QueryRow(ctx, `SELECT (SELECT count(*) FROM pg_indexes WHERE schemaname='game' AND tablename='data_car' AND indexname LIKE '%pkey'),
		(SELECT count(*) FROM pg_indexes WHERE schemaname='game' AND tablename='loose' AND indexname='ix_loose_0')`).Scan(&pk, &idx); err != nil {
		t.Fatal(err)
	}
	if pk != 1 || idx != 1 {
		t.Errorf("primary keys %d, indexes %d; want 1, 1", pk, idx)
	}
	var sid1, sid2 *int64
	var mix1, mix2 string
	if err := conn.QueryRow(ctx, `SELECT (SELECT sid FROM game.v_car WHERE id=1), (SELECT sid FROM game.v_car WHERE id=2),
		(SELECT mix FROM game.data_car WHERE id=1), (SELECT mix FROM game.data_car WHERE id=2)`).Scan(&sid1, &sid2, &mix1, &mix2); err != nil {
		t.Fatal(err)
	}
	if sid1 == nil || *sid1 != 12 || sid2 != nil || mix1 != "7" || mix2 != "seven" {
		t.Errorf("view and mixed column: %v %v %q %q", sid1, sid2, mix1, mix2)
	}
}
