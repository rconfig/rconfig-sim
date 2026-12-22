package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcfg-sim/rcfg-sim/internal/pace"
)

const secret = "s3cret-community"

func env(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

func TestRunSendsAndNeverShowsTheCommunity(t *testing.T) {
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	got := make(chan int)
	go func() {
		n, buf := 0, make([]byte, 65535)
		for {
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			if _, _, err := conn.ReadFromUDP(buf); err != nil {
				got <- n
				return
			}
			n++
		}
	}()

	summaryFile := filepath.Join(t.TempDir(), "summary.json")
	var stdout, stderr bytes.Buffer
	args := []string{"--target", conn.LocalAddr().String(), "--rate", "100", "--burst", "5", "--duration", "1s",
		"--seq-oid", "1.3.6.1.4.1.8072.9999.1", "--community-env", "TRAP_TEST_COMMUNITY", "--summary-out", summaryFile, "--log-level", "debug"}
	if err := run(context.Background(), args, env(map[string]string{"TRAP_TEST_COMMUNITY": secret}), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}

	var s pace.Summary
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
		t.Fatalf("stdout is not one JSON summary: %v\n%s", err, stdout.String())
	}
	if s.Sent != 100 || s.Errors != 0 || s.TargetRate != 100 || s.Burst != 5 {
		t.Fatalf("summary %+v, want 100 sent at 100/s burst 5", s)
	}
	if n := <-got; n != 100 {
		t.Fatalf("receiver got %d of 100", n)
	}
	file, err := os.ReadFile(summaryFile)
	if err != nil || !bytes.Equal(file, stdout.Bytes()) {
		t.Fatalf("--summary-out differs from stdout: %v", err)
	}
	if !strings.Contains(stderr.String(), `"community_env":"TRAP_TEST_COMMUNITY"`) {
		t.Errorf("start log should name the variable:\n%s", stderr.String())
	}
	for name, out := range map[string]string{"stdout": stdout.String(), "log": stderr.String(), "summary file": string(file)} {
		if strings.Contains(out, secret) {
			t.Errorf("%s contains the community", name)
		}
	}
}

func TestRunRefusesBadInput(t *testing.T) {
	ok := []string{"--target", "127.0.0.1:1620", "--rate", "20", "--duration", "1s"}
	cases := []struct {
		name string
		args []string
		env  map[string]string
		want string
	}{
		{"no target", []string{"--rate", "20", "--duration", "1s"}, map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "--target is required"},
		{"no rate", []string{"--target", "127.0.0.1:1620", "--duration", "1s"}, map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "rate must be above 0"},
		{"no duration", []string{"--target", "127.0.0.1:1620", "--rate", "20"}, map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "duration must be above 0"},
		{"burst 0", append(ok, "--burst", "0"), map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "burst must be at least 1"},
		{"community unset", ok, nil, "set the community in $RCFG_SIM_TRAP_COMMUNITY"},
		{"community empty", ok, map[string]string{"RCFG_SIM_TRAP_COMMUNITY": ""}, "set the community in $RCFG_SIM_TRAP_COMMUNITY"},
		{"bad env name", append(ok, "--community-env", "not-a-name"), nil, "is not an environment variable name"},
		{"bad source", append(ok, "--source-ips", "host-a"), map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "--source-ips"},
		{"bad trap OID", append(ok, "--trap-oid", "linkDown"), map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}, "trap OID"},
	}
	for _, c := range cases {
		var stdout, stderr bytes.Buffer
		err := run(context.Background(), c.args, env(c.env), &stdout, &stderr)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", c.name, err, c.want)
			continue
		}
		if strings.Contains(err.Error()+stdout.String()+stderr.String(), secret) {
			t.Errorf("%s: the community shows in the output", c.name)
		}
	}
}

func TestRunStoppedEarlyStillPrintsSummary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var stdout, stderr bytes.Buffer
	args := []string{"--target", "127.0.0.1:9", "--rate", "50", "--duration", "1h"}
	if err := run(ctx, args, env(map[string]string{"RCFG_SIM_TRAP_COMMUNITY": secret}), &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	var s pace.Summary
	if err := json.Unmarshal(stdout.Bytes(), &s); err != nil || s.Sent+s.Errors == 0 || s.ElapsedSeconds > 1 {
		t.Fatalf("summary %+v (%v), want a partial run of about 0.3s", s, err)
	}
	if !strings.Contains(stderr.String(), "stopped early") {
		t.Errorf("log should say it stopped early:\n%s", stderr.String())
	}
}
