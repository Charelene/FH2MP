package game

import (
	"fmt"
	"os"
	"sync"

	"fh2mp/internal/bits"
	"fh2mp/internal/navgraph"
	"fh2mp/internal/netv2"
)

// The road node table the Eliminator sends races to: data/roadnodes.txt (FH2MP_ROADNODES), written by cmd/fh2mp-navexport from the
// game's own navigation file. Read once per path; only the paved nodes are kept.
var roadNodeCache struct {
	sync.Mutex
	path   string
	nodes  []navgraph.Node
	failed string // the path whose failure was logged: a table added later is read by the next match's world, without a second line
}

func roadNodesPath() string { return envStr("FH2MP_ROADNODES", DataDir+"/roadnodes.txt") }

// roadNodes is the paved road nodes, nil when the table cannot be read (logged once per path).
func (h *Hub) roadNodes() []navgraph.Node {
	path := roadNodesPath()
	roadNodeCache.Lock()
	defer roadNodeCache.Unlock()
	if roadNodeCache.path == path && roadNodeCache.nodes != nil {
		return roadNodeCache.nodes
	}
	roadNodeCache.path, roadNodeCache.nodes = path, nil
	f, err := os.Open(path)
	if err != nil {
		if roadNodeCache.failed == path {
			return nil
		}
		roadNodeCache.failed = path
		elimLog.Warn(fmt.Sprintf("road node table %s cannot be read (%v): Eliminator head-to-heads and final races get no destination; make it with fh2mp-navexport", path, err))
		return nil
	}
	defer f.Close()
	all, err := navgraph.ReadNodes(f)
	if err != nil {
		if roadNodeCache.failed == path {
			return nil
		}
		roadNodeCache.failed = path
		elimLog.Warn(fmt.Sprintf("road node table %s is not usable (%v): Eliminator head-to-heads and final races get no destination", path, err))
		return nil
	}
	for _, n := range all {
		if navgraph.Paved(n.Class) {
			roadNodeCache.nodes = append(roadNodeCache.nodes, n)
		}
	}
	elimLog.Info(fmt.Sprintf("road node table %s: %d nodes, %d of them on paved roads, for Eliminator destinations and car drops", path, len(all), len(roadNodeCache.nodes)))
	return roadNodeCache.nodes
}

// sendSessionHostVarsTo sends one SessionHost update of (var id, width, value) triples to these connected peers only; returns how many got
// it. The Eliminator uses it for the group route of a race's racers (World.elimFlush).
func (w *World) sendSessionHostVarsTo(peers []*Peer, values []shVar) int {
	sent := 0
	for _, q := range peers {
		if !q.Connected {
			continue
		}
		w.Send(q, false, netv2.SessionHostUpdate(uint64(q.HostSeq), func(b *bits.Writer) {
			for _, v := range values {
				b.Bits(uint64(v.ID), netv2.SessionHostVarBits)
				b.Bits(v.Value, v.Width)
			}
		}))
		q.HostSeq = (q.HostSeq + 1) % 0xFF
		sent++
	}
	return sent
}
