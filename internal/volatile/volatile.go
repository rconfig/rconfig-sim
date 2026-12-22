// Package volatile adds one changing line to the running config of a fixed set
// of devices, so every read of those devices returns a config that differs from
// the previous read. The configs on disk never change: the line is spliced in
// at serve time.
package volatile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/fnv"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/rcfg-sim/rcfg-sim/internal/configs"
)

// valueBase and valueSpan set the numbers the line carries:
// valueBase + (read counter mod valueSpan).
const (
	valueBase = 17179869
	valueSpan = 1_000_000
)

// Eligible reports whether a device with this manifest template can carry a
// volatile line. Only Cisco IOS configs are supported; an empty template is
// served as Cisco IOS, so it counts too.
func Eligible(template string) bool { return template == "" || template == "cisco_ios" }

// Spec is the --volatile-* flags.
type Spec struct {
	Line  string // fmt format with exactly one %d, e.g. "ntp clock-period %d"; empty = off
	Count int    // how many devices, across the whole manifest
	Seed  int64  // decides which devices; same seed, same devices
}

// Enabled reports whether the feature is on.
func (s Spec) Enabled() bool { return s.Line != "" }

// Validate checks the flags of an enabled Spec.
func (s Spec) Validate() error {
	if strings.Count(s.Line, "%") != 1 || strings.Count(s.Line, "%d") != 1 {
		return fmt.Errorf("--volatile-line %q: must hold exactly one %%d and no other %%", s.Line)
	}
	if strings.ContainsAny(s.Line, "\r\n") {
		return errors.New("--volatile-line: must be a single line")
	}
	if s.Count <= 0 {
		return errors.New("--volatile-count: must be more than 0 when --volatile-line is set")
	}
	return nil
}

// Pick returns the n hostnames chosen from eligible, the devices that can carry
// the line. Hostnames are ranked by a hash of seed and hostname and the lowest n
// are taken, so the choice depends only on the seed and the set of eligible
// hostnames, never on their order or on how the fleet is split across listeners.
// It fails when fewer than n devices are eligible.
func Pick(eligible []string, seed int64, n int) ([]string, error) {
	if n > len(eligible) {
		return nil, fmt.Errorf("--volatile-count %d: only %d devices in the manifest can carry the line (Cisco IOS)", n, len(eligible))
	}
	type ranked struct {
		key  uint64
		host string
	}
	all := make([]ranked, len(eligible))
	for i, h := range eligible {
		all[i] = ranked{rank(h, seed), h}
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

// rank hashes seed and hostname with FNV-1a and the SplitMix64 finaliser. The
// "volatile" domain keeps these picks independent of device profile picks made
// with the same seed.
func rank(hostname string, seed int64) uint64 {
	h := fnv.New64a()
	var seedBytes [8]byte
	binary.LittleEndian.PutUint64(seedBytes[:], uint64(seed))
	_, _ = h.Write(seedBytes[:])
	_, _ = h.Write([]byte("volatile\x00"))
	_, _ = h.Write([]byte(hostname))
	return mix64(h.Sum64())
}

func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
}

// Device is one device's config with the place for the line worked out once.
type Device struct {
	prefix, suffix []byte // views into the device's config; never written
	format         string // the line format plus the config's line ending
	seq            atomic.Uint64
}

// New finds where the line goes in data: after the last "ntp server" line,
// otherwise before the final "end" line, otherwise at the end. start is where
// the read counter begins, so a restarted process does not repeat old values.
func New(data []byte, line string, start uint64) *Device {
	eol := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		eol = "\r\n"
	}
	at := insertAt(data)
	d := &Device{prefix: data[:at], suffix: data[at:], format: line + eol}
	if at == len(data) && at > 0 && data[at-1] != '\n' {
		d.format = eol + d.format
	}
	d.seq.Store(start)
	return d
}

func insertAt(data []byte) int {
	afterNTP, beforeEnd := -1, -1
	for off := 0; off < len(data); {
		next := bytes.IndexByte(data[off:], '\n')
		end := len(data)
		if next >= 0 {
			end = off + next + 1
		}
		text := strings.TrimRight(string(data[off:end]), "\r\n")
		if strings.HasPrefix(text, "ntp server ") {
			afterNTP = end
		} else if text == "end" {
			beforeEnd = off
		}
		off = end
	}
	switch {
	case afterNTP >= 0:
		return afterNTP
	case beforeEnd >= 0:
		return beforeEnd
	default:
		return len(data)
	}
}

// Render returns the config with the line in place, carrying a value no earlier
// read of this device returned.
func (d *Device) Render() []byte {
	v := valueBase + d.seq.Add(1)%valueSpan
	line := strings.Replace(d.format, "%d", strconv.FormatUint(v, 10), 1)
	out := make([]byte, 0, len(d.prefix)+len(line)+len(d.suffix))
	out = append(out, d.prefix...)
	out = append(out, line...)
	return append(out, d.suffix...)
}

// StartOffset derives a read-counter start from the clock, so values differ
// across restarts.
func StartOffset() uint64 { return uint64(time.Now().UnixMicro()) % valueSpan }

// Build gives each of this listener's chosen devices its Device, keyed by port.
// chosen is the result of Pick over the whole manifest.
func Build(devs []*configs.Device, chosen []string, line string, start uint64) map[int]*Device {
	want := make(map[string]bool, len(chosen))
	for _, h := range chosen {
		want[h] = true
	}
	out := map[int]*Device{}
	for _, dev := range devs {
		if want[dev.Hostname] && Eligible(dev.Driver) {
			out[dev.Port] = New(dev.Data, line, start)
		}
	}
	return out
}
