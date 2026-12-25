// rcfg-sim-push uploads the configs of chosen manifest devices to a receiver over
// FTP, SFTP or TFTP at a steady rate, the way devices push their own configs, then
// prints a JSON summary of how close it held the rate.
//
// The user name and password are read from environment variables, never from
// flags, and are never logged or written to the summary.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"syscall"
	"time"

	"github.com/rcfg-sim/rcfg-sim/internal/pace"
	"github.com/rcfg-sim/rcfg-sim/internal/upload"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// summary is pace's summary plus what was uploaded where.
type summary struct {
	Protocol string `json:"protocol"`
	Target   string `json:"target"`
	Devices  int    `json:"devices"`
	Bytes    int64  `json:"bytes"`
	pace.Summary
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "rcfg-sim-push: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, lookupEnv func(string) (string, bool), stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rcfg-sim-push", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		protocol     = fs.String("protocol", "", "ftp, sftp or tftp (required)")
		target       = fs.String("target", "", "receiver host:port, e.g. 192.0.2.10:22 (required)")
		remoteDir    = fs.String("remote-dir", "", "directory on the receiver, for ftp and sftp (empty = the login directory)")
		manifest     = fs.String("manifest", "", "the generator's manifest.csv (required)")
		count        = fs.Int("count", 0, "how many devices upload (or --percent)")
		percent      = fs.Float64("percent", 0, "what share of the manifest uploads, in percent (or --count)")
		seed         = fs.Int64("seed", 1, "decides which devices; same seed, same devices")
		rate         = fs.Float64("rate", 0, "uploads per second (required)")
		duration     = fs.Duration("duration", 0, "how long to upload, going round the devices (or --once)")
		once         = fs.Bool("once", false, "upload each chosen device once, then stop (or --duration)")
		nameTemplate = fs.String("name-template", "{hostname}-{ts}.cfg", "file name; tokens {hostname} {ip} {port} {seq} {ts} {map}")
		nameMap      = fs.String("name-map", "", "hostname,value CSV giving {map}")
		volatileLine = fs.String("volatile-line", "", "add this changing line to every upload, e.g. \"ntp clock-period %d\" (Cisco IOS devices only)")
		userEnv      = fs.String("user-env", "RCFG_SIM_PUSH_USER", "environment variable holding the user name (ftp, sftp)")
		passEnv      = fs.String("pass-env", "RCFG_SIM_PUSH_PASS", "environment variable holding the password (ftp, sftp)")
		knownHosts   = fs.String("known-hosts", "", "OpenSSH known_hosts file with the receiver's host key (sftp, required)")
		timeout      = fs.Duration("timeout", 30*time.Second, "time limit for one upload")
		metricsAddr  = fs.String("metrics-addr", "", "Prometheus /metrics listen address (empty = off)")
		summaryOut   = fs.String("summary-out", "", "also write the JSON summary to this file")
		logLevel     = fs.String("log-level", "info", "log level: error|warn|info|debug")
	)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	switch {
	case *protocol != "ftp" && *protocol != "sftp" && *protocol != "tftp":
		return fmt.Errorf("--protocol %q: must be ftp, sftp or tftp", *protocol)
	case *target == "":
		return errors.New("--target is required")
	case *manifest == "":
		return errors.New("--manifest is required")
	case *once == (*duration > 0):
		return errors.New("set one of --once and --duration")
	case *protocol != "sftp" && *knownHosts != "":
		return errors.New("--known-hosts applies to sftp only")
	}

	cfg := upload.Config{Protocol: *protocol, Target: *target, RemoteDir: *remoteDir, KnownHosts: *knownHosts, Timeout: *timeout}
	if upload.NeedsLogin(*protocol) {
		var err error
		if cfg.User, err = fromEnv(lookupEnv, *userEnv, "user name"); err != nil {
			return err
		}
		if cfg.Pass, err = fromEnv(lookupEnv, *passEnv, "password"); err != nil {
			return err
		}
	}
	uploader, err := upload.New(cfg)
	if err != nil {
		return err
	}
	var names map[string]string
	if *nameMap != "" {
		if names, err = upload.LoadNameMap(*nameMap); err != nil {
			return err
		}
	}
	namer, err := upload.NewNamer(*nameTemplate, names)
	if err != nil {
		return err
	}
	devices, err := upload.Load(*manifest, upload.Selection{Count: *count, Percent: *percent, Seed: *seed, VolatileLine: *volatileLine})
	if err != nil {
		return err
	}
	if err := namer.Check(devices); err != nil {
		return err
	}

	sched := pace.Schedule{Rate: *rate, Burst: 1, Duration: *duration}
	if *once && *rate > 0 {
		// One tick per device: tick k is due at k/rate, the last one before the end.
		sched.Duration = time.Duration(float64(len(devices)) / *rate * float64(time.Second))
	}
	if err := sched.Validate(); err != nil {
		return fmt.Errorf("--rate, --duration: %w", err)
	}

	log := makeLogger(stderr, *logLevel)
	p := &upload.Pusher{Protocol: *protocol, Uploader: uploader, Devices: devices, Namer: namer, Log: log, Ctx: ctx}
	if *metricsAddr != "" {
		p.Metrics = upload.NewMetrics()
		mux := http.NewServeMux()
		mux.Handle("/metrics", p.Metrics.Handler())
		srv := &http.Server{Addr: *metricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Error("metrics listener failed", "addr", *metricsAddr, "err", err)
			}
		}()
		defer srv.Close()
	}

	if *protocol == "ftp" {
		log.Warn("FTP sends the user name and password unencrypted; use it only on a trusted network")
	}
	log.Info("uploading", "protocol", *protocol, "target", *target, "remote_dir", *remoteDir, "devices", len(devices),
		"rate", *rate, "duration", sched.Duration.String(), "once", *once, "name_template", *nameTemplate,
		"volatile_line", *volatileLine, "user_env", envIfUsed(*protocol, *userEnv), "pass_env", envIfUsed(*protocol, *passEnv),
		"metrics_addr", *metricsAddr)
	res := pace.Run(ctx, pace.RealClock{}, sched, p.Send, nil)
	if ctx.Err() != nil {
		log.Warn("stopped early", "elapsed_seconds", res.ElapsedSeconds)
	}
	log.Info("done", "sent", res.Sent, "errors", res.Errors, "bytes", p.Bytes, "drift_pct", res.DriftPct,
		"worst_minute_drift_pct", res.WorstMinuteDriftPct, "max_lag_seconds", res.MaxLagSeconds)

	line, err := json.Marshal(summary{Protocol: *protocol, Target: *target, Devices: len(devices), Bytes: p.Bytes, Summary: res})
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, string(line))
	if *summaryOut != "" {
		if err := os.WriteFile(*summaryOut, append(line, '\n'), 0o644); err != nil {
			return fmt.Errorf("--summary-out: %w", err)
		}
	}
	return nil
}

// fromEnv reads a credential from the named variable. Errors name the variable, never a value.
func fromEnv(lookupEnv func(string) (string, bool), name, what string) (string, error) {
	if !envName.MatchString(name) {
		return "", fmt.Errorf("%q is not an environment variable name", name)
	}
	v, _ := lookupEnv(name)
	if v == "" {
		return "", fmt.Errorf("set the %s in $%s (it is never taken from a flag)", what, name)
	}
	return v, nil
}

// envIfUsed is the variable's name when the protocol uses it, else empty.
func envIfUsed(protocol, name string) string {
	if upload.NeedsLogin(protocol) {
		return name
	}
	return ""
}

func makeLogger(w io.Writer, level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: lvl}))
}
