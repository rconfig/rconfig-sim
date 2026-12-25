package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcfg-sim/rcfg-sim/internal/upload/uploadtest"
)

const (
	user = "push-user-c41d"
	pass = "push-pass-9Wq2"
)

func env(vars map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := vars[k]; return v, ok }
}

var creds = env(map[string]string{"PUSH_TEST_USER": user, "PUSH_TEST_PASS": pass})

// fleet writes n small Cisco IOS configs and their manifest.
func fleet(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	var m strings.Builder
	m.WriteString("hostname,ip,port,vendor,template,username,password,enable_password,config_file,size_bucket\n")
	for i := range n {
		host := fmt.Sprintf("edge-%03d", i)
		path := filepath.Join(dir, host+".cfg")
		cfg := fmt.Sprintf("hostname %s\nntp server 192.0.2.1\n%s\nend\n", host, strings.Repeat("!", 600+i))
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&m, "%s,192.0.2.%d,%d,Cisco,cisco_ios,u,p,e,%s,sm\n", host, 10+i%2, 10000+i, path)
	}
	path := filepath.Join(dir, "manifest.csv")
	if err := os.WriteFile(path, []byte(m.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

type receiver struct {
	args []string // --protocol, --target and what the protocol needs
	dir  string   // where files land
}

func receivers(t *testing.T) map[string]receiver {
	t.Helper()
	out := map[string]receiver{}

	ftpRoot := t.TempDir()
	f, err := uploadtest.StartFTP(ftpRoot, user, pass, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	out["ftp"] = receiver{[]string{"--protocol", "ftp", "--target", f.Addr, "--user-env", "PUSH_TEST_USER", "--pass-env", "PUSH_TEST_PASS"}, ftpRoot}

	sftpRoot := t.TempDir()
	_ = os.Mkdir(filepath.Join(sftpRoot, "upload"), 0o755)
	s, err := uploadtest.StartSFTP(sftpRoot, user, pass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	kh := filepath.Join(t.TempDir(), "known_hosts")
	_ = os.WriteFile(kh, []byte(s.KnownHostsLine+"\n"), 0o644)
	out["sftp"] = receiver{[]string{"--protocol", "sftp", "--target", s.Addr, "--remote-dir", "upload", "--known-hosts", kh,
		"--user-env", "PUSH_TEST_USER", "--pass-env", "PUSH_TEST_PASS"}, filepath.Join(sftpRoot, "upload")}

	tftpRoot := t.TempDir()
	tf, err := uploadtest.StartTFTP(tftpRoot, uploadtest.TFTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tf.Close() })
	out["tftp"] = receiver{[]string{"--protocol", "tftp", "--target", tf.Addr}, tftpRoot}
	return out
}

func TestEveryProtocolUploadsOnceAndHidesCredentials(t *testing.T) {
	manifest := fleet(t, 20)
	for proto, r := range receivers(t) {
		t.Run(proto, func(t *testing.T) {
			summaryFile := filepath.Join(t.TempDir(), "summary.json")
			args := append(append([]string{}, r.args...), "--manifest", manifest, "--count", "8", "--seed", "5",
				"--rate", "20", "--once", "--name-template", "{hostname}-{seq}.cfg", "--volatile-line", "ntp clock-period %d",
				"--summary-out", summaryFile, "--log-level", "debug")
			var stdout, stderr bytes.Buffer
			if err := run(context.Background(), args, creds, &stdout, &stderr); err != nil {
				t.Fatalf("%v\n%s", err, stderr.String())
			}
			var s summary
			if err := json.Unmarshal(stdout.Bytes(), &s); err != nil {
				t.Fatalf("stdout is not one JSON summary: %v\n%s", err, stdout.String())
			}
			if s.Sent != 8 || s.Errors != 0 || s.Devices != 8 || s.Protocol != proto || s.Bytes == 0 {
				t.Fatalf("summary %+v", s)
			}
			entries, _ := os.ReadDir(r.dir)
			if len(entries) != 8 {
				t.Fatalf("%d files arrived, want 8", len(entries))
			}
			for _, e := range entries {
				b, _ := os.ReadFile(filepath.Join(r.dir, e.Name()))
				if !bytes.Contains(b, []byte("ntp clock-period ")) || !strings.HasPrefix(e.Name(), "edge-") {
					t.Fatalf("%s: unexpected file", e.Name())
				}
			}
			file, _ := os.ReadFile(summaryFile)
			if strings.TrimSpace(string(file)) != strings.TrimSpace(stdout.String()) {
				t.Fatal("--summary-out differs from stdout")
			}
			all := stdout.String() + stderr.String() + string(file)
			if strings.Contains(all, user) || strings.Contains(all, pass) {
				t.Fatal("a credential appears in the output")
			}
			if proto == "ftp" && !strings.Contains(stderr.String(), "unencrypted") {
				t.Fatal("no plain-FTP warning")
			}
		})
	}
}

func TestRateHolds(t *testing.T) {
	manifest := fleet(t, 10)
	for proto, r := range receivers(t) {
		t.Run(proto, func(t *testing.T) {
			args := append(append([]string{}, r.args...), "--manifest", manifest, "--count", "10",
				"--rate", "20", "--duration", "2s", "--name-template", "{hostname}-{seq}.cfg")
			var stdout, stderr bytes.Buffer
			if err := run(context.Background(), args, creds, &stdout, &stderr); err != nil {
				t.Fatal(err)
			}
			var s summary
			_ = json.Unmarshal(stdout.Bytes(), &s)
			if s.Errors != 0 || math.Abs(float64(s.Sent)-40) > 2 || math.Abs(s.DriftPct) > 5 {
				t.Fatalf("summary %+v, want 40 ±5%% sent and drift within 5%%", s)
			}
			if entries, _ := os.ReadDir(r.dir); int64(len(entries)) != s.Sent {
				t.Fatalf("%d files arrived, %d sent", len(entries), s.Sent)
			}
		})
	}
}

func TestRefusesBadInput(t *testing.T) {
	manifest := fleet(t, 3)
	base := []string{"--target", "127.0.0.1:2121", "--manifest", manifest, "--count", "1", "--rate", "1", "--once"}
	cases := []struct {
		name string
		args []string
		env  func(string) (string, bool)
		want string
	}{
		{"no protocol", base, creds, "--protocol"},
		{"no target", []string{"--protocol", "tftp", "--manifest", manifest, "--count", "1", "--rate", "1", "--once"}, creds, "--target is required"},
		{"missing user", append([]string{"--protocol", "ftp", "--user-env", "NOPE_USER"}, base...), creds, "$NOPE_USER"},
		{"missing pass", append([]string{"--protocol", "ftp", "--user-env", "PUSH_TEST_USER", "--pass-env", "NOPE_PASS"}, base...), creds, "$NOPE_PASS"},
		{"sftp without known hosts", append([]string{"--protocol", "sftp", "--user-env", "PUSH_TEST_USER", "--pass-env", "PUSH_TEST_PASS"}, base...), creds, "--known-hosts is required"},
		{"known hosts on ftp", append([]string{"--protocol", "ftp", "--known-hosts", "/x"}, base...), creds, "sftp only"},
		{"once and duration", append([]string{"--protocol", "tftp", "--duration", "1m"}, base...), creds, "one of --once and --duration"},
		{"count and percent", append([]string{"--protocol", "tftp", "--percent", "10"}, base...), creds, "one of --count and --percent"},
		{"too many", append([]string{"--protocol", "tftp"}, append(base, "--count", "4")...), creds, "only 3"},
		{"bad template", append([]string{"--protocol", "tftp", "--name-template", "{nope}"}, base...), creds, "unknown token"},
		{"map without file", append([]string{"--protocol", "tftp", "--name-template", "{map}.cfg"}, base...), creds, "--name-map"},
		{"remote dir on tftp", append([]string{"--protocol", "tftp", "--remote-dir", "x"}, base...), creds, "does not apply to tftp"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			err := run(context.Background(), c.args, c.env, &stdout, &stderr)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want an error with %q", err, c.want)
			}
			if strings.Contains(err.Error(), user) || strings.Contains(err.Error(), pass) {
				t.Fatal("error shows a credential")
			}
		})
	}
}
