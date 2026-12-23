package upload

import (
	"encoding/csv"
	"errors"
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/rcfg-sim/rcfg-sim/internal/pick"
	"github.com/rcfg-sim/rcfg-sim/internal/volatile"
)

// pickDomain keeps the upload picks independent of the volatile and profile picks
// made with the same seed.
const pickDomain = "push"

// Device is one manifest device chosen to upload its config.
type Device struct {
	Hostname, IP string
	Port         int
	data         []byte
	vol          *volatile.Device
}

// Content is the device's stored config, with the changing line in place when a
// volatile line is set, so every upload of the device differs from the last.
func (d *Device) Content() []byte {
	if d.vol != nil {
		return d.vol.Render()
	}
	return d.data
}

// Selection says which devices upload.
type Selection struct {
	Count        int     // how many devices; or
	Percent      float64 // what share of the manifest, rounded, at least 1
	Seed         int64
	VolatileLine string // optional, as rcfg-sim's --volatile-line
}

type manifestRow struct {
	hostname, ip, template, configPath string
	port                               int
}

// Load reads the manifest, picks the devices and reads their configs. The devices
// come back in pick order. With a volatile line, only devices that can carry it
// (Cisco IOS) are picked.
func Load(manifest string, sel Selection) ([]*Device, error) {
	if (sel.Count > 0) == (sel.Percent > 0) {
		return nil, errors.New("set one of --count and --percent")
	}
	if sel.Count < 0 || sel.Percent < 0 || sel.Percent > 100 {
		return nil, errors.New("--count must be above 0 and --percent from above 0 to 100")
	}
	if sel.VolatileLine != "" {
		if err := (volatile.Spec{Line: sel.VolatileLine, Count: 1}).Validate(); err != nil {
			return nil, err
		}
	}
	rows, err := readManifest(manifest)
	if err != nil {
		return nil, err
	}
	byHost := make(map[string]manifestRow, len(rows))
	var hosts []string
	for _, r := range rows {
		if sel.VolatileLine != "" && !volatile.Eligible(r.template) {
			continue
		}
		byHost[r.hostname] = r
		hosts = append(hosts, r.hostname)
	}
	n := sel.Count
	if sel.Percent > 0 {
		n = max(1, int(math.Round(float64(len(hosts))*sel.Percent/100)))
	}
	chosen, err := pick.Lowest(hosts, sel.Seed, n, pickDomain)
	if err != nil {
		if sel.VolatileLine != "" {
			return nil, fmt.Errorf("%w (only Cisco IOS devices can carry --volatile-line)", err)
		}
		return nil, err
	}
	start := volatile.StartOffset()
	out := make([]*Device, len(chosen))
	for i, h := range chosen {
		r := byHost[h]
		data, err := os.ReadFile(r.configPath)
		if err != nil {
			return nil, fmt.Errorf("config of %s: %w", h, err)
		}
		d := &Device{Hostname: r.hostname, IP: r.ip, Port: r.port, data: data}
		if sel.VolatileLine != "" {
			d.vol = volatile.New(data, sel.VolatileLine, start)
		}
		out[i] = d
	}
	return out, nil
}

func readManifest(path string) ([]manifestRow, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open manifest: %w", err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read manifest: %w", err)
	}
	var out []manifestRow
	for i, row := range rows {
		if i == 0 {
			continue // header
		}
		if len(row) < 10 {
			return nil, fmt.Errorf("manifest row %d: %d columns, want 10", i, len(row))
		}
		port, err := strconv.Atoi(row[2])
		if err != nil {
			return nil, fmt.Errorf("manifest row %d: bad port %q", i, row[2])
		}
		out = append(out, manifestRow{hostname: row[0], ip: row[1], port: port, template: row[4], configPath: row[8]})
	}
	if len(out) == 0 {
		return nil, errors.New("manifest has no devices")
	}
	return out, nil
}
