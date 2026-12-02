package main

import (
	"archive/zip"
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
)

// The C helper of test_inflate.sh is `helper IN SIZE`: it inflates the raw deflate stream in the file IN into exactly SIZE bytes and writes
// them to stdout. Exit 0: it decoded cleanly to SIZE bytes. Exit 1 (exitRefused): it refused the stream. Exit 2: its guard bytes around the
// output were overwritten. Exit 3: it could not read IN. Anything else (a signal, a Windows status) is a crash.
const exitRefused = 1

// inflater inflates raw into size bytes: what the helper wrote and its exit status, or an error when it could not be run at all.
type inflater func(raw []byte, size int) (out []byte, exit int, err error)

// dataKind is one kind of input the streams are made from. toks, when there are any, are the literals and matches that make data: the fixed-Huffman
// writer then also writes exactly those, besides what each encoding finds for itself.
type dataKind struct {
	name string
	data []byte
	toks []token
}

// codeCoverage is a stream in which every entry of the C decoder's length and distance tables is used, which no encoder is bound to do on its own:
// 40000 random literals (so every distance reaches back), then a match of each length code at its first and its last length (3..258) and of each
// distance code at its first and its last distance (1..32768).
func codeCoverage() dataKind {
	r := rand.New(rand.NewPCG(11, 11))
	var toks []token
	for range 40000 {
		toks = append(toks, token{lit: byte(r.UintN(256))})
	}
	for i := range lengthBase {
		last := min(lengthBase[i]+1<<lengthExtra[i]-1, deflateMaxMatch-1) // 258 is code 285 alone: code 284 ends at 257
		if i == len(lengthBase)-1 {
			last = deflateMaxMatch
		}
		toks = append(toks, token{length: lengthBase[i], dist: 1000 + 37*i}, token{length: last, dist: 1000 + 37*i})
	}
	for i := range distBase {
		toks = append(toks, token{length: 3 + i%4, dist: distBase[i]}, token{length: 3 + (i+1)%5, dist: distBase[i] + 1<<distExtra[i] - 1})
	}
	return dataKind{"a match of every length and distance code", expandTokens(toks), toks}
}

// inflateWords are the pieces of the text kind: what the game's stateflow XML is made of.
var inflateWords = [][]byte{
	[]byte("<state id="), []byte("node"), []byte("exit"), []byte("target="), []byte("\r\n    "), []byte("global."), []byte("network."), []byte("behavior"),
}

// dataKinds are the inputs: the four of the Python check (nothing, one byte, 70000 random bytes, 40000 words of text) and four more that
// reach what those may never have made: a long run (matches of 258 at distance 1), a block repeated at the largest distance deflate has
// (32768: the last distance code, with its 13 extra bits), random and text data alternating (stored and compressed blocks in one stream), and
// codeCoverage (every length and distance code).
func dataKinds() []dataKind {
	r := rand.New(rand.NewPCG(7, 7))
	random := func(n int) []byte {
		b := make([]byte, n)
		for i := range b {
			b[i] = byte(r.UintN(256))
		}
		return b
	}
	text := func(words int) []byte {
		var b []byte
		for range words {
			b = append(b, inflateWords[r.IntN(len(inflateWords))]...)
		}
		return b
	}
	block := random(deflateWindow)
	far := append(append(append([]byte(nil), block...), block...), random(500)...)
	mixed := append(append(append(random(30000), text(5000)...), random(30000)...), text(5000)...)
	return []dataKind{
		{"empty", []byte{}, nil},
		{"one byte", []byte("a"), nil},
		{"random 70000 bytes", random(70000), nil},
		{"text 40000 words", text(40000), nil},
		{"run of 100000 bytes", bytes.Repeat([]byte{'x'}, 100000), nil},
		{"a block repeated at distance 32768", far, nil},
		{"random and text alternating", mixed, nil},
		codeCoverage(),
	}
}

// encoding is one way of compressing: compress/flate at a level (0 is stored blocks, 1 to 9, and Huffman-only), or the fixed-Huffman writer.
type encoding struct {
	name   string
	encode func(data []byte) []byte
}

func flateEncoder(level int) func([]byte) []byte {
	return func(data []byte) []byte {
		var buf bytes.Buffer
		w, err := flate.NewWriter(&buf, level)
		if err != nil {
			panic(err) // a level this program names itself
		}
		w.Write(data)
		if err := w.Close(); err != nil {
			panic(err) // a bytes.Buffer does not fail
		}
		return buf.Bytes()
	}
}

// encodings, with the strategies of the Python check beside them: levels 0 to 9 of compress/flate (the default strategy; level 0 writes stored
// blocks), flate.HuffmanOnly (Z_HUFFMAN_ONLY), the fixed-Huffman writer with three match searches (Z_FIXED) and with runs only (Z_RLE).
func encodings() []encoding {
	var e []encoding
	for level := 0; level <= 9; level++ {
		e = append(e, encoding{fmt.Sprintf("flate level %d", level), flateEncoder(level)})
	}
	e = append(e, encoding{"flate Huffman only", flateEncoder(flate.HuffmanOnly)})
	for _, chain := range []int{1, 8, 64} {
		e = append(e, encoding{fmt.Sprintf("fixed blocks, match chain %d", chain), fixedEncoder(chain, false)})
	}
	return append(e, encoding{"fixed blocks, runs only", fixedEncoder(0, true)})
}

// stream is one raw deflate stream and the data it must inflate to.
type stream struct {
	kind, encoding string
	data, raw      []byte
}

// designedEncoding is the fixed-Huffman writer given exactly the tokens a kind was made from.
func designedEncoding(k dataKind) encoding {
	return encoding{"fixed blocks, the designed matches", func([]byte) []byte { return encodeFixed(k.toks) }}
}

// corpus is every data kind in every encoding, and the two dynamic headers at the limits of the format (deflate_dynamic.go).
var corpus = sync.OnceValue(func() []stream {
	var all []stream
	for _, k := range dataKinds() {
		encs := encodings()
		if k.toks != nil {
			encs = append(encs, designedEncoding(k))
		}
		for _, e := range encs {
			all = append(all, stream{k.name, e.name, k.data, e.encode(k.data)})
		}
	}
	// the smallest and the largest dynamic header the format allows
	for _, h := range [][2]int{{257, 1}, {286, 30}} {
		all = append(all, stream{"one byte", fmt.Sprintf("dynamic block with %d and %d code lengths", h[0], h[1]), []byte("a"), dynamicStream(h[0], h[1])})
	}
	return all
})

// referenceInflate decodes a raw deflate stream with compress/flate: what the stream stands for, or why it is not a whole stream.
func referenceInflate(raw []byte) ([]byte, error) {
	r := flate.NewReader(bytes.NewReader(raw))
	defer r.Close()
	return io.ReadAll(r)
}

// firstBlockType is BTYPE of a stream's first block: 0 stored, 1 fixed Huffman, 2 dynamic Huffman.
func firstBlockType(raw []byte) int { return int(raw[0]>>1) & 3 }

// negative is a stream the C decoder must refuse for the size it is given.
type negative struct {
	name string
	raw  []byte
	size int
}

// negatives are the eight inputs of the Python check, then four dynamic headers that declare more codes than the format allows, and then, for
// every kind of data but the empty one and for stored, dynamic and fixed blocks, the stream with its last byte missing and with a size one
// under and one over what it holds.
var negatives = sync.OnceValue(func() []negative {
	valid := flateEncoder(flate.DefaultCompression)([]byte("abcdefghij"))
	neg := []negative{
		{"no input at all", nil, 0},
		{"the reserved block type", []byte{0x07}, 0},
		{"a stored block with 3 of its 5 bytes", []byte("\x01\x05\x00\xfa\xffabc"), 5},
		{"a stored block whose LEN and NLEN disagree", []byte("\x01\x01\x00\xff\xffA"), 1},
		{"a fixed block with a match before the start", []byte{0x03, 0x02, 0x00}, 3},
		{"a valid stream of 10 bytes, 9 expected", valid, 9},
		{"a valid stream of 10 bytes, 11 expected", valid, 11},
		{"a valid stream of 10 bytes without its last byte", valid[:len(valid)-1], 10},
	}
	// a dynamic header that declares too many codes: 287 and 288 literal/length codes, 31 and 32 distance codes (the rest of the block is sound)
	for _, h := range [][2]int{{287, 1}, {288, 1}, {257, 31}, {257, 32}} {
		neg = append(neg, negative{fmt.Sprintf("a dynamic block that declares %d literal/length and %d distance codes", h[0], h[1]), dynamicStream(h[0], h[1]), 1})
	}
	for _, k := range dataKinds() {
		if len(k.data) == 0 {
			continue
		}
		encs := []encoding{{"stored", flateEncoder(0)}, {"dynamic", flateEncoder(6)}, {"fixed", fixedEncoder(8, false)}}
		if k.toks != nil {
			encs = append(encs, designedEncoding(k))
		}
		for _, e := range encs {
			raw := e.encode(k.data)
			who := fmt.Sprintf("%s, %s blocks, ", k.name, e.name)
			neg = append(neg,
				negative{who + "last byte missing", raw[:len(raw)-1], len(k.data)},
				negative{who + "one byte too few expected", raw, len(k.data) - 1},
				negative{who + "one byte too many expected", raw, len(k.data) + 1})
		}
	}
	return neg
})

// inflateReport counts what checkInflate ran.
type inflateReport struct {
	streams   int    // streams that must inflate to their data
	refused   int    // inputs that must be refused
	firstType [3]int // the first blocks of the streams: stored, fixed, dynamic
}

func (r inflateReport) String() string {
	return fmt.Sprintf("%d streams inflated, %d inputs refused; first blocks: %d stored, %d fixed, %d dynamic",
		r.streams, r.refused, r.firstType[0], r.firstType[1], r.firstType[2])
}

// checkInflate runs every stream and every negative through run (the C decoder). A stream that compress/flate does not read back to its data
// (a fault of the writer here) and a negative that compress/flate reads to its declared size (not a case to refuse) are errors of their own,
// said so: they are faults of the case, not of the C code.
func checkInflate(run inflater) (inflateReport, error) {
	var rep inflateReport
	for _, s := range corpus() {
		if ref, err := referenceInflate(s.raw); err != nil || !bytes.Equal(ref, s.data) {
			return rep, fmt.Errorf("compress/flate does not read back %s, %s (%v): the case is broken, not the C code", s.kind, s.encoding, err)
		}
		out, exit, err := run(s.raw, len(s.data))
		switch {
		case err != nil:
			return rep, fmt.Errorf("%s, %s: %v", s.kind, s.encoding, err)
		case exit != 0:
			return rep, fmt.Errorf("inflate refused or crashed (exit %d): %s, %d bytes, %s", exit, s.kind, len(s.data), s.encoding)
		case !bytes.Equal(out, s.data):
			return rep, fmt.Errorf("inflate mismatch: %s, %d bytes, %s", s.kind, len(s.data), s.encoding)
		}
		rep.streams++
		rep.firstType[firstBlockType(s.raw)]++
	}
	if rep.firstType[0] == 0 || rep.firstType[1] == 0 || rep.firstType[2] == 0 {
		return rep, fmt.Errorf("the streams do not begin with all three block types (stored, fixed, dynamic: %v): the corpus lost one", rep.firstType)
	}
	// Exit 1 means the decoder refused the input; 2 is guard corruption and anything else is a crash. Empty output alone is never success.
	for _, n := range negatives() {
		if ref, err := referenceInflate(n.raw); err == nil && len(ref) == n.size {
			return rep, fmt.Errorf("%s: compress/flate reads %d bytes from it, so it is not a case to refuse", n.name, n.size)
		}
		_, exit, err := run(n.raw, n.size)
		switch {
		case err != nil:
			return rep, fmt.Errorf("%s: %v", n.name, err)
		case exit != exitRefused:
			return rep, fmt.Errorf("inflate invalid input not safely rejected: %s (%x), output size %d, exit %d", n.name, n.raw, n.size, exit)
		}
		rep.refused++
	}
	return rep, nil
}

// zipEntry reads one entry of a zip with archive/zip: its raw deflate data, the size it inflates to, and what it inflates to.
func zipEntry(zipPath, name string) (raw []byte, size int, want []byte, err error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, 0, nil, err
	}
	defer zr.Close()
	for _, f := range zr.File {
		if f.Name != name {
			continue
		}
		if f.Method != zip.Deflate {
			return nil, 0, nil, fmt.Errorf("%s in %s is not deflated (method %d)", name, zipPath, f.Method)
		}
		off, err := f.DataOffset()
		if err != nil {
			return nil, 0, nil, err
		}
		file, err := os.Open(zipPath)
		if err != nil {
			return nil, 0, nil, err
		}
		defer file.Close()
		raw = make([]byte, f.CompressedSize64)
		if _, err := file.ReadAt(raw, off); err != nil {
			return nil, 0, nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, 0, nil, err
		}
		defer rc.Close()
		want, err = io.ReadAll(rc)
		return raw, int(f.UncompressedSize64), want, err
	}
	return nil, 0, nil, fmt.Errorf("%s has no entry %s", zipPath, name)
}

// checkZip inflates global.xml of a stateflow.zip with run and compares it with what archive/zip reads from the same entry.
func checkZip(run inflater, zipPath string) error {
	raw, size, want, err := zipEntry(zipPath, "global.xml")
	if err != nil {
		return err
	}
	out, exit, err := run(raw, size)
	switch {
	case err != nil:
		return err
	case exit != 0:
		return fmt.Errorf("inflate of global.xml refused or crashed (exit %d)", exit)
	case !bytes.Equal(out, want):
		return errors.New("inflate mismatch on global.xml")
	}
	return nil
}

// runInflateHelper runs the compiled C helper on a stream: the helper reads its input from a file, so the stream is written to one in dir.
func runInflateHelper(helper, dir string) inflater {
	in := filepath.Join(dir, "in")
	return func(raw []byte, size int) ([]byte, int, error) {
		if err := os.WriteFile(in, raw, 0o644); err != nil {
			return nil, 0, err
		}
		cmd := exec.Command(helper, in, strconv.Itoa(size))
		var stdout bytes.Buffer
		cmd.Stdout = &stdout
		err := cmd.Run()
		var ee *exec.ExitError
		switch {
		case err == nil:
			return stdout.Bytes(), 0, nil
		case errors.As(err, &ee):
			return stdout.Bytes(), ee.ExitCode(), nil
		}
		return nil, 0, err
	}
}

// inflateMain is `shimcheck inflate HELPER [ZIP]`.
func inflateMain(helper, zipPath string) error {
	dir, err := os.MkdirTemp("", "shimcheck-inflate")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	run := runInflateHelper(helper, dir)
	rep, err := checkInflate(run)
	if err != nil {
		return err
	}
	cases := rep.streams + rep.refused
	if zipPath != "" {
		if err := checkZip(run, zipPath); err != nil {
			return err
		}
		cases++
	}
	fmt.Printf("inflate: ok (%d cases: %s)\n", cases, rep)
	return nil
}
