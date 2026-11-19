// fh2mp-navexport writes the game server's road node table (FH2MP_ROADNODES, data/roadnodes.txt) from the game's own navigation file, so
// the Eliminator can send head-to-heads to real road nodes and the game draws the route there. Run it on your own game files:
//
//	fh2mp-navexport -nav <game>\Mount\media\tracks\anthem\Ribbon_00\anthem_00.nav -o data\roadnodes.txt
//
// The file layout follows FH2_DynMap by suderek22 (see internal/navgraph). The game file is read, never copied.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fh2mp/internal/navgraph"
)

func main() {
	nav := flag.String("nav", "", "the game's .nav file (media/tracks/anthem/Ribbon_00/anthem_00.nav)")
	out := flag.String("o", "", "the road node table to write (data/roadnodes.txt); empty: only print the counts")
	flag.Parse()
	if *nav == "" {
		fmt.Fprintln(os.Stderr, "usage: fh2mp-navexport -nav <track>_00.nav [-o roadnodes.txt]")
		os.Exit(2)
	}
	d, err := os.ReadFile(*nav)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	nodes, err := navgraph.Parse(d)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", *nav, err)
		os.Exit(1)
	}
	classes := map[byte]int{}
	for _, nd := range nodes {
		classes[nd.Class]++
	}
	fmt.Printf("%s: %d nodes, ids %d..%d; by class f %d a %d b %d d %d n %d none %d\n", filepath.Base(*nav), len(nodes), nodes[0].ID, nodes[len(nodes)-1].ID,
		classes['f'], classes['a'], classes['b'], classes['d'], classes['n'], classes['-'])
	if *out == "" {
		return
	}
	f, err := os.Create(*out)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	track := strings.TrimSuffix(filepath.Base(*nav), filepath.Ext(*nav))
	if err := navgraph.WriteNodes(f, track, nodes); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := f.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
