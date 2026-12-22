package trapgen

import (
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
)

// received is one decoded trap and the address it came from.
type received struct {
	from string
	pkt  *gosnmp.SnmpPacket
}

// listen opens a UDP receiver on 127.0.0.1 and decodes every packet until stop.
func listen(t *testing.T) (addr string, collect func(want int) []received) {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return conn.LocalAddr().String(), func(want int) []received {
		var out []received
		buf := make([]byte, 65535)
		for len(out) < want {
			_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
			n, from, err := conn.ReadFromUDP(buf)
			if err != nil {
				break
			}
			pkt, err := gosnmp.Default.UnmarshalTrap(append([]byte(nil), buf[:n]...), false)
			if err != nil {
				t.Fatalf("packet %d does not decode: %v", len(out)+1, err)
			}
			out = append(out, received{from: from.IP.String(), pkt: pkt})
		}
		return out
	}
}

func TestTrapsArriveAsV2cWithRisingSequence(t *testing.T) {
	addr, collect := listen(t)
	s, err := New(Config{
		Target: addr, Community: "test-community", TrapOID: LinkDownOID,
		SeqOID: "1.3.6.1.4.1.8072.9999.1", Sources: []string{"127.0.0.1", "127.0.0.2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	ok, failed := s.Send(200)
	if ok != 200 || failed != 0 {
		t.Fatalf("sent %d, failed %d", ok, failed)
	}
	got := collect(200)
	if len(got) != 200 {
		t.Fatalf("received %d of 200", len(got))
	}
	for i, r := range got {
		p := r.pkt
		if p.Version != gosnmp.Version2c || p.Community != "test-community" || p.PDUType != gosnmp.SNMPv2Trap {
			t.Fatalf("trap %d: version %v, community %q, type %v", i+1, p.Version, p.Community, p.PDUType)
		}
		if len(p.Variables) != 3 {
			t.Fatalf("trap %d: %d varbinds, want 3", i+1, len(p.Variables))
		}
		if v := p.Variables[0]; v.Name != "."+SysUpTimeOID || v.Type != gosnmp.TimeTicks {
			t.Fatalf("trap %d: first varbind %s %v, want sysUpTime", i+1, v.Name, v.Type)
		}
		if v := p.Variables[1]; v.Name != "."+SnmpTrapOIDOID || v.Value != "."+LinkDownOID {
			t.Fatalf("trap %d: snmpTrapOID %v, want %s", i+1, v.Value, LinkDownOID)
		}
		if v := p.Variables[2]; v.Type != gosnmp.Counter32 || v.Value != uint(i+1) {
			t.Fatalf("trap %d: sequence %v (%v), want %d", i+1, v.Value, v.Type, i+1)
		}
		if want := []string{"127.0.0.1", "127.0.0.2"}[i%2]; r.from != want {
			t.Fatalf("trap %d came from %s, want %s (round-robin)", i+1, r.from, want)
		}
	}
}

func TestNoSequenceWithoutSeqOID(t *testing.T) {
	addr, collect := listen(t)
	s, err := New(Config{Target: addr, Community: "c", TrapOID: "1.3.6.1.4.1.8072.9999.2"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.Send(1)
	got := collect(1)
	if len(got) != 1 || len(got[0].pkt.Variables) != 2 || got[0].pkt.Variables[1].Value != ".1.3.6.1.4.1.8072.9999.2" {
		t.Fatalf("got %+v, want one trap with 2 varbinds and the given trap OID", got)
	}
}

func TestNewRejectsBadConfig(t *testing.T) {
	good := Config{Target: "127.0.0.1:1620", Community: "s3cret-community", TrapOID: LinkDownOID}
	cases := map[string]func(c *Config){
		"no port":       func(c *Config) { c.Target = "127.0.0.1" },
		"port 0":        func(c *Config) { c.Target = "127.0.0.1:0" },
		"no host":       func(c *Config) { c.Target = ":162" },
		"no community":  func(c *Config) { c.Community = "" },
		"bad trap OID":  func(c *Config) { c.TrapOID = "linkDown" },
		"bad seq OID":   func(c *Config) { c.SeqOID = "1.3.x" },
		"bad source IP": func(c *Config) { c.Sources = []string{"host-a"} },
	}
	for name, change := range cases {
		c := good
		change(&c)
		if s, err := New(c); err == nil {
			s.Close()
			t.Errorf("%s: want an error", name)
		} else if strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: error shows the community: %v", name, err)
		}

	}
}

func TestParseSources(t *testing.T) {
	got, err := ParseSources(" 192.0.2.1, 192.0.2.2 ,")
	if err != nil || strings.Join(got, ",") != "192.0.2.1,192.0.2.2" {
		t.Fatalf("got %v, %v", got, err)
	}
	if got, _ := ParseSources(""); len(got) != 0 {
		t.Fatalf("empty list gave %v", got)
	}
	if _, err := ParseSources("192.0.2.1,nope"); err == nil {
		t.Fatal("want an error for a name")
	}
}

func TestMetricsFollowTheTotals(t *testing.T) {
	m := NewMetrics(20)
	m.Tick(5, 0, 0)
	m.Tick(9, 1, 30*time.Millisecond)
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	body, _ := io.ReadAll(rec.Body)
	for _, want := range []string{
		"rcfgsim_traps_sent_total 9", "rcfgsim_trap_send_errors_total 1",
		"rcfgsim_trap_target_rate 20", "rcfgsim_trap_schedule_lag_seconds 0.03",
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("/metrics lacks %q", want)
		}
	}
}
