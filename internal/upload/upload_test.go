package upload

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rcfg-sim/rcfg-sim/internal/upload/uploadtest"
)

const (
	testUser = "push-user-7f3a"
	testPass = "push-pass-Zq81"
)

// writeFleet writes n Cisco IOS configs and a manifest. Device i's config is
// 1024 bytes when i%3 == 0 (two whole TFTP blocks), otherwise of another size.
func writeFleet(t *testing.T, n int) string {
	t.Helper()
	dir := t.TempDir()
	var m strings.Builder
	m.WriteString("hostname,ip,port,vendor,template,username,password,enable_password,config_file,size_bucket\n")
	for i := range n {
		host := fmt.Sprintf("rtr-%04d", i)
		cfg := fmt.Sprintf("hostname %s\nntp server 192.0.2.1\n", host)
		size := 1024
		if i%3 != 0 {
			size = 700 + i*37
		}
		cfg += strings.Repeat("!", size-len(cfg)-4) + "\nend"
		path := filepath.Join(dir, host+".cfg")
		if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&m, "%s,192.0.2.%d,%d,Cisco,cisco_ios,u,p,e,%s,sm\n", host, 10+i%4, 10000+i, path)
	}
	manifest := filepath.Join(dir, "manifest.csv")
	if err := os.WriteFile(manifest, []byte(m.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return manifest
}

// pushAll uploads every chosen device once with u and returns the devices.
func pushAll(t *testing.T, protocol string, u Uploader, manifest string, count int, tmpl string) []*Device {
	t.Helper()
	devs, err := Load(manifest, Selection{Count: count, Seed: 7})
	if err != nil {
		t.Fatal(err)
	}
	namer, err := NewNamer(tmpl, nil)
	if err != nil {
		t.Fatal(err)
	}
	var log bytes.Buffer
	p := &Pusher{Protocol: protocol, Uploader: u, Devices: devs, Namer: namer, Log: slog.New(slog.NewTextHandler(&log, nil)), Ctx: context.Background()}
	if ok, failed := p.Send(len(devs)); ok != len(devs) || failed != 0 {
		t.Fatalf("ok %d failed %d; log:\n%s", ok, failed, log.String())
	}
	return devs
}

// checkArrived compares each device's file in dir with its config.
func checkArrived(t *testing.T, dir string, devs []*Device, name func(*Device) string) {
	t.Helper()
	for _, d := range devs {
		got, err := os.ReadFile(filepath.Join(dir, name(d)))
		if err != nil {
			t.Fatalf("%s: %v", d.Hostname, err)
		}
		if !bytes.Equal(got, d.data) {
			t.Fatalf("%s: got %d bytes, want %d", d.Hostname, len(got), len(d.data))
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != len(devs) {
		t.Fatalf("%d files arrived, want %d", len(entries), len(devs))
	}
}

func byHostSeq(d *Device) string { return d.Hostname + ".cfg" }

func TestFTPFilesArrive(t *testing.T) {
	for _, epsv := range []bool{true, false} {
		t.Run(fmt.Sprintf("epsv=%v", epsv), func(t *testing.T) {
			root := t.TempDir()
			if err := os.Mkdir(filepath.Join(root, "in"), 0o755); err != nil {
				t.Fatal(err)
			}
			srv, err := uploadtest.StartFTP(root, testUser, testPass, epsv)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			u, err := New(Config{Protocol: "ftp", Target: srv.Addr, RemoteDir: "in", User: testUser, Pass: testPass, Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			devs := pushAll(t, "ftp", u, writeFleet(t, 12), 6, "{hostname}.cfg")
			checkArrived(t, filepath.Join(root, "in"), devs, byHostSeq)
		})
	}
}

func TestFTPWrongPasswordFailsWithoutCredentials(t *testing.T) {
	srv, err := uploadtest.StartFTP(t.TempDir(), testUser, testPass, true)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	u, _ := New(Config{Protocol: "ftp", Target: srv.Addr, User: testUser, Pass: "wrong-" + testPass, Timeout: 5 * time.Second})
	err = u.Put(context.Background(), "x.cfg", []byte("x"))
	if err == nil {
		t.Fatal("want a login error")
	}
	if strings.Contains(err.Error(), testUser) || strings.Contains(err.Error(), testPass) {
		t.Fatalf("error shows a credential: %v", err)
	}
}

func startSFTP(t *testing.T) (*uploadtest.SFTP, string) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "upload"), 0o755); err != nil {
		t.Fatal(err)
	}
	srv, err := uploadtest.StartSFTP(root, testUser, testPass)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close() })
	return srv, root
}

func knownHostsFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "known_hosts")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSFTPFilesArrive(t *testing.T) {
	srv, root := startSFTP(t)
	u, err := New(Config{Protocol: "sftp", Target: srv.Addr, RemoteDir: "upload", User: testUser, Pass: testPass,
		KnownHosts: knownHostsFile(t, srv.KnownHostsLine), Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	devs := pushAll(t, "sftp", u, writeFleet(t, 12), 6, "{hostname}.cfg")
	checkArrived(t, filepath.Join(root, "upload"), devs, byHostSeq)
}

func TestSFTPRefusesAnUnknownOrChangedHostKey(t *testing.T) {
	srv, root := startSFTP(t)
	other, err := srv.OtherKnownHostsLine()
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"changed key": knownHostsFile(t, other),
		"no entry":    knownHostsFile(t, "# empty"),
	}
	for name, kh := range cases {
		t.Run(name, func(t *testing.T) {
			u, err := New(Config{Protocol: "sftp", Target: srv.Addr, RemoteDir: "upload", User: testUser, Pass: testPass, KnownHosts: kh, Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			err = u.Put(context.Background(), "x.cfg", []byte("x"))
			if err == nil || !strings.Contains(err.Error(), "knownhosts") {
				t.Fatalf("want a host key error, got %v", err)
			}
			if entries, _ := os.ReadDir(filepath.Join(root, "upload")); len(entries) != 0 {
				t.Fatal("a file was written")
			}
		})
	}
	if _, err := New(Config{Protocol: "sftp", Target: srv.Addr, User: testUser, Pass: testPass, Timeout: time.Second}); err == nil {
		t.Fatal("sftp without --known-hosts must be refused")
	}
}

func TestSFTPWrongPasswordFailsWithoutCredentials(t *testing.T) {
	srv, _ := startSFTP(t)
	u, _ := New(Config{Protocol: "sftp", Target: srv.Addr, User: testUser, Pass: "wrong-" + testPass,
		KnownHosts: knownHostsFile(t, srv.KnownHostsLine), Timeout: 5 * time.Second})
	err := u.Put(context.Background(), "x.cfg", []byte("x"))
	if err == nil {
		t.Fatal("want an authentication error")
	}
	if strings.Contains(err.Error(), testUser) || strings.Contains(err.Error(), testPass) {
		t.Fatalf("error shows a credential: %v", err)
	}
}

func TestTFTPFilesArrive(t *testing.T) {
	for name, opt := range map[string]uploadtest.TFTPOptions{
		"clean":            {},
		"lost ACK":         {DropFirstAck: true},
		"stray other port": {Stray: true},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			srv, err := uploadtest.StartTFTP(root, opt)
			if err != nil {
				t.Fatal(err)
			}
			defer srv.Close()
			u, err := New(Config{Protocol: "tftp", Target: srv.Addr, Timeout: 5 * time.Second})
			if err != nil {
				t.Fatal(err)
			}
			devs := pushAll(t, "tftp", u, writeFleet(t, 12), 6, "{hostname}.cfg")
			whole := 0
			for _, d := range devs {
				if len(d.data)%512 == 0 {
					whole++
				}
			}
			if whole == 0 {
				t.Fatal("the test fleet must include a file of whole 512-byte blocks")
			}
			checkArrived(t, root, devs, byHostSeq)
		})
	}
}

func TestTFTPRefusesARemoteDir(t *testing.T) {
	if _, err := New(Config{Protocol: "tftp", Target: "127.0.0.1:69", RemoteDir: "x", Timeout: time.Second}); err == nil {
		t.Fatal("want an error")
	}
}

func TestTFTPGivesUpWithoutAnAnswer(t *testing.T) {
	u := &tftpUploader{target: "127.0.0.1:9", timeout: 50 * time.Millisecond, tries: 2}
	if err := u.Put(context.Background(), "x.cfg", []byte("x")); err == nil {
		t.Fatal("want an error")
	}
}

func TestVolatileLineChangesEveryUpload(t *testing.T) {
	devs, err := Load(writeFleet(t, 10), Selection{Count: 3, Seed: 1, VolatileLine: "ntp clock-period %d"})
	if err != nil {
		t.Fatal(err)
	}
	a, b := devs[0].Content(), devs[0].Content()
	if bytes.Equal(a, b) {
		t.Fatal("two uploads of a volatile device are the same")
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
	if strip(a) != string(devs[0].data) || strip(b) != string(devs[0].data) {
		t.Fatal("uploads differ in more than the volatile line")
	}
}

func TestLoadPicksDeterministically(t *testing.T) {
	m := writeFleet(t, 40)
	a, _ := Load(m, Selection{Count: 5, Seed: 3})
	b, _ := Load(m, Selection{Count: 5, Seed: 3})
	for i := range a {
		if a[i].Hostname != b[i].Hostname {
			t.Fatal("same seed, different devices")
		}
	}
	p, err := Load(m, Selection{Percent: 25, Seed: 3})
	if err != nil || len(p) != 10 {
		t.Fatalf("--percent 25 of 40: got %d, %v", len(p), err)
	}
	for _, sel := range []Selection{{}, {Count: 1, Percent: 1}, {Percent: 101}, {Count: 41}, {Count: 1, VolatileLine: "no verb"}} {
		if _, err := Load(m, sel); err == nil {
			t.Fatalf("%+v: want an error", sel)
		}
	}
}

func TestNames(t *testing.T) {
	d := &Device{Hostname: "rtr-1", IP: "192.0.2.5", Port: 10001}
	at := time.Date(2026, 3, 4, 5, 6, 7, 0, time.FixedZone("x", 3600))
	n, err := NewNamer("{map}_{hostname}_{ip}_{port}_{seq}_{ts}.cfg", map[string]string{"rtr-1": "42"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := n.Name(d, 9, at)
	if want := "42_rtr-1_192.0.2.5_10001_9_20260304T040607Z.cfg"; err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if err := n.Check([]*Device{d, {Hostname: "rtr-2"}}); err == nil || !strings.Contains(err.Error(), "rtr-2") {
		t.Fatalf("missing map row: %v", err)
	}
	for _, bad := range []string{"", "{host}.cfg", "{hostname.cfg", "dir/{hostname}.cfg", "{map}.cfg"} {
		if _, err := NewNamer(bad, nil); err == nil {
			t.Fatalf("%q: want an error", bad)
		}
	}
	slash, _ := NewNamer("{map}", map[string]string{"rtr-1": "a/b"})
	if _, err := slash.Name(d, 1, at); err == nil {
		t.Fatal("a / from the map must be refused")
	}
}

func TestLoadNameMap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "map.csv")
	_ = os.WriteFile(path, []byte("hostname,id\nrtr-1, 17\nrtr-2,18\n"), 0o644)
	m, err := LoadNameMap(path)
	if err != nil || m["rtr-1"] != "17" || m["rtr-2"] != "18" || len(m) != 2 {
		t.Fatalf("got %v, %v", m, err)
	}
	_ = os.WriteFile(path, []byte("rtr-1,\n"), 0o644)
	if _, err := LoadNameMap(path); err == nil {
		t.Fatal("empty value: want an error")
	}
}

func TestMetrics(t *testing.T) {
	m := NewMetrics()
	m.Observe("sftp", 100, 20*time.Millisecond, nil)
	m.Observe("sftp", 50, time.Millisecond, io.EOF)
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
	out := rec.Body.String()
	for _, want := range []string{
		`rcfgsim_uploads_total{protocol="sftp",result="ok"} 1`,
		`rcfgsim_uploads_total{protocol="sftp",result="error"} 1`,
		`rcfgsim_upload_bytes_total{protocol="sftp"} 100`,
		`rcfgsim_upload_duration_seconds_count{protocol="sftp"} 2`,
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in:\n%s", want, out)
		}
	}
}
