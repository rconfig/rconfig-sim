package upload

import (
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TimestampFormat is how {ts} renders, always in UTC.
const TimestampFormat = "20060102T150405Z"

var tokenPattern = regexp.MustCompile(`\{[^{}]*\}`)

var knownTokens = map[string]bool{"{hostname}": true, "{ip}": true, "{port}": true, "{seq}": true, "{ts}": true, "{map}": true}

// Namer turns --name-template into a file name for each upload.
type Namer struct {
	template string
	nameMap  map[string]string // hostname -> {map} value
}

// NewNamer checks the template. nameMap may be nil unless the template uses {map}.
func NewNamer(template string, nameMap map[string]string) (*Namer, error) {
	if template == "" {
		return nil, errors.New("--name-template must not be empty")
	}
	for _, tok := range tokenPattern.FindAllString(template, -1) {
		if !knownTokens[tok] {
			return nil, fmt.Errorf("--name-template: unknown token %s (use {hostname} {ip} {port} {seq} {ts} {map})", tok)
		}
	}
	if rest := tokenPattern.ReplaceAllString(template, ""); strings.ContainsAny(rest, "{}") {
		return nil, fmt.Errorf("--name-template %q: unmatched brace", template)
	}
	if strings.ContainsAny(tokenPattern.ReplaceAllString(template, ""), `/\`) {
		return nil, fmt.Errorf("--name-template %q: must be a file name, without / or \\", template)
	}
	if strings.Contains(template, "{map}") && nameMap == nil {
		return nil, errors.New("--name-template uses {map}: set --name-map")
	}
	return &Namer{template: template, nameMap: nameMap}, nil
}

// Check makes sure every device has a {map} value when the template needs one.
func (n *Namer) Check(devs []*Device) error {
	if !strings.Contains(n.template, "{map}") {
		return nil
	}
	var missing []string
	for _, d := range devs {
		if _, ok := n.nameMap[d.Hostname]; !ok {
			missing = append(missing, d.Hostname)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	shown := missing[:min(len(missing), 5)]
	return fmt.Errorf("--name-map has no row for %d chosen devices, e.g. %s", len(missing), strings.Join(shown, ", "))
}

// Name is the file name of upload number seq of d at time t.
func (n *Namer) Name(d *Device, seq int64, t time.Time) (string, error) {
	name := strings.NewReplacer(
		"{hostname}", d.Hostname,
		"{ip}", d.IP,
		"{port}", strconv.Itoa(d.Port),
		"{seq}", strconv.FormatInt(seq, 10),
		"{ts}", t.UTC().Format(TimestampFormat),
		"{map}", n.nameMap[d.Hostname],
	).Replace(n.template)
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00\r\n") {
		return "", fmt.Errorf("file name %q for %s is not a plain file name", name, d.Hostname)
	}
	return name, nil
}

// LoadNameMap reads a hostname,value CSV. A first row of "hostname,..." is a header.
func LoadNameMap(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("--name-map: %w", err)
	}
	defer f.Close()
	r := csv.NewReader(f)
	r.FieldsPerRecord = 2
	rows, err := r.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("--name-map: %w", err)
	}
	out := make(map[string]string, len(rows))
	for i, row := range rows {
		if i == 0 && strings.EqualFold(strings.TrimSpace(row[0]), "hostname") {
			continue
		}
		host, value := strings.TrimSpace(row[0]), strings.TrimSpace(row[1])
		if host == "" || value == "" {
			return nil, fmt.Errorf("--name-map row %d: hostname and value must not be empty", i+1)
		}
		out[host] = value
	}
	return out, nil
}
