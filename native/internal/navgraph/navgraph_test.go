package navgraph

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"testing"
)

// smallNav builds a navigation file in the layout the package reads: four nodes (ids 1, 2, 5, then a last record repeating id 2), two roads
// (nodes 0-1 a "b" road, nodes 2-3 a "freeway"), the property strings keyed from "ai_disabled".
func smallNav() []byte {
	le := binary.LittleEndian
	var b bytes.Buffer
	w32 := func(v uint32) { _ = binary.Write(&b, le, v) }
	f32 := func(v float32) { w32(math.Float32bits(v)) }
	keys := "ai_disabled\x00display_name\x00road_type\x00"
	values := "b\x00freeway\x00"
	head := make([]uint32, 37)
	head[0] = magic
	head[22], head[23], head[24], head[25], head[26], head[27], head[28], head[30] = 4, 2, 4, 0, 2, 3, 2, uint32(len(values))
	for _, v := range head {
		w32(v)
	}
	for i, nd := range []struct {
		x, y, z float32
		id      uint32
	}{{100, 5, -200, 1}, {120, 5, -180, 2}, {900, 30, -900, 5}, {950, 31, -950, 2}} {
		f32(nd.x)
		f32(nd.y)
		f32(nd.z)
		for k := 3; k < 9; k++ {
			w32(uint32(i))
		}
		w32(nd.id)
	}
	// one road record (the last road has none): its node-index run ends at 2, its properties at 1
	for _, v := range []uint32{0, 2, 0, 1, 0, 0} {
		w32(v)
	}
	w32(0) // three words to the node-index list
	w32(0)
	w32(0)
	for _, idx := range []uint32{0, 1, 2, 3} {
		w32(idx)
		w32(0)
	}
	// properties, a key and a value of 8 bytes each: road 0 road_type "b", road 1 road_type "freeway"
	for _, kv := range [][2]uint64{{2, 0}, {2, 1}} {
		_ = binary.Write(&b, le, kv[0])
		_ = binary.Write(&b, le, kv[1])
	}
	b.Write(make([]byte, 8*(3+2+1)))
	b.WriteString(keys)
	for b.Len()%8 != 0 {
		b.WriteByte(0)
	}
	b.WriteString(values)
	return b.Bytes()
}

func TestParseReadsNodesIdsAndRoadClasses(t *testing.T) {
	nodes, err := Parse(smallNav())
	if err != nil {
		t.Fatal(err)
	}
	want := []Node{{ID: 1, X: 100, Y: 5, Z: -200, Class: ClassB}, {ID: 2, X: 120, Y: 5, Z: -180, Class: ClassB}, {ID: 5, X: 900, Y: 30, Z: -900, Class: ClassFreeway}}
	if len(nodes) != len(want) {
		t.Fatalf("%d nodes, want %d (the last record repeats an id and is left out): %+v", len(nodes), len(want), nodes)
	}
	for i := range want {
		if nodes[i] != want[i] {
			t.Errorf("node %d = %+v, want %+v", i, nodes[i], want[i])
		}
	}
}

func TestParseRefusesOtherFiles(t *testing.T) {
	if _, err := Parse([]byte("not a navigation file")); err == nil {
		t.Error("a short file parsed")
	}
	d := smallNav()
	d[0] ^= 0xff
	if _, err := Parse(d); err == nil || !strings.Contains(err.Error(), "WVAN") {
		t.Errorf("a file without the magic: %v", err)
	}
	d = smallNav()
	binary.LittleEndian.PutUint32(d[22*4:], 1<<20)
	if _, err := Parse(d); err == nil {
		t.Error("a header counting more nodes than the file holds parsed")
	}
}

func TestNodeTableRoundTrip(t *testing.T) {
	nodes, err := Parse(smallNav())
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteNodes(&b, "small_00", nodes); err != nil {
		t.Fatal(err)
	}
	back, err := ReadNodes(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != len(nodes) {
		t.Fatalf("%d nodes back of %d", len(back), len(nodes))
	}
	for i := range nodes {
		if back[i] != nodes[i] {
			t.Errorf("node %d back as %+v, wrote %+v", i, back[i], nodes[i])
		}
	}
	if _, err := ReadNodes(strings.NewReader("1 2 3\n")); err == nil {
		t.Error("a line of three fields read")
	}
	if !Paved(ClassFreeway) || !Paved(ClassA) || !Paved(ClassB) || Paved(ClassDirt) || Paved(ClassOther) || Paved(ClassNone) {
		t.Error("paved classes are freeway, A and B only")
	}
}
