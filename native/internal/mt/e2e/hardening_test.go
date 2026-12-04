package e2e

import (
	"strings"
	"testing"
)

func TestOversizeSendRollsBackSeq(t *testing.T) {
	a, b, _ := pair(t)
	// Exceed MaxData (16384): Send must fail without incrementing a.seq.Sent.
	if _, err := a.Send(strings.Repeat("x", MaxData)); err == nil {
		t.Fatal("expected oversize Send to fail")
	}
	if a.seq.Sent != 0 {
		t.Fatalf("a.seq.Sent = %d after failed Send, want 0", a.seq.Sent)
	}
	// A subsequent normal message must still deliver cleanly with no sequence gap.
	out, err := a.Send("still in sync")
	if err != nil {
		t.Fatalf("subsequent Send failed: %v", err)
	}
	got := deliver(t, a, b, out)
	if len(got) != 1 || got[0] != "still in sync" {
		t.Fatalf("got %v, want [still in sync]", got)
	}
}

func TestRepeatCiphertextDoesNotEvictPrevOrIncrementUses(t *testing.T) {
	a, b, _ := pair(t)
	out, err := a.Send("hello")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := b.Receive(out[0].Data); err != nil {
		t.Fatal(err)
	}
	usesAfterFirst := b.cur.uses
	for i := 0; i < 200; i++ {
		if _, _, err := b.Receive(out[0].Data); err != nil {
			t.Fatalf("repeat %d failed: %v", i, err)
		}
	}
	if b.cur.uses != usesAfterFirst {
		t.Fatalf("repeated ciphertext incremented cur.uses from %d to %d", usesAfterFirst, b.cur.uses)
	}
}

func TestReceiveEnvelopeChecksRandomIDAndFranking(t *testing.T) {
	a, b, _ := pair(t)
	out, err := a.Send("authentic")
	if err != nil {
		t.Fatal(err)
	}
	m := out[0]
	// Mismatched outer random_id must be refused.
	if _, _, err := b.ReceiveEnvelope(m.RandomID^1, m.Commitment, m.Data); err == nil {
		t.Fatal("mismatched outer random_id was accepted")
	}
	// Tampered commitment must be refused.
	bad := append([]byte(nil), m.Commitment...)
	bad[0] ^= 0xff
	if _, _, err := b.ReceiveEnvelope(m.RandomID, bad, m.Data); err == nil {
		t.Fatal("tampered franking commitment was accepted")
	}
	// Valid envelope succeeds.
	evs, _, err := b.ReceiveEnvelope(m.RandomID, m.Commitment, m.Data)
	if err != nil || len(evs) != 1 || evs[0].Text != "authentic" {
		t.Fatalf("valid ReceiveEnvelope failed: evs=%+v err=%v", evs, err)
	}
}
