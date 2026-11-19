// Package navgraph reads the game's road network: the navigation file the game loads for a track
// (game:\media\tracks\<track>\Ribbon_00\<track>_00.nav, NavigationWorld_LoadNavFile at 0x5e4460 in build 1.0.0.64), and the table of its
// road nodes that the game server keeps (RoadNodes, written by cmd/fh2mp-navexport from the player's own game files; the game file itself is
// never shipped).
//
// The file layout follows the road exporter of FH2_DynMap by suderek22 (https://github.com/suderek22/FH2_DynMap, tools/export_roads.py): a
// 148-byte header of 37 little-endian words whose words 22..28 count the nodes, roads, node-index list, links, property tokens, property keys
// and property values (word 30: the value strings' bytes); 40-byte nodes from offset 148; then six-word road records (word 1: where the
// road's run in the node-index list ends, word 3: where its properties end), the node-index list (8 bytes an entry), 16-byte links, the
// road properties and the key and value strings. Ours on top of that (build 1.0.0.64):
//   - a property is a key and a value of 8 bytes each, and word 3 counts properties: read as one entry each, the runs do not line up with
//     the roads (anthem_00.nav: 527 of 703 roads then have no road_type; as pairs, 6528 of 22138 nodes are on no named class) [confirmed];
//   - x, y, z at node+0, +4, +8 [confirmed: the exported roads lie on the game's map, FH2_DynMap and our live map];
//   - word 9 (node+0x24) is the node's id [inferred: in anthem_00.nav it rises strictly from 1 to 23923 with gaps over all nodes but the
//     file's last record, which repeats id 218 and is left out here; the loader that copies it was not traced]. A sorted id is what the
//     game searches by. The id is what the game's group route carries: the map's group waypoint sends the
//     nearest node's id (FUN_140a52200 reads node+0x10 of FUN_140a4e2c0's result into SetGroupSatNavEvent) and every game plans its group
//     route to the node with SessionHostSynced.GroupSatNavNode as its id (lookup EntityModel::FastTravelModule::helper_1917bb0 searches
//     the 0x28-byte node array by node+0x10) [confirmed in code]; the run-time node keeps its position at node+0x14 (FUN_141916f10)
//     [confirmed].
package navgraph

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
)

// Road classes, from a road's road_type (or profile_name, or display_name) property, as FH2_DynMap names them.
const (
	ClassFreeway = 'f'
	ClassA       = 'a'
	ClassB       = 'b'
	ClassDirt    = 'd'
	ClassOther   = 'n' // a road with none of the names above (car parks, tracks off the road net)
	ClassNone    = '-' // a node that no road runs through
)

// Paved reports whether a class is a sealed road: a destination for a car of any class.
func Paved(class byte) bool { return class == ClassFreeway || class == ClassA || class == ClassB }

// Node is one road node: its id (the group route's node id), its position in world metres (x east, y up, z north) and the best class of the
// roads that run through it.
type Node struct {
	ID      int32
	X, Y, Z float32
	Class   byte
}

const (
	magic      = 0x4e415657 // "WVAN" read as a little-endian word
	headerSize = 148
	nodeSize   = 40
)

// rank orders road classes for a node that several roads share: the bigger road wins.
func rank(c byte) int { return strings.IndexByte("-ndbaf", c) }

func classOf(name string) byte {
	switch strings.SplitN(name, "_", 2)[0] {
	case "freeway":
		return ClassFreeway
	case "a":
		return ClassA
	case "b":
		return ClassB
	case "dirt":
		return ClassDirt
	}
	return 0
}

// Parse reads a .nav file into its nodes, each with the best class of the roads through it.
func Parse(d []byte) ([]Node, error) {
	if len(d) < headerSize {
		return nil, fmt.Errorf("navigation file of %d bytes is shorter than its %d-byte header", len(d), headerSize)
	}
	word := func(i int) uint32 { return binary.LittleEndian.Uint32(d[4*i:]) }
	if word(0) != magic {
		return nil, fmt.Errorf("navigation file starts with %#08x, not the WVAN magic %#08x", word(0), magic)
	}
	n, roads, indexCount, links, tokens, keys, values, valueBytes := int(word(22)), int(word(23)), int(word(24)), int(word(25)), int(word(26)), int(word(27)), int(word(28)), int(word(30))
	if n <= 0 || roads <= 0 || headerSize+n*nodeSize > len(d) {
		return nil, fmt.Errorf("navigation file header counts %d nodes and %d roads, which do not fit its %d bytes", n, roads, len(d))
	}
	nodes := make([]Node, n)
	for i := range nodes {
		r := d[headerSize+i*nodeSize:]
		f := func(k int) float32 { return math.Float32frombits(binary.LittleEndian.Uint32(r[4*k:])) }
		nodes[i] = Node{ID: int32(binary.LittleEndian.Uint32(r[36:])), X: f(0), Y: f(1), Z: f(2), Class: ClassNone}
	}

	// the words after the nodes: road records, then the node-index list (every other word), links, tokens, strings
	base := headerSize + n*nodeSize
	u32 := func(w int) (int, bool) {
		at := base + 4*w
		if w < 0 || at+4 > len(d) {
			return 0, false
		}
		return int(binary.LittleEndian.Uint32(d[at:])), true
	}
	recordWords := (roads - 1) * 6
	listWord := recordWords + 3
	if base+4*(listWord+2*indexCount) > len(d) {
		return nodes, fmt.Errorf("navigation file's node-index list (%d entries after %d road records) runs past its %d bytes", indexCount, roads-1, len(d))
	}
	list := make([]int, indexCount)
	for i := range list {
		list[i], _ = u32(listWord + 2*i)
	}
	tokenStart := base + 4*listWord + 8*indexCount + 16*links
	if tokenStart+8 <= len(d) && binary.LittleEndian.Uint32(d[tokenStart+4:]) == 0x3f3f3f3f {
		tokenStart += 8
	}
	// each property is a key and a value, 8 bytes each (FH2_DynMap reads the first half as one token array of alternating keys and values; the
	// road records count properties, so they line up only when read as pairs)
	if tokenStart+16*tokens > len(d) {
		return nodes, fmt.Errorf("navigation file's %d road properties at byte %d run past its %d bytes", tokens, tokenStart, len(d))
	}
	tok := make([]int, 2*tokens)
	for i := range tok {
		tok[i] = int(binary.LittleEndian.Uint32(d[tokenStart+8*i:]))
	}

	// the property strings: keys from the "ai_disabled" key on (FH2_DynMap's anchor), values from the next 8-byte boundary
	keyIDs := map[string]int{}
	var valueNames []string
	stringStart := tokenStart + 16*tokens + 8*(keys+values+1)
	lo, hi := max(stringStart-16, 0), min(stringStart+32, len(d))
	if lo < hi {
		if at := bytes.Index(d[lo:hi], []byte("ai_disabled\x00")); at >= 0 {
			stringStart = lo + at
			parts := bytes.SplitN(d[stringStart:], []byte{0}, keys+1)
			used := 0
			for i := 0; i < keys && i < len(parts); i++ {
				keyIDs[string(parts[i])] = i
				used += len(parts[i]) + 1
			}
			valueStart := (stringStart + used + 7) / 8 * 8
			if valueStart+8 <= len(d) && bytes.Equal(d[valueStart:valueStart+8], []byte("????????")) {
				valueStart += 8 // the 0x3f3f3f3f padding the file also has before its properties
			}
			if valueStart+valueBytes <= len(d) {
				for i, v := range bytes.SplitN(d[valueStart:valueStart+valueBytes], []byte{0}, values+1) {
					if i < values {
						valueNames = append(valueNames, string(v))
					}
				}
			}
		}
	}
	prop := func(ts []int, key string) string {
		id, ok := keyIDs[key]
		if !ok {
			return ""
		}
		for i := 0; i+1 < len(ts); i += 2 {
			if ts[i] == id && ts[i+1] < len(valueNames) {
				return valueNames[ts[i+1]]
			}
		}
		return ""
	}

	listStart, tokStart := 0, 0
	for k := 0; k < roads; k++ {
		listEnd, tokEnd := len(list), len(tok)
		if k < roads-1 {
			listEnd, _ = u32(6*k + 1)
			tokEnd, _ = u32(6*k + 3)
			tokEnd *= 2
		}
		if listEnd < listStart || listEnd > len(list) || tokEnd < tokStart || tokEnd > len(tok) {
			return nodes, fmt.Errorf("road %d of %d runs over node-index entries %d..%d of %d or tokens %d..%d of %d", k, roads, listStart, listEnd, len(list), tokStart, tokEnd, len(tok))
		}
		ts := tok[tokStart:tokEnd]
		c := classOf(prop(ts, "road_type"))
		if c == 0 {
			c = classOf(prop(ts, "profile_name"))
		}
		if c == 0 {
			name := prop(ts, "display_name")
			switch {
			case strings.Contains(name, "dirt"):
				c = ClassDirt
			case strings.Contains(name, "freeway"):
				c = ClassFreeway
			default:
				c = ClassOther
			}
		}
		for _, i := range list[listStart:listEnd] {
			if i < n && rank(c) > rank(nodes[i].Class) {
				nodes[i].Class = c
			}
		}
		listStart, tokStart = listEnd, tokEnd
	}
	// ids rise through the file; a record whose id does not (anthem_00.nav's last one) is no node to send a route to
	out := nodes[:0]
	for _, nd := range nodes {
		if len(out) == 0 || nd.ID > out[len(out)-1].ID {
			out = append(out, nd)
		}
	}
	return out, nil
}

// WriteNodes writes the node table the game server reads: one "id x y z class" line a node, positions to the centimetre.
func WriteNodes(w io.Writer, track string, nodes []Node) error {
	bw := bufio.NewWriter(w)
	fmt.Fprintf(bw, "# road nodes of %s: id x y z class (f freeway, a, b, d dirt, n other road, - on no road); made by fh2mp-navexport from the game's own files\n", track)
	for _, nd := range nodes {
		fmt.Fprintf(bw, "%d %.2f %.2f %.2f %c\n", nd.ID, nd.X, nd.Y, nd.Z, nd.Class)
	}
	return bw.Flush()
}

// ReadNodes reads what WriteNodes wrote.
func ReadNodes(r io.Reader) ([]Node, error) {
	var out []Node
	sc := bufio.NewScanner(r)
	line := 0
	for sc.Scan() {
		line++
		t := strings.TrimSpace(sc.Text())
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Fields(t)
		if len(f) != 5 || len(f[4]) != 1 {
			return out, fmt.Errorf("road node line %d has %d fields, expected id x y z class: %q", line, len(f), t)
		}
		id, err := strconv.ParseInt(f[0], 10, 32)
		if err != nil {
			return out, fmt.Errorf("road node line %d: id %q: %v", line, f[0], err)
		}
		var xyz [3]float32
		for i := 0; i < 3; i++ {
			v, err := strconv.ParseFloat(f[1+i], 32)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				return out, fmt.Errorf("road node line %d: coordinate %q is not a finite number", line, f[1+i])
			}
			xyz[i] = float32(v)
		}
		out = append(out, Node{ID: int32(id), X: xyz[0], Y: xyz[1], Z: xyz[2], Class: f[4][0]})
	}
	return out, sc.Err()
}
