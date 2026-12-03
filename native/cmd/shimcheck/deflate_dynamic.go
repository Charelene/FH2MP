package main

// A hand-made dynamic-Huffman block (RFC 1951 3.2.7), for the limits of its header, which compress/flate never writes anything near: a block that
// declares between 257 and 288 literal/length code lengths and between 1 and 32 distance code lengths, with the one byte 'a' in it. A decoder
// has to take 257/1 and 286/30, the smallest and the largest the format allows, and refuse 287 or 288 literal/length codes and 31 or 32 distance
// codes (compress/flate refuses them too, and checkInflate asks it).

// codeLengthOrder is the order in which the code lengths of the code-length alphabet are sent (RFC 1951 3.2.7); the stream made below sends the first
// 18 of them, which reach the symbols 0 and 1 (positions 3 and 17), the only two it uses.
var codeLengthOrder = [19]int{16, 17, 18, 0, 8, 7, 9, 6, 10, 5, 11, 4, 12, 3, 13, 2, 14, 1, 15}

// dynamicStream is one final dynamic block that holds 'a' and the end-of-block code, and says it has nlen literal/length and ndist distance code
// lengths: the literal 'a' (97) and the end of block (256) have 1-bit codes (0 and 1), every other length is 0, and so is every distance length.
func dynamicStream(nlen, ndist int) []byte {
	var w bitWriter
	w.bits(1, 1) // BFINAL
	w.bits(2, 2) // BTYPE 10
	w.bits(uint32(nlen-257), 5)
	w.bits(uint32(ndist-1), 5)
	w.bits(18-4, 4) // 18 code lengths of the code-length alphabet follow
	for i := 0; i < 18; i++ {
		if s := codeLengthOrder[i]; s == 0 || s == 1 { // the code-length alphabet has two symbols, 0 and 1, of 1 bit each: codes 0 and 1
			w.bits(1, 3)
		} else {
			w.bits(0, 3)
		}
	}
	for s := 0; s < nlen; s++ {
		if s == 97 || s == 256 {
			w.code(1, 1) // length 1
		} else {
			w.code(0, 1) // length 0
		}
	}
	for range ndist {
		w.code(0, 1)
	}
	w.code(0, 1) // 'a'
	w.code(1, 1) // end of block
	return w.bytes()
}
