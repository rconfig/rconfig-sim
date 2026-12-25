package sshsrv

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rcfg-sim/rcfg-sim/internal/configs"
	"github.com/rcfg-sim/rcfg-sim/internal/volatile"
)

// setupVolatile picks the devices that carry a volatile line (--volatile-line)
// and keeps this listener's share. Every instance ranks the whole manifest, so
// the chosen set is the same however the fleet is split across listeners. It
// logs "volatile: off" when the feature is not set.
func (s *Server) setupVolatile(devs []*configs.Device) error {
	spec := s.cfg.Volatile
	if !spec.Enabled() {
		s.logger.Info("volatile: off")
		return nil
	}
	if err := spec.Validate(); err != nil {
		return err
	}
	eligible, err := configs.ReadHostnames(s.cfg.ManifestPath, volatile.Eligible)
	if err != nil {
		return fmt.Errorf("volatile: %w", err)
	}
	chosen, err := volatile.Pick(eligible, spec.Seed, spec.Count)
	if err != nil {
		s.logger.Error("volatile: not enough devices can carry the line", "want", spec.Count, "eligible", len(eligible))
		return err
	}
	s.volatiles = volatile.Build(devs, chosen, spec.Line, volatile.StartOffset())
	s.metrics.EnableVolatile(len(s.volatiles))

	var hosts []string
	for _, d := range devs {
		if _, ok := s.volatiles[d.Port]; ok {
			hosts = append(hosts, d.Hostname)
		}
	}
	sort.Strings(hosts)
	logged := hosts
	if len(logged) > maxLoggedProfileHosts {
		logged = logged[:maxLoggedProfileHosts]
	}
	s.logger.Info("volatile line active",
		"line", spec.Line,
		"seed", spec.Seed,
		"fleet_devices", spec.Count,
		"devices", len(hosts),
		"hostnames", strings.Join(logged, ","),
		"hostnames_truncated", len(hosts) > len(logged),
	)
	return nil
}
