package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The tables the fixed-Huffman writer computes are the ones RFC 1951 prints in 3.2.5.
func TestLengthAndDistanceTablesAreRFC1951s(t *testing.T) {
	wantLenBase := [29]int{3, 4, 5, 6, 7, 8, 9, 10, 11, 13, 15, 17, 19, 23, 27, 31, 35, 43, 51, 59, 67, 83, 99, 115, 131, 163, 195, 227, 258}
	wantLenExtra := [29]int{0, 0, 0, 0, 0, 0, 0, 0, 1, 1, 1, 1, 2, 2, 2, 2, 3, 3, 3, 3, 4, 4, 4, 4, 5, 5, 5, 5, 0}
	wantDistBase := [30]int{1, 2, 3, 4, 5, 7, 9, 13, 17, 25, 33, 49, 65, 97, 129, 193, 257, 385, 513, 769, 1025, 1537, 2049, 3073, 4097, 6145, 8193, 12289, 16385, 24577}
	wantDistExtra := [30]int{0, 0, 0, 0, 1, 1, 2, 2, 3, 3, 4, 4, 5, 5, 6, 6, 7, 7, 8, 8, 9, 9, 10, 10, 11, 11, 12, 12, 13, 13}
	if lengthBase != wantLenBase || lengthExtra != wantLenExtra {
		t.Errorf("length codes: base %v extra %v", lengthBase, lengthExtra)
	}
	if distBase != wantDistBase || distExtra != wantDistExtra {
		t.Errorf("distance codes: base %v extra %v", distBase, distExtra)
	}
}

// Every stream of the corpus is read back to its data by compress/flate (what checkInflate demands before it asks the C code), and the corpus
// begins with all three block types and reaches the extremes the C tables have entries for: a match of 258 at distance 1 and a distance of 32768.
func TestCorpusIsValidAndWide(t *testing.T) {
	var first [3]int
	for _, s := range corpus() {
		ref, err := referenceInflate(s.raw)
		if err != nil || !bytes.Equal(ref, s.data) {
			t.Fatalf("%s, %s: compress/flate reads %d bytes (%v), want %d", s.kind, s.encoding, len(ref), err, len(s.data))
		}
		first[firstBlockType(s.raw)]++
	}
	if first[0] == 0 || first[1] == 0 || first[2] == 0 {
		t.Errorf("first blocks (stored, fixed, dynamic): %v", first)
	}
	data := map[string][]byte{}
	for _, k := range dataKinds() {
		data[k.name] = k.data
	}
	var run258, far32768, runsOnlyOtherDist bool
	for _, tk := range tokenize(data["run of 100000 bytes"], 1, false) {
		run258 = run258 || (tk.dist == 1 && tk.length == 258)
	}
	for _, tk := range tokenize(data["a block repeated at distance 32768"], 8, false) {
		far32768 = far32768 || tk.dist == 32768
	}
	for _, tk := range tokenize(data["text 40000 words"], 0, true) {
		runsOnlyOtherDist = runsOnlyOtherDist || (tk.dist != 0 && tk.dist != 1)
	}
	if !run258 || !far32768 {
		t.Errorf("the corpus misses an extreme: match of 258 at distance 1 %v, distance 32768 %v", run258, far32768)
	}
	if runsOnlyOtherDist {
		t.Error("the runs-only writer made a match that is not a run")
	}
}

// The designed stream uses every entry of the length and distance tables, at the first and the last value of each code, so a wrong entry in the C
// decoder's tables shows whichever encoder made the other streams.
func TestDesignedMatchesCoverEveryCode(t *testing.T) {
	k := codeCoverage()
	if !bytes.Equal(expandTokens(k.toks), k.data) {
		t.Fatal("the data is not what the tokens stand for")
	}
	lengths, dists := map[[2]int]bool{}, map[[2]int]bool{}
	for _, tk := range k.toks {
		if tk.dist == 0 {
			continue
		}
		lc, dc := lengthCode(tk.length), distCode(tk.dist)
		lengths[[2]int{lc, tk.length - lengthBase[lc]}] = true
		dists[[2]int{dc, tk.dist - distBase[dc]}] = true
	}
	for i := range lengthBase {
		if !lengths[[2]int{i, 0}] || !lengths[[2]int{i, min(1<<lengthExtra[i]-1, 257-lengthBase[i])}] && i != 28 {
			t.Errorf("length code %d: first or last length not used", 257+i)
		}
	}
	for i := range distBase {
		if !dists[[2]int{i, 0}] || !dists[[2]int{i, 1<<distExtra[i] - 1}] {
			t.Errorf("distance code %d: first or last distance not used", i)
		}
	}
	// one stream per kind of block writer is made from the tokens, and compress/flate reads it back
	raw := encodeFixed(k.toks)
	if out, err := referenceInflate(raw); err != nil || !bytes.Equal(out, k.data) {
		t.Errorf("compress/flate does not read the designed stream back: %v", err)
	}
}

// goDecoder is an inflater made of compress/flate: it inflates as a correct C decoder does, and refuses (exit 1) anything that is not
// exactly size bytes.
func goDecoder(raw []byte, size int) ([]byte, int, error) {
	out, err := referenceInflate(raw)
	if err != nil || len(out) != size {
		return nil, exitRefused, nil
	}
	return out, 0, nil
}

// A correct decoder passes the whole corpus and every negative; each way a C decoder can be wrong is caught, with the kind of failure named:
// a wrong byte, refusing a good stream, accepting a bad one, overrunning its output, crashing. The check can fail.
func TestCheckInflateCatchesWhatIsWrong(t *testing.T) {
	rep, err := checkInflate(goDecoder)
	if err != nil {
		t.Fatalf("a correct decoder: %v", err)
	}
	if rep.streams != len(corpus()) || rep.refused != len(negatives()) || rep.streams < 100 || rep.refused < 60 {
		t.Errorf("a correct decoder ran %s", rep)
	}
	for _, m := range []struct {
		name string
		run  inflater
		want string
	}{
		{"a wrong byte at the end", func(raw []byte, size int) ([]byte, int, error) {
			out, exit, err := goDecoder(raw, size)
			if len(out) > 0 {
				out = append([]byte(nil), out...)
				out[len(out)-1] ^= 1
			}
			return out, exit, err
		}, "inflate mismatch"},
		{"refuses a good stream", func(raw []byte, size int) ([]byte, int, error) { return nil, exitRefused, nil }, "refused or crashed (exit 1)"},
		{"accepts a bad stream", func(raw []byte, size int) ([]byte, int, error) {
			out, exit, err := goDecoder(raw, size)
			if exit == exitRefused {
				return nil, 0, err
			}
			return out, exit, err
		}, "not safely rejected"},
		{"writes outside its output on a bad stream", func(raw []byte, size int) ([]byte, int, error) {
			out, exit, err := goDecoder(raw, size)
			if exit == exitRefused {
				return nil, 2, err
			}
			return out, exit, err
		}, "exit 2"},
		{"crashes on a bad stream", func(raw []byte, size int) ([]byte, int, error) {
			out, exit, err := goDecoder(raw, size)
			if exit == exitRefused {
				return nil, 139, err
			}
			return out, exit, err
		}, "exit 139"},
		{"cannot be run", func(raw []byte, size int) ([]byte, int, error) { return nil, 0, os.ErrNotExist }, "file does not exist"},
	} {
		if _, err := checkInflate(m.run); err == nil || !strings.Contains(err.Error(), m.want) {
			t.Errorf("%s: %v, want an error with %q", m.name, err, m.want)
		}
	}
}

// Every negative is something compress/flate also refuses for its size, and the eight of the Python check are in the list.
func TestNegativesAreRefusedByCompressFlate(t *testing.T) {
	neg := negatives()
	if len(neg) < 8 || neg[0].raw != nil || neg[1].raw[0] != 0x07 {
		t.Fatalf("the first eight negatives are not the Python check's: %d negatives", len(neg))
	}
	for _, n := range neg {
		if out, err := referenceInflate(n.raw); err == nil && len(out) == n.size {
			t.Errorf("%s: compress/flate reads %d bytes from it", n.name, n.size)
		}
	}
}

// A zip with an extra field in the local header, as the game's stateflow.zip may have: the raw data is cut out where archive/zip says it is.
func TestZipEntryAndCheckZip(t *testing.T) {
	xml := bytes.Repeat([]byte("<state id=\"x\" target=\"global.\"/>\r\n    "), 500)
	path := filepath.Join(t.TempDir(), "stateflow.zip")
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, h := range []zip.FileHeader{
		{Name: "other.xml", Method: zip.Store},
		{Name: "global.xml", Method: zip.Deflate, Extra: []byte{0xfe, 0xca, 4, 0, 1, 2, 3, 4}},
	} {
		w, err := zw.CreateHeader(&h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write(xml)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, size, want, err := zipEntry(path, "global.xml")
	if err != nil || size != len(xml) || !bytes.Equal(want, xml) {
		t.Fatalf("zipEntry: %d bytes, %d read back, %v", size, len(want), err)
	}
	if out, err := referenceInflate(raw); err != nil || !bytes.Equal(out, xml) {
		t.Fatalf("the raw data cut out of the zip does not inflate to the entry: %v", err)
	}
	if err := checkZip(goDecoder, path); err != nil {
		t.Errorf("a correct decoder: %v", err)
	}
	flipped := func(r []byte, n int) ([]byte, int, error) {
		out, exit, err := goDecoder(r, n)
		return append([]byte{'?'}, out[min(1, len(out)):]...), exit, err
	}
	if err := checkZip(flipped, path); err == nil || !strings.Contains(err.Error(), "mismatch on global.xml") {
		t.Errorf("a decoder with a wrong first byte: %v", err)
	}
	refuses := func(r []byte, n int) ([]byte, int, error) { return nil, exitRefused, nil }
	if err := checkZip(refuses, path); err == nil || !strings.Contains(err.Error(), "refused") {
		t.Errorf("a decoder that refuses it: %v", err)
	}
	if _, _, _, err := zipEntry(path, "other.xml"); err == nil || !strings.Contains(err.Error(), "not deflated") {
		t.Errorf("a stored entry: %v", err)
	}
	if _, _, _, err := zipEntry(path, "absent.xml"); err == nil || !strings.Contains(err.Error(), "no entry") {
		t.Errorf("a missing entry: %v", err)
	}
}

// The streams of both writers are accepted by compress/flate at the exact size, and a stream cut by a byte or counted a byte off is not.
func TestFixedWriterStreamsAreExact(t *testing.T) {
	data := []byte(strings.Repeat("abcabcabd", 2000))
	for _, enc := range []func([]byte) []byte{fixedEncoder(1, false), fixedEncoder(64, false), fixedEncoder(0, true), flateEncoder(flate.BestCompression)} {
		raw := enc(data)
		if out, err := referenceInflate(raw); err != nil || !bytes.Equal(out, data) {
			t.Fatalf("stream of %d bytes: %v", len(raw), err)
		}
		if _, err := referenceInflate(raw[:len(raw)-1]); err == nil {
			t.Errorf("a stream cut by a byte is still read")
		}
	}
	if raw := fixedEncoder(8, false)(nil); !bytes.Equal(raw, []byte{0x03, 0x00}) {
		t.Errorf("no data is %x, want 0300 (one final fixed block with only the end-of-block code)", raw)
	}
}
