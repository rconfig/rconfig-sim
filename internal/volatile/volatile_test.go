package volatile

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/rcfg-sim/rcfg-sim/internal/configs"
)

func hostnames(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("rtr-%05d", i+1)
	}
	return out
}

func TestPickTakesExactlyNAndIsDeterministic(t *testing.T) {
	all := hostnames(10000)
	a, err := Pick(all, 42, 7000)
	if err != nil {
		t.Fatal(err)
	}
	if len(a) != 7000 {
		t.Fatalf("picked %d, want 7000", len(a))
	}
	b, _ := Pick(all, 42, 7000)
	if strings.Join(a, ",") != strings.Join(b, ",") {
		t.Fatal("same seed picked a different set")
	}
	c, _ := Pick(all, 43, 7000)
	if strings.Join(a, ",") == strings.Join(c, ",") {
		t.Fatal("another seed picked the same set")
	}
}

func TestPickDoesNotDependOnOrder(t *testing.T) {
	all := hostnames(1000)
	reversed := make([]string, len(all))
	for i, h := range all {
		reversed[len(all)-1-i] = h
	}
	a, _ := Pick(all, 42, 300)
	b, _ := Pick(reversed, 42, 300)
	if strings.Join(a, ",") != strings.Join(b, ",") {
		t.Fatal("order of the manifest changed the set")
	}
}

func TestPickFailsWhenTooFewAreEligible(t *testing.T) {
	if _, err := Pick(hostnames(10), 42, 11); err == nil {
		t.Fatal("want an error when fewer than n devices are eligible")
	}
}

func TestEligibleIsCiscoIOSOnly(t *testing.T) {
	for template, want := range map[string]bool{"cisco_ios": true, "": true, "junos": false, "ciena_tl1": false} {
		if got := Eligible(template); got != want {
			t.Errorf("Eligible(%q) = %v, want %v", template, got, want)
		}
	}
}

func TestValidate(t *testing.T) {
	good := Spec{Line: "ntp clock-period %d", Count: 1}
	if err := good.Validate(); err != nil {
		t.Fatalf("good spec: %v", err)
	}
	for _, s := range []Spec{
		{Line: "ntp clock-period", Count: 1},
		{Line: "ntp %d %d", Count: 1},
		{Line: "ntp %s", Count: 1},
		{Line: "ntp %d 50%", Count: 1},
		{Line: "ntp %d\nend", Count: 1},
		{Line: "ntp clock-period %d", Count: 0},
	} {
		if err := s.Validate(); err == nil {
			t.Errorf("Validate(%+v): want an error", s)
		}
	}
}

const cfg = "hostname r1\n!\nntp server 10.0.0.1\nntp server 10.0.0.2\n!\nline vty 0 4\n!\nend\n"

func TestLineGoesAfterTheLastNTPServer(t *testing.T) {
	d := New([]byte(cfg), "ntp clock-period %d", 0)
	got := string(d.Render())
	want := "ntp server 10.0.0.2\nntp clock-period 17179870\n!\nline vty"
	if !strings.Contains(got, want) {
		t.Fatalf("line not after the ntp servers:\n%s", got)
	}
}

func TestLineGoesBeforeEndWithoutNTP(t *testing.T) {
	d := New([]byte("hostname r1\n!\nend\n"), "ntp clock-period %d", 0)
	if got := string(d.Render()); got != "hostname r1\n!\nntp clock-period 17179870\nend\n" {
		t.Fatalf("got %q", got)
	}
}

func TestLineGoesAtTheEndWithoutEnd(t *testing.T) {
	d := New([]byte("hostname r1"), "x %d", 0)
	if got := string(d.Render()); got != "hostname r1\nx 17179870\n" {
		t.Fatalf("got %q", got)
	}
}

func TestCRLFConfigsKeepCRLF(t *testing.T) {
	data := strings.ReplaceAll(cfg, "\n", "\r\n")
	got := string(New([]byte(data), "ntp clock-period %d", 0).Render())
	if !strings.Contains(got, "ntp server 10.0.0.2\r\nntp clock-period 17179870\r\n!") {
		t.Fatalf("got %q", got)
	}
}

func TestEveryReadDiffersOnlyOnTheLine(t *testing.T) {
	data := []byte(cfg)
	d := New(data, "ntp clock-period %d", 999_999)
	a, b := d.Render(), d.Render()
	if bytes.Equal(a, b) {
		t.Fatal("two reads returned the same config")
	}
	strip := func(c []byte) string {
		var keep []string
		for _, l := range strings.Split(string(c), "\n") {
			if !strings.HasPrefix(l, "ntp clock-period ") {
				keep = append(keep, l)
			}
		}
		return strings.Join(keep, "\n")
	}
	if strip(a) != cfg || strip(b) != cfg {
		t.Fatal("reads differ from the stored config on more than the volatile line")
	}
	if string(data) != cfg {
		t.Fatal("the stored config was written to")
	}
}

func TestAnotherStartGivesAnotherValue(t *testing.T) {
	a := New([]byte(cfg), "ntp clock-period %d", 10).Render()
	b := New([]byte(cfg), "ntp clock-period %d", 20).Render()
	if bytes.Equal(a, b) {
		t.Fatal("a restarted process repeated the value")
	}
}

func TestBuildSplitAcrossListenersGivesTheWholeSet(t *testing.T) {
	all := hostnames(1000)
	var eligible []string
	var devs []*configs.Device
	for i, h := range all {
		driver := "cisco_ios"
		if i%10 == 0 {
			driver = "junos"
		} else {
			eligible = append(eligible, h)
		}
		devs = append(devs, &configs.Device{Hostname: h, Port: i, Driver: driver, Data: []byte(cfg)})
	}
	chosen, err := Pick(eligible, 42, 700)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for part := range 4 {
		got := Build(devs[part*250:(part+1)*250], chosen, "ntp clock-period %d", 0)
		for port := range got {
			if devs[port].Driver != "cisco_ios" {
				t.Fatalf("picked %s, a %s device", devs[port].Hostname, devs[port].Driver)
			}
		}
		total += len(got)
	}
	if total != 700 {
		t.Fatalf("4 listeners carry %d devices, want 700", total)
	}
}
