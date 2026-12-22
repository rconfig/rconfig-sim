package pick

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"slices"
	"testing"
)

func hostnames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("rtr-%05d", i)
	}
	return out
}

// oldVolatileRank is the ranking the volatile package used before it moved here.
// Rank with the "volatile" domain must give the same keys, so existing fleets keep
// their volatile devices.
func oldVolatileRank(hostname string, seed int64) uint64 {
	h := fnv.New64a()
	var seedBytes [8]byte
	binary.LittleEndian.PutUint64(seedBytes[:], uint64(seed))
	_, _ = h.Write(seedBytes[:])
	_, _ = h.Write([]byte("volatile\x00"))
	_, _ = h.Write([]byte(hostname))
	return Mix64(h.Sum64())
}

func TestVolatileDomainKeepsTheOldRanking(t *testing.T) {
	for _, h := range hostnames(2000) {
		for _, seed := range []int64{0, 42, -7} {
			if got, want := Rank(h, seed, "volatile"), oldVolatileRank(h, seed); got != want {
				t.Fatalf("Rank(%s, %d) = %x, want %x", h, seed, got, want)
			}
		}
	}
}

func TestLowestIsDeterministicAndOrderFree(t *testing.T) {
	all := hostnames(5000)
	a, err := Lowest(all, 42, 100, "push")
	if err != nil {
		t.Fatal(err)
	}
	rev := slices.Clone(all)
	slices.Reverse(rev)
	b, _ := Lowest(rev, 42, 100, "push")
	if !slices.Equal(a, b) {
		t.Fatal("order of the input changed the choice")
	}
	if len(a) != 100 {
		t.Fatalf("got %d, want 100", len(a))
	}
}

func TestDomainsChooseIndependently(t *testing.T) {
	all := hostnames(5000)
	p, _ := Lowest(all, 42, 100, "push")
	v, _ := Lowest(all, 42, 100, "volatile")
	shared := 0
	for _, h := range p {
		if slices.Contains(v, h) {
			shared++
		}
	}
	// Independent picks of 100 from 5000 share about 2 on average.
	if shared > 15 {
		t.Fatalf("push and volatile share %d of 100 devices", shared)
	}
}

func TestLowestFailsWhenTooFew(t *testing.T) {
	if _, err := Lowest(hostnames(3), 1, 4, "push"); err == nil {
		t.Fatal("want an error")
	}
}
