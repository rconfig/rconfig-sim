// Package trapgen sends SNMPv2c traps to one receiver, from one or more source
// addresses in turn.
package trapgen

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gosnmp/gosnmp"
)

// Standard OIDs every SNMPv2 trap starts with (RFC 3416).
const (
	SysUpTimeOID   = "1.3.6.1.2.1.1.3.0"
	SnmpTrapOIDOID = "1.3.6.1.6.3.1.1.4.1.0"
	// LinkDownOID is the default trap: linkDown from IF-MIB.
	LinkDownOID = "1.3.6.1.6.3.1.1.5.3"
)

var oidPattern = regexp.MustCompile(`^[0-9]+(\.[0-9]+)+$`)

// ValidOID reports whether s is a dotted numeric OID such as 1.3.6.1.6.3.1.1.5.3.
func ValidOID(s string) bool { return oidPattern.MatchString(s) }

// Config is where traps go and what they carry. Community is held in memory only.
type Config struct {
	Target    string   // host:port of the receiver
	Community string   // v2c community; never logged
	Sources   []string // local IPs to send from, in turn; empty = the OS picks
	TrapOID   string   // snmpTrapOID.0 value
	SeqOID    string   // optional: a Counter32 varbind rising by 1 per trap
}

// Sender sends traps. It is used from one goroutine.
type Sender struct {
	clients []*gosnmp.GoSNMP
	trapOID string
	seqOID  string
	start   time.Time
	next    int
	seq     atomic.Uint32
}

// New opens one UDP socket per source address.
func New(cfg Config) (*Sender, error) {
	host, portText, err := net.SplitHostPort(cfg.Target)
	if err != nil || host == "" {
		return nil, fmt.Errorf("target %q must be host:port", cfg.Target)
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	if err != nil || port == 0 {
		return nil, fmt.Errorf("target %q: port must be from 1 to 65535", cfg.Target)
	}
	if cfg.Community == "" {
		return nil, errors.New("community is empty")
	}
	if !ValidOID(cfg.TrapOID) {
		return nil, fmt.Errorf("trap OID %q must be a dotted number, e.g. %s", cfg.TrapOID, LinkDownOID)
	}
	if cfg.SeqOID != "" && !ValidOID(cfg.SeqOID) {
		return nil, fmt.Errorf("sequence OID %q must be a dotted number", cfg.SeqOID)
	}
	sources := cfg.Sources
	if len(sources) == 0 {
		sources = []string{""}
	}
	s := &Sender{trapOID: cfg.TrapOID, seqOID: cfg.SeqOID, start: time.Now()}
	for _, src := range sources {
		c := &gosnmp.GoSNMP{
			Target:    host,
			Port:      uint16(port),
			Transport: "udp",
			Community: cfg.Community,
			Version:   gosnmp.Version2c,
			Timeout:   2 * time.Second,
			Retries:   0,
		}
		if src != "" {
			ip, err := netip.ParseAddr(src)
			if err != nil {
				s.Close()
				return nil, fmt.Errorf("source %q is not an IP address", src)
			}
			c.LocalAddr = netip.AddrPortFrom(ip, 0).String()
		}
		if err := c.Connect(); err != nil {
			s.Close()
			return nil, fmt.Errorf("source %q: %w", src, err)
		}
		s.clients = append(s.clients, c)
	}
	return s, nil
}

// ParseSources reads a comma-separated list of source IPs; empty gives none.
func ParseSources(list string) ([]string, error) {
	var out []string
	for _, part := range strings.Split(list, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if _, err := netip.ParseAddr(part); err != nil {
			return nil, fmt.Errorf("source %q is not an IP address", part)
		}
		out = append(out, part)
	}
	return out, nil
}

// Send sends n traps, each from the next source in turn.
func (s *Sender) Send(n int) (ok, failed int) {
	for range n {
		if err := s.sendOne(); err != nil {
			failed++
		} else {
			ok++
		}
	}
	return ok, failed
}

func (s *Sender) sendOne() error {
	c := s.clients[s.next]
	s.next = (s.next + 1) % len(s.clients)
	vars := []gosnmp.SnmpPDU{
		{Name: SysUpTimeOID, Type: gosnmp.TimeTicks, Value: uint32(time.Since(s.start) / (10 * time.Millisecond))},
		{Name: SnmpTrapOIDOID, Type: gosnmp.ObjectIdentifier, Value: s.trapOID},
	}
	if s.seqOID != "" {
		vars = append(vars, gosnmp.SnmpPDU{Name: s.seqOID, Type: gosnmp.Counter32, Value: s.seq.Add(1)})
	}
	_, err := c.SendTrap(gosnmp.SnmpTrap{Variables: vars})
	return err
}

// Close closes every socket.
func (s *Sender) Close() {
	for _, c := range s.clients {
		if c.Conn != nil {
			_ = c.Conn.Close()
		}
	}
}
