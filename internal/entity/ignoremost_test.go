package entity

import (
	"fmt"
	"testing"
)

// An ignore list holds ignoreMost names; one more is refused in words, and a
// place given up is free again.
func TestAnIgnoreListFills(t *testing.T) {
	r := newRaidRig(t, 2, 30)
	for i := range ignoreMost {
		r.w.IgnoreAdd(r.sess[0], fmt.Sprintf("Name%d", i))
	}
	if n, _ := r.w.IgnoreList(r.sess[0]); len(n) != ignoreMost {
		t.Fatalf("%d names, want %d", len(n), ignoreMost)
	}
	r.drainAll()
	r.w.IgnoreAdd(r.sess[0], "Onemore")
	if got := r.heard(0); !hasLine(got, ignoreFullLine) {
		t.Errorf("heard %q", got)
	}
	names, ids := r.w.IgnoreList(r.sess[0])
	if len(names) != ignoreMost {
		t.Errorf("%d names past the most", len(names))
	}
	r.w.IgnoreRemove(r.sess[0], ids[0])
	r.w.IgnoreAdd(r.sess[0], "Onemore")
	if n, _ := r.w.IgnoreList(r.sess[0]); len(n) != ignoreMost || n[len(n)-1] != "Onemore" {
		t.Errorf("not added after a removal: %d", len(n))
	}
}
