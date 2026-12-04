package xls

import (
	"encoding/binary"
	"testing"
)

func TestArrayDecodeBoundsAndProgress(t *testing.T) {
	// 1. Missing element schema must return an error, not panic on nil deref.
	s := &Schema{
		fields: map[int64]*Field{
			1: {VA: 1, Type: 0xE, Name: "arr", Elem: 999, Size: 16},
		},
		structs: map[int64][2]int64{},
		names:   map[string][]int64{},
	}
	buf := make([]byte, 8)
	binary.BigEndian.PutUint32(buf, 1)
	if _, err := s.readValue(&reader{d: buf}, s.fields[1]); err == nil {
		t.Fatal("expected error for missing element schema")
	}

	// 2. Zero-byte element (empty struct) with huge count must fail immediately instead of spinning.
	s2 := &Schema{
		fields: map[int64]*Field{
			1: {VA: 1, Type: 0xE, Name: "arr", Elem: 2},
			2: {VA: 2, Type: 0xC, Name: "empty", Nested: 100},
		},
		structs: map[int64][2]int64{100: {0, 0}},
		names:   map[string][]int64{},
	}
	binary.BigEndian.PutUint32(buf, 0xFFFFFFFF)
	if _, err := s2.readValue(&reader{d: buf}, s2.fields[1]); err == nil {
		t.Fatal("expected error for huge array count")
	}
	binary.BigEndian.PutUint32(buf, 2)
	if _, err := s2.readValue(&reader{d: buf}, s2.fields[1]); err == nil {
		t.Fatal("expected error for zero-byte element making no progress")
	}
}
