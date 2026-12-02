package main

// A raw deflate writer that writes fixed-Huffman blocks only (RFC 1951 3.2.6). compress/flate picks the block type itself and never takes
// "fixed" or "runs only" as an order, and zlib's Z_FIXED and Z_RLE strategies, which the Python check used, have no counterpart in it. The
// streams made here are decoded by compress/flate before they reach the C decoder (checkReferenceDecodes), so a fault in this writer is
// found there and is never blamed on the code under test. The length and distance tables are computed from the structure RFC 1951 3.2.5
// gives (extra bits grow by one every four length codes and every two distance codes), not copied from the C decoder; the test compares
// them with the RFC's printed tables.

const (
	deflateWindow   = 32768 // the largest distance a match may reach back
	deflateMaxMatch = 258
	deflateMinMatch = 3
	// fixedBlockTokens is how many symbols go into one block: the large data kinds get several blocks, with matches across them.
	fixedBlockTokens = 12000
)

var (
	lengthBase, lengthExtra [29]int // length codes 257..285
	distBase, distExtra     [30]int // distance codes 0..29
)

func init() {
	base := deflateMinMatch
	for i := 0; i < 28; i++ {
		lengthExtra[i] = max(0, i/4-1)
		lengthBase[i] = base
		base += 1 << lengthExtra[i]
	}
	lengthBase[28], lengthExtra[28] = deflateMaxMatch, 0 // code 285 is length 258 itself
	base = 1
	for i := 0; i < 30; i++ {
		distExtra[i] = max(0, i/2-1)
		distBase[i] = base
		base += 1 << distExtra[i]
	}
}

// bitWriter packs bits the way deflate does: into the low bits of each byte first.
type bitWriter struct {
	out []byte
	acc uint64
	n   uint
}

// bits writes the low n bits of v, least significant first (block headers, extra bits).
func (w *bitWriter) bits(v uint32, n uint) {
	w.acc |= uint64(v) << w.n
	w.n += n
	for w.n >= 8 {
		w.out = append(w.out, byte(w.acc))
		w.acc >>= 8
		w.n -= 8
	}
}

// code writes a Huffman code of n bits, most significant bit first.
func (w *bitWriter) code(c uint32, n uint) {
	var r uint32
	for i := uint(0); i < n; i++ {
		r |= (c >> i & 1) << (n - 1 - i)
	}
	w.bits(r, n)
}

// bytes ends the stream: the last byte is padded with zero bits.
func (w *bitWriter) bytes() []byte {
	if w.n > 0 {
		w.out = append(w.out, byte(w.acc))
		w.acc, w.n = 0, 0
	}
	return w.out
}

// fixedSymbol writes literal/length symbol s (0..285) with its fixed code.
func (w *bitWriter) fixedSymbol(s int) {
	switch {
	case s <= 143:
		w.code(uint32(0x30+s), 8)
	case s <= 255:
		w.code(uint32(0x190+s-144), 9)
	case s <= 279:
		w.code(uint32(s-256), 7)
	default:
		w.code(uint32(0xc0+s-280), 8)
	}
}

// token is a literal byte (dist 0) or a match of length 3..258 at distance 1..32768.
type token struct {
	lit          byte
	length, dist int
}

// tokenize splits data into literals and matches. A match is the longest of the first `chain` candidates of a hash chain over 3-byte
// strings (chain 1 is the newest candidate only). With runsOnly the only matches are runs of the previous byte (distance 1), as zlib's
// Z_RLE makes them.
func tokenize(data []byte, chain int, runsOnly bool) []token {
	var toks []token
	const hashBits = 15
	head := make([]int, 1<<hashBits) // position+1 of the newest string with this hash, 0 for none
	prev := make([]int, len(data))   // position+1 of the next older string with the same hash
	hash := func(i int) int {
		return (int(data[i])<<10 ^ int(data[i+1])<<5 ^ int(data[i+2])) & (1<<hashBits - 1)
	}
	insert := func(i int) {
		if !runsOnly && i+2 < len(data) {
			h := hash(i)
			prev[i] = head[h]
			head[h] = i + 1
		}
	}
	for i := 0; i < len(data); {
		bestLen, bestDist := 0, 0
		switch {
		case runsOnly:
			if i > 0 {
				l := 0
				for i+l < len(data) && l < deflateMaxMatch && data[i+l] == data[i-1] {
					l++
				}
				bestLen, bestDist = l, 1
			}
		case i+2 < len(data):
			cand := head[hash(i)]
			for tries := 0; cand != 0 && tries < chain; tries++ {
				j := cand - 1
				if i-j > deflateWindow {
					break
				}
				l := 0
				for i+l < len(data) && l < deflateMaxMatch && data[j+l] == data[i+l] {
					l++
				}
				if l > bestLen {
					bestLen, bestDist = l, i-j
				}
				if bestLen == deflateMaxMatch {
					break
				}
				cand = prev[j]
			}
		}
		if bestLen < deflateMinMatch {
			toks = append(toks, token{lit: data[i]})
			insert(i)
			i++
			continue
		}
		toks = append(toks, token{length: bestLen, dist: bestDist})
		for k := 0; k < bestLen; k++ {
			insert(i + k)
		}
		i += bestLen
	}
	return toks
}

// lengthCode is the index into lengthBase of the code that carries length l.
func lengthCode(l int) int {
	for i := len(lengthBase) - 1; i >= 0; i-- {
		if lengthBase[i] <= l {
			return i
		}
	}
	panic("length below the minimum match")
}

// distCode is the index into distBase of the code that carries distance d.
func distCode(d int) int {
	for i := len(distBase) - 1; i >= 0; i-- {
		if distBase[i] <= d {
			return i
		}
	}
	panic("distance below 1")
}

// writeFixedBlock writes one fixed-Huffman block (BTYPE 01) with toks and the end-of-block code.
func writeFixedBlock(w *bitWriter, toks []token, final bool) {
	if final {
		w.bits(1, 1)
	} else {
		w.bits(0, 1)
	}
	w.bits(1, 2)
	for _, t := range toks {
		if t.dist == 0 {
			w.fixedSymbol(int(t.lit))
			continue
		}
		lc := lengthCode(t.length)
		w.fixedSymbol(257 + lc)
		w.bits(uint32(t.length-lengthBase[lc]), uint(lengthExtra[lc]))
		dc := distCode(t.dist)
		w.code(uint32(dc), 5)
		w.bits(uint32(t.dist-distBase[dc]), uint(distExtra[dc]))
	}
	w.fixedSymbol(256)
}

// encodeFixed makes a raw deflate stream of fixed-Huffman blocks only from toks: a new block every fixedBlockTokens symbols, and one block with
// just the end-of-block code for no tokens at all.
func encodeFixed(toks []token) []byte {
	var w bitWriter
	for start := 0; ; start += fixedBlockTokens {
		end := min(start+fixedBlockTokens, len(toks))
		writeFixedBlock(&w, toks[start:end], end == len(toks))
		if end == len(toks) {
			break
		}
	}
	return w.bytes()
}

// expandTokens is the data toks stand for: a literal is itself, a match copies length bytes from dist bytes back, byte by byte (so a match may
// overlap what it writes).
func expandTokens(toks []token) []byte {
	var out []byte
	for _, t := range toks {
		if t.dist == 0 {
			out = append(out, t.lit)
			continue
		}
		for k := 0; k < t.length; k++ {
			out = append(out, out[len(out)-t.dist])
		}
	}
	return out
}

// fixedEncoder compresses with fixed-Huffman blocks only: matches found as tokenize does with chain and runsOnly.
func fixedEncoder(chain int, runsOnly bool) func([]byte) []byte {
	return func(data []byte) []byte { return encodeFixed(tokenize(data, chain, runsOnly)) }
}
