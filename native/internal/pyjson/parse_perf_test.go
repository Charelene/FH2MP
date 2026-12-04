package pyjson

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseLargeObjectLinear(t *testing.T) {
	const n = 25000
	var b strings.Builder
	b.WriteByte('{')
	for i := 0; i < n; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"k%d":%d`, i, i)
	}
	b.WriteString(`,"k0":999999}`)

	start := time.Now()
	v, err := Parse(b.String())
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	o, ok := v.(Obj)
	if !ok || len(o) != n {
		t.Fatalf("got %T len %d, want Obj len %d", v, len(o), n)
	}
	if o[0].K != "k0" || o[0].V != int64(999999) {
		t.Fatalf("duplicate key override failed: first pair %+v", o[0])
	}
	if o[n-1].K != fmt.Sprintf("k%d", n-1) || o[n-1].V != int64(n-1) {
		t.Fatalf("last pair %+v", o[n-1])
	}
	if elapsed > 5*time.Second {
		t.Fatalf("Parse took %v for %d keys (expected linear time)", elapsed, n)
	}
}
