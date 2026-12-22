//go:build integration

package sshsrv_test

import (
	"encoding/csv"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/rcfg-sim/rcfg-sim/internal/configs"
	"github.com/rcfg-sim/rcfg-sim/internal/sshsrv"
	"github.com/rcfg-sim/rcfg-sim/internal/volatile"
)

const volatileLine = "ntp clock-period %d"

var clockPeriod = regexp.MustCompile(`ntp clock-period \d+`)

// withVolatileServer stands up a server over `devices` generated devices with
// --volatile-line set for `count` of them. Returns the server, the manifest and
// the first SSH port.
func withVolatileServer(t *testing.T, devices, count int) (*sshsrv.Server, string, int) {
	t.Helper()
	tmp := t.TempDir()
	sshPort := freePorts(t, devices)
	metricsPort := freePort(t)

	manifest := filepath.Join(tmp, "manifest.csv")
	if _, err := configs.Run(configs.Config{
		Count: devices, OutputDir: filepath.Join(tmp, "configs"), ManifestPath: manifest,
		IPBase: "127.0.0.1", IPCount: 1, PortStart: sshPort, DevicesPerIP: devices,
		Seed: 42, Distribution: "sm:100,md:0,lg:0,xl:0",
		Username: "admin", Password: "admin", EnablePassword: "enable123",
	}, io.Discard); err != nil {
		t.Fatalf("generator: %v", err)
	}
	srv, err := sshsrv.New(sshsrv.Config{
		ListenIP: "127.0.0.1", PortStart: sshPort, PortCount: devices,
		ManifestPath: manifest, HostKeyPath: filepath.Join(tmp, "host"),
		Username: "admin", Password: "admin", EnablePassword: "enable123",
		MaxConcurrentSessions: 32,
		MetricsAddr:           fmt.Sprintf("127.0.0.1:%d", metricsPort),
		Volatile:              volatile.Spec{Line: volatileLine, Count: count, Seed: 42},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if err := srv.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { srv.Shutdown(5 * time.Second) })
	return srv, manifest, sshPort
}

// splitByVolatile returns the port and config path of one chosen and one other device.
func splitByVolatile(t *testing.T, manifest string, count int) (chosenPort int, chosenCfg string, otherPort int, otherCfg string) {
	t.Helper()
	eligible, err := configs.ReadHostnames(manifest, volatile.Eligible)
	if err != nil {
		t.Fatal(err)
	}
	picked, err := volatile.Pick(eligible, 42, count)
	if err != nil {
		t.Fatal(err)
	}
	isChosen := map[string]bool{}
	for _, h := range picked {
		isChosen[h] = true
	}
	f, err := os.Open(manifest)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows[1:] {
		port, _ := strconv.Atoi(row[2])
		if isChosen[row[0]] && chosenPort == 0 {
			chosenPort, chosenCfg = port, row[8]
		} else if !isChosen[row[0]] && otherPort == 0 {
			otherPort, otherCfg = port, row[8]
		}
	}
	if chosenPort == 0 || otherPort == 0 {
		t.Fatal("need at least one chosen and one other device")
	}
	return
}

func showRun(t *testing.T, port int) string {
	t.Helper()
	got, err := driveAndCollect(port, "admin", "admin", fetchConfig, 5*time.Second)
	if err != nil {
		t.Fatalf("drive: %v", err)
	}
	return string(got)
}

func TestVolatile_RunningConfigChangesOnEveryRead(t *testing.T) {
	srv, manifest, _ := withVolatileServer(t, 10, 5)
	port, _, _, _ := splitByVolatile(t, manifest, 5)

	a, b := showRun(t, port), showRun(t, port)
	la, lb := clockPeriod.FindAllString(a, -1), clockPeriod.FindAllString(b, -1)
	if len(la) != 1 || len(lb) != 1 {
		t.Fatalf("want one volatile line per read, got %v and %v", la, lb)
	}
	if la[0] == lb[0] {
		t.Fatalf("two reads returned the same line %q", la[0])
	}
	if clockPeriod.ReplaceAllString(a, "X") != clockPeriod.ReplaceAllString(b, "X") {
		t.Fatal("reads differ on more than the volatile line")
	}
	if i, j := strings.LastIndex(a, "ntp server "), strings.Index(a, la[0]); i < 0 || j < i {
		t.Fatal("volatile line is not after the ntp server lines")
	}
	if v := testutil.ToFloat64(srv.Metrics().VolatileDevices); v != 5 {
		t.Errorf("volatile_devices = %v, want 5", v)
	}
	if v := testutil.ToFloat64(srv.Metrics().VolatileReads); v != 2 {
		t.Errorf("volatile_reads_total = %v, want 2", v)
	}
}

func TestVolatile_OtherDevicesAndStartupConfigAreUnchanged(t *testing.T) {
	_, manifest, _ := withVolatileServer(t, 10, 5)
	chosenPort, chosenCfg, otherPort, otherCfg := splitByVolatile(t, manifest, 5)

	other, err := os.ReadFile(otherCfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := showRun(t, otherPort); !strings.Contains(got, string(other)) || clockPeriod.MatchString(got) {
		t.Fatal("a device that was not chosen did not return its stored config")
	}

	stored, err := os.ReadFile(chosenCfg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := driveAndCollect(chosenPort, "admin", "admin", []string{"terminal length 0", "show startup-config"}, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(got), string(stored)) || clockPeriod.Match(got) {
		t.Fatal("startup-config of a chosen device is not its stored config")
	}
}

func TestVolatile_RefusesToStartWhenTooFewCanCarryIt(t *testing.T) {
	tmp := t.TempDir()
	manifest := filepath.Join(tmp, "manifest.csv")
	if _, err := configs.Run(configs.Config{
		Count: 3, OutputDir: filepath.Join(tmp, "configs"), ManifestPath: manifest,
		IPBase: "127.0.0.1", IPCount: 1, PortStart: 20000, DevicesPerIP: 3,
		Seed: 42, Distribution: "sm:100,md:0,lg:0,xl:0",
		Username: "admin", Password: "admin", EnablePassword: "enable123",
	}, io.Discard); err != nil {
		t.Fatalf("generator: %v", err)
	}
	_, err := sshsrv.New(sshsrv.Config{
		ListenIP: "127.0.0.1", PortStart: 20000, PortCount: 3,
		ManifestPath: manifest, HostKeyPath: filepath.Join(tmp, "host"),
		MaxConcurrentSessions: 1,
		Volatile:              volatile.Spec{Line: volatileLine, Count: 4, Seed: 42},
	})
	if err == nil || !strings.Contains(err.Error(), "only 3 devices") {
		t.Fatalf("want a refusal naming 3 eligible devices, got %v", err)
	}
}

func TestVolatile_OffLeavesMetricsAsBefore(t *testing.T) {
	srv, _ := withProfiledServer(t, "", 1, nil)
	if srv.Metrics().VolatileDevices != nil || srv.Metrics().VolatileReads != nil {
		t.Fatal("volatile metrics registered with --volatile-line unset")
	}
}
