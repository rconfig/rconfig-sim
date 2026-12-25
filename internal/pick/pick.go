// Package pick chooses a fixed set of devices by hostname. Hostnames are ranked by a
// hash of a seed, a domain string and the hostname, and the lowest n are taken, so the
// choice depends only on the seed, the domain and the set of hostnames, never on their
// order. Different domains give independent choices from the same seed.
package pick

import (
	"encoding/binary"
	"fmt"
	"hash/fnv"
	"sort"
)

// Lowest returns the n hostnames that rank lowest under seed and domain, in rank
// order. It fails when there are fewer than n hostnames.
func Lowest(hosts []string, seed int64, n int, domain string) ([]string, error) {
	if n > len(hosts) {
		return nil, fmt.Errorf("want %d devices, only %d to choose from", n, len(hosts))
	}
	type ranked struct {
		key  uint64
		host string
	}
	all := make([]ranked, len(hosts))
	for i, h := range hosts {
		all[i] = ranked{Rank(h, seed, domain), h}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].key != all[j].key {
			return all[i].key < all[j].key
		}
		return all[i].host < all[j].host
	})
	out := make([]string, n)
	for i := range out {
		out[i] = all[i].host
	}
	return out, nil
}

// Rank hashes seed, domain and hostname with FNV-1a and the SplitMix64 finaliser.
func Rank(hostname string, seed int64, domain string) uint64 {
	h := fnv.New64a()
	var seedBytes [8]byte
	binary.LittleEndian.PutUint64(seedBytes[:], uint64(seed))
	_, _ = h.Write(seedBytes[:])
	_, _ = h.Write([]byte(domain + "\x00"))
	_, _ = h.Write([]byte(hostname))
	return Mix64(h.Sum64())
}

// Mix64 is the SplitMix64 finaliser. FNV-1a alone barely moves its top bits between
// hostnames that differ only in their last characters; mixing spreads every input bit.
func Mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}
