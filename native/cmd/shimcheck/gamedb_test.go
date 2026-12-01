package main

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The eight files test_gamedb_keep.sh reads are what the C test assumes, read back here with the SQL driver and by the file format's offsets.
func TestKeepFixtures(t *testing.T) {
	dir := t.TempDir()
	if err := writeKeepFixtures(dir); err != nil {
		t.Fatal(err)
	}
	whole := readFile(t, filepath.Join(dir, "plain.slt"))
	if len(whole) < 8*4096 || len(whole)%4096 != 0 || !bytes.HasPrefix(whole, []byte("SQLite format 3\x00")) {
		t.Fatalf("plain.slt: %d bytes", len(whole))
	}
	for _, c := range []struct {
		name string
		mark string // header bytes 68..71, the application_id
	}{{"plain.slt", "\x00\x00\x00\x00"}, {"marked.slt", "FH2D"}, {"other-id.slt", "FH2E"}} {
		b := readFile(t, filepath.Join(dir, c.name))
		if len(b) != len(whole) || string(b[68:72]) != c.mark {
			t.Errorf("%s: %d bytes, application_id % x, want %d bytes and % x", c.name, len(b), b[68:72], len(whole), c.mark)
		}
		db, err := sql.Open("sqlite", dbURI(filepath.Join(dir, c.name), "?mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		var rows int
		var name, check string
		if err := db.QueryRow("SELECT COUNT(*) FROM Data_Car").Scan(&rows); err != nil || rows != 400 {
			t.Errorf("%s: %d rows (%v)", c.name, rows, err)
		}
		if err := db.QueryRow("SELECT Name FROM Data_Car WHERE Id = 7").Scan(&name); err != nil || name != strings.Repeat("car 7", 20) {
			t.Errorf("%s: row 7 is %q (%v)", c.name, name, err)
		}
		if err := db.QueryRow("PRAGMA integrity_check").Scan(&check); err != nil || check != "ok" {
			t.Errorf("%s: integrity_check %q (%v)", c.name, check, err)
		}
		db.Close()
	}
	// the header's page count is kept and matches the length of the whole file
	if pages, validFor, change := binary.BigEndian.Uint32(whole[28:]), binary.BigEndian.Uint32(whole[92:]), binary.BigEndian.Uint32(whole[24:]); int(pages)*4096 != len(whole) || validFor != change || change == 0 {
		t.Errorf("plain.slt: header says %d pages for %d bytes, valid for change %d of %d", pages, len(whole), validFor, change)
	}
	cut := readFile(t, filepath.Join(dir, "cut.slt"))
	if !bytes.Equal(cut, whole[:len(whole)/2]) {
		t.Errorf("cut.slt is not the first half of plain.slt (%d bytes)", len(cut))
	}
	old := readFile(t, filepath.Join(dir, "cut-old.slt"))
	if len(old) != len(cut) || !bytes.Equal(old[:92], whole[:92]) || !bytes.Equal(old[92:96], []byte{0, 0, 0, 0}) || !bytes.Equal(old[96:], whole[96:len(cut)]) {
		t.Errorf("cut-old.slt is not cut.slt with bytes 92..95 zero (%d bytes)", len(old))
	}
	longer := readFile(t, filepath.Join(dir, "longer.slt"))
	if len(longer) != len(whole)+4096 || !bytes.Equal(longer[:len(whole)], whole) || !bytes.Equal(longer[len(whole):], make([]byte, 4096)) {
		t.Errorf("longer.slt is %d bytes, not plain.slt and 4096 zero bytes", len(longer))
	}
	junk := readFile(t, filepath.Join(dir, "not-sqlite.slt"))
	if len(junk) != 172 || string(junk[68:72]) != "FH2D" || bytes.Count(junk, []byte{0}) != 168 {
		t.Errorf("not-sqlite.slt: %d bytes with the mark at 68: % x", len(junk), junk[64:76])
	}
	if short := readFile(t, filepath.Join(dir, "short.slt")); !bytes.Equal(short, whole[:80]) {
		t.Errorf("short.slt is %d bytes, not the first 80 of plain.slt", len(short))
	}
	if left, err := filepath.Glob(filepath.Join(dir, "*-journal")); err != nil || len(left) != 0 {
		t.Errorf("a journal is left behind: %v %v", left, err)
	}
}

// What verifyCarDB checks can fail: a file with another application_id, another number of rows or a page count that is not kept is refused.
func TestVerifyCarDBRefusesWhatIsNotRight(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.slt")
	if err := writeCarDB(path, platformMark, manyCars()); err != nil {
		t.Fatal(err)
	}
	if err := verifyCarDB(path, platformMark, carRows); err != nil {
		t.Fatalf("a right file: %v", err)
	}
	for _, c := range []struct {
		name string
		mark uint32
		rows int
		want string
	}{{"another application_id", otherMark, carRows, "application_id"}, {"another number of rows", platformMark, carRows + 1, "rows"}} {
		if err := verifyCarDB(path, c.mark, c.rows); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	b := readFile(t, path)
	copy(b[92:96], []byte{0, 0, 0, 0})
	old := filepath.Join(dir, "old.slt")
	if err := os.WriteFile(old, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := verifyCarDB(old, platformMark, carRows); err == nil || !strings.Contains(err.Error(), "not kept") {
		t.Errorf("a page count that is not kept: %v", err)
	}
	if err := verifyCarDB(filepath.Join(dir, "absent.slt"), 0, 1); err == nil {
		t.Error("a file that is not there")
	}
}

const modSourceStart = "static int file_stamp("

// production.inc is the part of the source from file_stamp to the mods section; the three databases hold one row each, with different names.
func TestFilesFixtures(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "fh2mp_mod.c")
	body := modSourceStart + "const WCHAR *path) {\n    return 1;\n}\n\n"
	text := "int before(void);\n" + body + "/* The mods (other than FH2MP) whose database changes */\nint after(void);\n"
	if err := os.WriteFile(src, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := os.Mkdir(out, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeFilesFixtures(out, src); err != nil {
		t.Fatal(err)
	}
	if got := string(readFile(t, filepath.Join(out, "production.inc"))); got != body {
		t.Errorf("production.inc is %q, want %q", got, body)
	}
	for _, name := range []string{"server", "pack", "new-pack"} {
		db, err := sql.Open("sqlite", dbURI(filepath.Join(out, name+".slt"), "?mode=ro"))
		if err != nil {
			t.Fatal(err)
		}
		var id int
		var got string
		if err := db.QueryRow("SELECT Id, Name FROM Data_Car").Scan(&id, &got); err != nil || id != 1 || got != name {
			t.Errorf("%s.slt: row %d %q (%v)", name, id, got, err)
		}
		db.Close()
	}
	// a source that lacks either end is an error, and writes no production.inc
	for name, bad := range map[string]string{"no start": "int x;\n/* The mods (other than FH2MP) */\n", "no end": body, "end before start": "/* The mods (other than FH2MP) */\n" + body} {
		if err := os.WriteFile(src, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		if err := writeFilesFixtures(out, src); err == nil {
			t.Errorf("%s: no error", name)
		} else if _, statErr := os.Stat(filepath.Join(out, "production.inc")); statErr == nil {
			t.Errorf("%s: production.inc was written (%v)", name, err)
		}
	}
}

// The slice test_gamedb_files.sh compiles is there in the shim's own source: both ends are found, in this order, with the function in it.
func TestProductionSliceOfTheShimSource(t *testing.T) {
	out := t.TempDir()
	if err := writeFilesFixtures(out, filepath.Join("..", "..", "..", "shim", "src", "fh2mp_mod.c")); err != nil {
		t.Fatal(err)
	}
	inc := string(readFile(t, filepath.Join(out, "production.inc")))
	if !strings.HasPrefix(inc, modSourceStart) || strings.Contains(inc, productionTo) || !strings.Contains(inc, "gamedb_keep_other(") || len(inc) < 1000 {
		t.Errorf("production.inc: %d bytes, starts %.40q", len(inc), inc)
	}
}
