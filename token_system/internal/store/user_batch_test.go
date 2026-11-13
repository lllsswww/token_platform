package store

import "testing"

func TestChunkIDs(t *testing.T) {
	if got := chunkIDs(nil); len(got) != 0 {
		t.Fatalf("nil: %v", got)
	}
	for _, n := range []int{1, batchChunk - 1, batchChunk, batchChunk + 1, 3*batchChunk + 7} {
		ids := make([]int64, n)
		for i := range ids {
			ids[i] = int64(i + 1)
		}
		var flat []int64
		for _, c := range chunkIDs(ids) {
			if len(c) == 0 || len(c) > batchChunk {
				t.Fatalf("n=%d: chunk of %d", n, len(c))
			}
			flat = append(flat, c...)
		}
		if len(flat) != n {
			t.Fatalf("n=%d: chunks hold %d ids", n, len(flat))
		}
		for i, id := range flat {
			if id != int64(i+1) {
				t.Fatalf("n=%d: order broken at %d", n, i)
			}
		}
	}
}

func TestInPlaceholders(t *testing.T) {
	if got := inPlaceholders(3); got != "?,?,?" {
		t.Fatalf("got %q", got)
	}
	if got := inPlaceholders(1); got != "?" {
		t.Fatalf("got %q", got)
	}
}
