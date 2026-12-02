// Command catload builds the game catalog database of the tests from the catalog bundle (gamedata.sqlite, exported from the user's own game
// install and kept out of Git; FH2MP_TEST_DATA_DIR names its folder): the schema `game` that tools/gamedata/load_gamedata_pg.py made (that
// script was Python and stays out of the toolchain; this is the same load in Go).
//
//	catload <bundle.sqlite> <dsn>                       load into the database the DSN names (its schema game is replaced)
//	catload -create <name> [-copy <name>] <bundle.sqlite> [<admin dsn>]
//	                                                    drop and create the database <name> on the server of the DSN (default
//	                                                    $FH2MP_TEST_PG_ADMIN_DSN), load it, and
//	                                                    make copies of it (the codec tests open a database directly, while the others
//	                                                    create theirs with TEMPLATE <name>, which needs a template nobody is connected to)
//	catload -n <bundle.sqlite>                          list the tables and their rows (no database)
//
// Everything is one transaction. Identifiers are folded to lower case (the stores query Data_Car.MakeID unquoted); column types follow the data
// (integer -> BIGINT, real -> DOUBLE PRECISION, blob -> BYTEA, otherwise TEXT; a column that mixes text and numbers is TEXT); the views are
// re-created with game.sid(text) in place of CAST(substr(x, 3) AS INTEGER), which PostgreSQL would raise on for names that are not _&<number>.
package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"fh2mp/internal/catalog"

	"github.com/jackc/pgx/v5"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "catload:", err)
		os.Exit(1)
	}
}

func usage() error {
	return fmt.Errorf("usage: catload [-create <name> [-copy <name>]...] <bundle.sqlite> <dsn> | catload -n <bundle.sqlite>")
}

func run(args []string) error {
	create := ""
	var copies []string
	dry := false
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "-n":
			dry = true
			args = args[1:]
		case "-create", "-copy":
			if len(args) < 2 {
				return usage()
			}
			if args[0] == "-create" {
				create = args[1]
			} else {
				copies = append(copies, args[1])
			}
			args = args[2:]
		default:
			return usage()
		}
	}
	if len(args) == 0 {
		return usage()
	}
	src, err := catalog.OpenRO(args[0])
	if err != nil {
		return err
	}
	defer src.Close()
	if dry {
		if len(args) != 1 {
			return usage()
		}
		tables, views, err := listSource(src)
		if err != nil {
			return err
		}
		for _, t := range tables {
			var n int
			if err := src.QueryRow(`SELECT count(*) FROM "` + t + `"`).Scan(&n); err != nil {
				return err
			}
			fmt.Printf("%s\t%d\n", t, n)
		}
		fmt.Printf("%d tables, %d views\n", len(tables), len(views))
		return nil
	}
	if len(args) == 1 && create != "" {
		// the DSN of the test cluster, from the environment (ci.sh passes it that way: a URL in an argument is a path to Git Bash on Windows)
		args = append(args, os.Getenv("FH2MP_TEST_PG_ADMIN_DSN"))
	}
	if len(args) != 2 || args[1] == "" || (create == "" && len(copies) > 0) {
		return usage()
	}
	dsn := args[1]
	ctx := context.Background()
	if create != "" {
		if err := createDatabase(ctx, dsn, create, ""); err != nil {
			return err
		}
		dsn = replaceDB(dsn, create)
	}
	msg, err := load(ctx, src, dsn)
	if err != nil {
		return err
	}
	fmt.Println(msg)
	if create != "" {
		admin := args[1]
		for _, c := range copies {
			if err := createDatabase(ctx, admin, c, create); err != nil {
				return err
			}
		}
	}
	return nil
}

// replaceDB swaps the database name of a postgresql:// URL (the form ci.sh and internal/dbtest use).
func replaceDB(dsn, name string) string {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return dsn
	}
	return "postgresql://" + cfg.User + "@" + cfg.Host + ":" + strconv.Itoa(int(cfg.Port)) + "/" + name
}

func createDatabase(ctx context.Context, adminDSN, name, template string) error {
	conn, err := pgx.Connect(ctx, adminDSN)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	id := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+id+" WITH (FORCE)"); err != nil {
		return err
	}
	q := "CREATE DATABASE " + id
	if template != "" {
		q += " TEMPLATE " + pgx.Identifier{template}.Sanitize()
	}
	_, err = conn.Exec(ctx, q)
	return err
}

func ident(name string) string {
	return `"` + strings.ReplaceAll(strings.ToLower(name), `"`, `""`) + `"`
}

func quoteSQLite(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

var declaredTypes = map[string]string{"INT": "BIGINT", "REA": "DOUBLE PRECISION", "FLO": "DOUBLE PRECISION", "DOU": "DOUBLE PRECISION", "BLO": "BYTEA"}

// columnType picks the PostgreSQL type of a column from the SQLite storage classes of its values (kinds, without NULL) and its declared type;
// mixed reports a column that mixes text and numbers (stored as TEXT).
func columnType(kinds map[string]bool, declared string) (typ string, mixed bool) {
	has := func(ks ...string) bool {
		if len(kinds) != len(ks) {
			return false
		}
		for _, k := range ks {
			if !kinds[k] {
				return false
			}
		}
		return true
	}
	switch {
	case len(kinds) == 0:
		d := strings.ToUpper(declared)
		if len(d) > 3 {
			d = d[:3]
		}
		if t, ok := declaredTypes[d]; ok {
			return t, false
		}
		return "TEXT", false
	case has("integer"):
		return "BIGINT", false
	case has("real"), has("integer", "real"):
		return "DOUBLE PRECISION", false
	case has("blob"):
		return "BYTEA", false
	case has("text"):
		return "TEXT", false
	}
	return "TEXT", true
}

var (
	quotedName = regexp.MustCompile(`"([^"]+)"`)
	castSID    = regexp.MustCompile(`CAST\(substr\(([^,()]+), 3\) AS INTEGER\)`)
)

// viewSQL turns a SQLite view definition into PostgreSQL: lower-case quoted names and game.sid() for the string-id casts.
func viewSQL(sqlText string) string {
	body := quotedName.ReplaceAllStringFunc(sqlText, func(m string) string { return strings.ToLower(m) })
	return castSID.ReplaceAllString(body, "game.sid($1)")
}

type view struct{ name, sql string }

func listSource(src *sql.DB) (tables []string, views []view, err error) {
	rows, err := src.Query(`SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name`)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return nil, nil, err
		}
		tables = append(tables, n)
	}
	rows.Close()
	vrows, err := src.Query(`SELECT name, sql FROM sqlite_master WHERE type='view' ORDER BY rowid`)
	if err != nil {
		return nil, nil, err
	}
	defer vrows.Close()
	for vrows.Next() {
		var v view
		if err := vrows.Scan(&v.name, &v.sql); err != nil {
			return nil, nil, err
		}
		views = append(views, v)
	}
	return tables, views, vrows.Err()
}

type column struct {
	name, declared string
	pk             bool
	typ            string
}

func tableColumns(src *sql.DB, table string) ([]column, []string, error) {
	rows, err := src.Query(`PRAGMA table_info(` + quoteSQLite(table) + `)`)
	if err != nil {
		return nil, nil, err
	}
	var cols []column
	for rows.Next() {
		var cid, notnull, pk int
		var name, declared string
		var dflt any
		if err := rows.Scan(&cid, &name, &declared, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return nil, nil, err
		}
		cols = append(cols, column{name: name, declared: declared, pk: pk > 0})
	}
	rows.Close()
	var mixed []string
	seen := map[string]bool{}
	for i := range cols {
		l := strings.ToLower(cols[i].name)
		if seen[l] {
			return nil, nil, fmt.Errorf("%s: column names differ only by case", table)
		}
		seen[l] = true
		krows, err := src.Query(`SELECT DISTINCT typeof(` + quoteSQLite(cols[i].name) + `) FROM ` + quoteSQLite(table) + ` WHERE ` + quoteSQLite(cols[i].name) + ` IS NOT NULL`)
		if err != nil {
			return nil, nil, err
		}
		kinds := map[string]bool{}
		for krows.Next() {
			var k string
			if err := krows.Scan(&k); err != nil {
				krows.Close()
				return nil, nil, err
			}
			kinds[k] = true
		}
		krows.Close()
		var bad bool
		cols[i].typ, bad = columnType(kinds, cols[i].declared)
		if bad {
			mixed = append(mixed, table+"."+cols[i].name)
		}
	}
	return cols, mixed, nil
}

// pgValue converts a SQLite value for a column of the given PostgreSQL type (what psycopg's COPY did in the Python loader).
func pgValue(v any, typ string) any {
	switch x := v.(type) {
	case nil:
		return nil
	case int64:
		switch typ {
		case "DOUBLE PRECISION":
			return float64(x)
		case "TEXT":
			return strconv.FormatInt(x, 10)
		}
	case float64:
		if typ == "TEXT" {
			return strconv.FormatFloat(x, 'g', -1, 64)
		}
	case []byte:
		if typ == "TEXT" {
			return string(x)
		}
	case bool:
		if typ == "BIGINT" {
			if x {
				return int64(1)
			}
			return int64(0)
		}
	}
	return v
}

// load replaces the schema game of the database the DSN names with the bundle's tables and views, in one transaction.
func load(ctx context.Context, src *sql.DB, dsn string) (string, error) {
	tables, views, err := listSource(src)
	if err != nil {
		return "", err
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return "", err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	for _, q := range []string{
		"DROP SCHEMA IF EXISTS game CASCADE",
		"CREATE SCHEMA game",
		"SET LOCAL search_path TO game",
		`CREATE FUNCTION game.sid(t text) RETURNS bigint LANGUAGE sql IMMUTABLE AS $$ SELECT CASE WHEN t ~ '^_&[0-9]+$' THEN substr(t, 3)::bigint END $$`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			return "", fmt.Errorf("%s: %w", q, err)
		}
	}
	var mixed []string
	total := 0
	for _, t := range tables {
		cols, bad, err := tableColumns(src, t)
		if err != nil {
			return "", err
		}
		mixed = append(mixed, bad...)
		npk := 0
		for _, c := range cols {
			if c.pk {
				npk++
			}
		}
		defs := make([]string, len(cols))
		names := make([]string, len(cols))
		sel := make([]string, len(cols))
		for i, c := range cols {
			defs[i] = ident(c.name) + " " + c.typ
			if npk == 1 && c.pk {
				defs[i] += " PRIMARY KEY"
			}
			names[i] = strings.ToLower(c.name)
			sel[i] = quoteSQLite(c.name)
		}
		if _, err := tx.Exec(ctx, "CREATE TABLE "+ident(t)+" ("+strings.Join(defs, ", ")+")"); err != nil {
			return "", fmt.Errorf("table %s: %w", t, err)
		}
		rows, err := src.Query("SELECT " + strings.Join(sel, ", ") + " FROM " + quoteSQLite(t))
		if err != nil {
			return "", err
		}
		var data [][]any
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				rows.Close()
				return "", err
			}
			for i := range vals {
				vals[i] = pgValue(vals[i], cols[i].typ)
			}
			data = append(data, vals)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return "", err
		}
		if _, err := tx.CopyFrom(ctx, pgx.Identifier{"game", strings.ToLower(t)}, names, pgx.CopyFromRows(data)); err != nil {
			return "", fmt.Errorf("table %s: %w", t, err)
		}
		total += len(data)
		if npk == 0 && len(cols) > 0 {
			if _, err := tx.Exec(ctx, "CREATE INDEX "+ident("ix_"+t+"_0")+" ON "+ident(t)+" ("+ident(cols[0].name)+")"); err != nil {
				return "", fmt.Errorf("table %s: %w", t, err)
			}
		}
	}
	for _, v := range views {
		if _, err := tx.Exec(ctx, viewSQL(v.sql)); err != nil {
			return "", fmt.Errorf("view %s: %w", v.name, err)
		}
	}
	if _, err := tx.Exec(ctx, `DO $$ DECLARE r record; BEGIN FOR r IN SELECT rolname FROM pg_roles WHERE rolname LIKE 'fh2mp%' LOOP `+
		`EXECUTE format('GRANT USAGE ON SCHEMA game TO %I', r.rolname); `+
		`EXECUTE format('GRANT SELECT ON ALL TABLES IN SCHEMA game TO %I', r.rolname); END LOOP; END $$`); err != nil {
		return "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", err
	}
	if _, err := conn.Exec(ctx, "ANALYZE"); err != nil {
		return "", err
	}
	m := "none"
	if len(mixed) > 0 {
		m = strings.Join(mixed, ", ")
	}
	return fmt.Sprintf("loaded %d tables (%d rows), %d views into schema game; mixed-type columns stored as text: %s", len(tables), total, len(views), m), nil
}
