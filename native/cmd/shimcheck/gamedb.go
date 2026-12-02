package main

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// The application_id of the platform's own copies of the car database (shim/src/gamedb_keep.inc GK_MARK, "FH2D"), and one that is not.
const (
	platformMark = 0x46483244
	otherMark    = 0x46483245
)

const (
	sqlitePage     = 4096
	sqliteHeader   = 100
	carRows        = 400
	carRepeats     = 20
	productionFrom = "static int file_stamp("
	productionTo   = "/* The mods (other than FH2MP)"
)

// dbURI is the connection string of a SQLite file for the driver (as native/internal/gamedbsync writes it: forward slashes, also on Windows).
func dbURI(path, query string) string {
	return "file:" + strings.ReplaceAll(path, "\\", "/") + query
}

// writeCarDB makes a SQLite file with a Data_Car table of rows rows (the game's own database has a table of that name) and the given
// application_id, in one transaction and with 4096-byte pages: a plain SQLite file as any other mod's car database is.
func writeCarDB(path string, appID uint32, rows [][2]any) error {
	db, err := sql.Open("sqlite", dbURI(path, ""))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, stmt := range []string{fmt.Sprintf("PRAGMA page_size = %d", sqlitePage), "CREATE TABLE Data_Car (Id INTEGER PRIMARY KEY, Name TEXT)"} {
		if _, err := db.Exec(stmt); err != nil {
			return fmt.Errorf("%s: %v", path, err)
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	for _, r := range rows {
		if _, err := tx.Exec("INSERT INTO Data_Car VALUES (?, ?)", r[0], r[1]); err != nil {
			tx.Rollback()
			return fmt.Errorf("%s: %v", path, err)
		}
	}
	if _, err := tx.Exec(fmt.Sprintf("PRAGMA application_id = %d", appID)); err != nil {
		tx.Rollback()
		return fmt.Errorf("%s: %v", path, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%s: %v", path, err)
	}
	return db.Close()
}

// manyCars is the 400 rows of test_gamedb_keep.sh: Name is "car N" repeated 20 times, so the file is many pages long.
func manyCars() [][2]any {
	rows := make([][2]any, carRows)
	for i := range rows {
		rows[i] = [2]any{i, strings.Repeat(fmt.Sprintf("car %d", i), carRepeats)}
	}
	return rows
}

// header is the first 100 bytes of a SQLite file read the way the file format describes them (https://sqlite.org/fileformat.html), which is
// how the C code under test reads them too, but nothing here is shared with it.
type header struct {
	pageSize   int    // bytes 16..17, where 1 means 65536
	changeNo   uint32 // bytes 24..27: the file change counter
	sizePages  uint32 // bytes 28..31: the database size in pages, valid when validFor == changeNo
	appID      uint32 // bytes 68..71
	validFor   uint32 // bytes 92..95: the change counter the page count belongs to (0 when the writer did not keep it)
	fileLength int
}

func readHeader(path string) (header, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return header{}, err
	}
	if len(b) < sqliteHeader || !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) {
		return header{}, fmt.Errorf("%s is not a SQLite file", path)
	}
	h := header{
		pageSize:   int(binary.BigEndian.Uint16(b[16:])),
		changeNo:   binary.BigEndian.Uint32(b[24:]),
		sizePages:  binary.BigEndian.Uint32(b[28:]),
		appID:      binary.BigEndian.Uint32(b[68:]),
		validFor:   binary.BigEndian.Uint32(b[92:]),
		fileLength: len(b),
	}
	if h.pageSize == 1 {
		h.pageSize = 65536
	}
	return h, nil
}

// verifyCarDB reads a file made by writeCarDB back with the SQL driver and checks the header fields the C code relies on: the application_id,
// the rows, and a page count that is kept (valid for the change counter) and fits the length of the file.
func verifyCarDB(path string, appID uint32, rows int) error {
	h, err := readHeader(path)
	if err != nil {
		return err
	}
	db, err := sql.Open("sqlite", dbURI(path, "?mode=ro"))
	if err != nil {
		return err
	}
	defer db.Close()
	var gotApp, pages, pageSize, n int64
	for _, q := range []struct {
		sql string
		dst *int64
	}{{"PRAGMA application_id", &gotApp}, {"PRAGMA page_count", &pages}, {"PRAGMA page_size", &pageSize}, {"SELECT COUNT(*) FROM Data_Car", &n}} {
		if err := db.QueryRow(q.sql).Scan(q.dst); err != nil {
			return fmt.Errorf("%s: %s: %v", path, q.sql, err)
		}
	}
	switch {
	case gotApp != int64(appID) || h.appID != appID:
		return fmt.Errorf("%s: application_id is %d by SQLite and %d in the header, want %d", path, gotApp, h.appID, appID)
	case n != int64(rows):
		return fmt.Errorf("%s: %d rows, want %d", path, n, rows)
	case pageSize != int64(h.pageSize) || h.pageSize != sqlitePage:
		return fmt.Errorf("%s: page size %d by SQLite and %d in the header, want %d", path, pageSize, h.pageSize, sqlitePage)
	case h.changeNo == 0 || h.validFor != h.changeNo:
		return fmt.Errorf("%s: the page count is not kept (change counter %d, valid for %d)", path, h.changeNo, h.validFor)
	case int64(h.sizePages) != pages || h.fileLength != int(pages)*h.pageSize:
		return fmt.Errorf("%s: %d bytes for %d pages of %d, the header says %d pages", path, h.fileLength, pages, h.pageSize, h.sizePages)
	}
	return nil
}

// writeKeepFixtures writes what test_gamedb_keep.sh reads (the file names are the C test's): three databases that differ in their
// application_id only (none, the platform's mark, another id), and from the plain one a copy cut half way, the same with the page count not
// kept (a SQLite before 3.7.0 did not keep it), one with more bytes than pages, a file that is not SQLite and one cut after 80 bytes.
func writeKeepFixtures(dir string) error {
	for _, f := range []struct {
		name string
		mark uint32
	}{{"plain.slt", 0}, {"marked.slt", platformMark}, {"other-id.slt", otherMark}} {
		path := filepath.Join(dir, f.name)
		if err := writeCarDB(path, f.mark, manyCars()); err != nil {
			return err
		}
		if err := verifyCarDB(path, f.mark, carRows); err != nil {
			return err
		}
	}
	whole, err := os.ReadFile(filepath.Join(dir, "plain.slt"))
	if err != nil {
		return err
	}
	if len(whole) < 8*sqlitePage {
		return fmt.Errorf("plain.slt is %d bytes, fewer than 8 pages", len(whole))
	}
	cutOld := append(append(append([]byte(nil), whole[:92]...), 0, 0, 0, 0), whole[96:len(whole)/2]...)
	notSQLite := append(append(make([]byte, 68), "FH2D"...), make([]byte, 100)...)
	for _, f := range []struct {
		name string
		data []byte
	}{
		{"cut.slt", whole[:len(whole)/2]}, // a copy stopped half way
		{"cut-old.slt", cutOld},           // the same, with the page count not kept
		{"longer.slt", append(append([]byte(nil), whole...), make([]byte, sqlitePage)...)}, // more bytes than its pages: still whole
		{"not-sqlite.slt", notSQLite}, // the mark's place holds "FH2D" and nothing else is SQLite
		{"short.slt", whole[:80]},
	} {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, 0o644); err != nil {
			return err
		}
	}
	// the cut copy and the one without a kept page count are what their names say
	if h, err := readHeader(filepath.Join(dir, "cut.slt")); err != nil || h.validFor != h.changeNo || int64(h.sizePages)*int64(h.pageSize) <= int64(h.fileLength) {
		return fmt.Errorf("cut.slt is not a cut copy of a whole database (%+v, %v)", h, err)
	}
	if h, err := readHeader(filepath.Join(dir, "cut-old.slt")); err != nil || h.validFor == h.changeNo {
		return fmt.Errorf("cut-old.slt still keeps its page count (%+v, %v)", h, err)
	}
	return nil
}

// writeFilesFixtures writes what test_gamedb_files.sh reads: three one-row car databases that differ in their row (server, pack and new-pack),
// and production.inc, the part of the shim's source from file_stamp up to the mods section, which the test compiles with its own stand-ins.
func writeFilesFixtures(dir, modSource string) error {
	for _, name := range []string{"server", "pack", "new-pack"} {
		path := filepath.Join(dir, name+".slt")
		if err := writeCarDB(path, 0, [][2]any{{1, name}}); err != nil {
			return err
		}
		if err := verifyCarDB(path, 0, 1); err != nil {
			return err
		}
		var got string
		db, err := sql.Open("sqlite", dbURI(path, "?mode=ro"))
		if err != nil {
			return err
		}
		err = db.QueryRow("SELECT Name FROM Data_Car WHERE Id = 1").Scan(&got)
		db.Close()
		if err != nil || got != name {
			return fmt.Errorf("%s: row 1 is %q (%v), want %q", path, got, err, name)
		}
	}
	src, err := os.ReadFile(modSource)
	if err != nil {
		return err
	}
	text := string(src)
	start := strings.Index(text, productionFrom)
	if start < 0 {
		return fmt.Errorf("%s has no %q", modSource, productionFrom)
	}
	end := strings.Index(text[start:], productionTo)
	if end < 0 {
		return fmt.Errorf("%s has no %q after it", modSource, productionTo)
	}
	return os.WriteFile(filepath.Join(dir, "production.inc"), []byte(text[start:start+end]), 0o644)
}
