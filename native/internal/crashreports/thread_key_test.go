package crashreports

import "testing"

// The same crash in a DLL that is not in the module list, at two starts (prod #615 and #620, 2026-12-03..05: Azimuth's pipelines thread ending in the
// C++ runtime's abort, the DLL placed 64 KB-aligned at a different base each time): one key, from the thread's name and the address's low 16 bits.
func TestSignatureGroupsBareAddressByThread(t *testing.T) {
	const tail = ": the C++ runtime's abort, where terminate ends (an exception nothing caught); called from 0x7ffaffe75261"
	a := FailureLine("9213437 tid=7412 CRASHED exception 0xc0000409 at 0x7ffaffe92139 on thread 7412 (Azimuth pipelines)" + tail + "\n")
	b := FailureLine("4928828 tid=5008 CRASHED exception 0xc0000409 at 0x7ffb1b122139 on thread 5008 (Azimuth pipelines)" + tail + "\n")
	ka, ta := Signature(a)
	kb, tb := Signature(b)
	if ka != "0xc0000409@azimuth pipelines+0x2139" || ka != kb || ta != tb || ta != "Crash 0xc0000409 at 0x...2139 on thread Azimuth pipelines" {
		t.Fatalf("keys %q %q, titles %q %q", ka, kb, ta, tb)
	}
	// another offset in the same thread is another crash
	if k, _ := Signature("CRASHED exception 0xc0000409 at 0x7ffb1b12213a on thread 5008 (Azimuth pipelines)"); k == ka {
		t.Errorf("key %q", k)
	}
	// a module address keeps its own key, whatever the thread
	if k, _ := Signature("CRASHED exception 0xc0000005 at game+0x10f053a writing 0xc on thread 8100 (Azimuth pipelines)"); k != "0xc0000005@game+0x10f053a" {
		t.Errorf("module key %q", k)
	}
	// a bare address without a thread name keeps the address (the Python vectors' key), and the modified-module list is not a name
	if k, _ := Signature("CRASHED exception 0xc0000005 at 0x7ff612345678 (modified: yes)"); k != "0xc0000005@0x7ff612345678" {
		t.Errorf("bare key %q", k)
	}
	if k, _ := Signature("CRASHED exception 0xc0000005 at 0x7ff612345678 on thread 12 (modified: DWrite.dll; FH2MP.dll)"); k != "0xc0000005@0x7ff612345678" {
		t.Errorf("modified list taken for a name: %q", k)
	}
}
