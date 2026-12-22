// rcfg-sim-trap sends SNMPv2c traps to one receiver at a steady rate for a fixed
// time, then prints a JSON summary of how close it held the rate.
//
// The community is read from an environment variable, never from a flag, and is
// never logged or written to the summary.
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
	"github.com/rcfg-sim/rcfg-sim/internal/trapgen"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.LookupEnv, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "rcfg-sim-trap: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, lookupEnv func(string) (string, bool), stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("rcfg-sim-trap", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		target       = fs.String("target", "", "receiver host:port, e.g. 192.0.2.10:162 (required)")
		rate         = fs.Float64("rate", 0, "traps per second (required)")
		burst        = fs.Int("burst", 1, "traps sent back to back on each tick")
		duration     = fs.Duration("duration", 0, "how long to send, e.g. 30m (required)")
		trapOID      = fs.String("trap-oid", trapgen.LinkDownOID, "snmpTrapOID.0 of every trap (default linkDown)")
		seqOID       = fs.String("seq-oid", "", "optional OID for a Counter32 varbind rising by 1 per trap, so a receiver can count exactly what arrived")
		sourceIPs    = fs.String("source-ips", "", "comma-separated local IPs to send from, in turn (empty = the OS picks)")
		communityEnv = fs.String("community-env", "RCFG_SIM_TRAP_COMMUNITY", "environment variable holding the v2c community")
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
	if *target == "" {
		return errors.New("--target is required")
	}
	sched := pace.Schedule{Rate: *rate, Burst: *burst, Duration: *duration}
	if err := sched.Validate(); err != nil {
		return fmt.Errorf("--rate, --burst, --duration: %w", err)
	}
	if !envName.MatchString(*communityEnv) {
		return fmt.Errorf("--community-env %q is not an environment variable name", *communityEnv)
	}
	community, _ := lookupEnv(*communityEnv)
	if community == "" {
		return fmt.Errorf("set the community in $%s (it is never taken from a flag)", *communityEnv)
	}
	sources, err := trapgen.ParseSources(*sourceIPs)
	if err != nil {
		return fmt.Errorf("--source-ips: %w", err)
	}

	sender, err := trapgen.New(trapgen.Config{Target: *target, Community: community, Sources: sources, TrapOID: *trapOID, SeqOID: *seqOID})
	if err != nil {
		return err
	}
	defer sender.Close()

	log := makeLogger(stderr, *logLevel)
	var onTick pace.TickFunc
	if *metricsAddr != "" {
		m := trapgen.NewMetrics(*rate)
		mux := http.NewServeMux()
		mux.Handle("/metrics", m.Handler())
		srv := &http.Server{Addr: *metricsAddr, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		go func() {
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Error("metrics listener failed", "addr", *metricsAddr, "err", err)
			}
		}()
		defer srv.Close()
		onTick = m.Tick
	}

	log.Info("sending traps", "target", *target, "rate", *rate, "burst", *burst, "duration", duration.String(),
		"interval", sched.Interval().String(), "sources", sources, "trap_oid", *trapOID, "seq_oid", *seqOID,
		"community_env", *communityEnv, "metrics_addr", *metricsAddr)
	summary := pace.Run(ctx, pace.RealClock{}, sched, sender.Send, onTick)
	if ctx.Err() != nil {
		log.Warn("stopped early", "elapsed_seconds", summary.ElapsedSeconds)
	}
	log.Info("done", "sent", summary.Sent, "errors", summary.Errors, "drift_pct", summary.DriftPct,
		"worst_minute_drift_pct", summary.WorstMinuteDriftPct, "max_lag_seconds", summary.MaxLagSeconds)

	line, err := json.Marshal(summary)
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
