# Changelog

All notable changes to `rcfg-sim` are documented here.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Breaking

- The `rcfg-sim@.service` unit now defaults `HOST_KEY` to `/opt/rcfg-sim/host-keys/<IP>.key`, and `make install` makes `/etc/rcfg-sim` `root:rcfgsim-ui` mode `2770`, so the device processes can no longer read it. Instances that kept their host key in `/etc/rcfg-sim` will generate a new one (and SSH clients will see a changed host key) unless you move it first.
- A relative `config_file` in a manifest is now relative to the manifest's own directory, not to the directory `rcfg-sim` runs from, so a manifest and its configs load from anywhere. Manifests with absolute paths, which `rcfg-sim-gen` writes for an absolute `--output-dir`, are unaffected.

#### Migration

Host keys, if any instance kept its key in `/etc/rcfg-sim`:

```bash
sudo install -d -m 0700 -o rcfgsim -g rcfgsim /opt/rcfg-sim/host-keys
for env in /etc/rcfg-sim/*.env; do
  ip=$(basename "$env" .env)
  key=$(sed -n 's/^HOST_KEY=//p' "$env"); key=${key:-/etc/rcfg-sim/ssh_host_rsa_key}
  case "$key" in /etc/rcfg-sim/*)
    [ -f "$key" ] || continue
    sudo install -m 0600 -o rcfgsim -g rcfgsim "$key" "/opt/rcfg-sim/host-keys/$ip.key"
    sudo sed -i "/^HOST_KEY=/d" "$env"
    echo "HOST_KEY=/opt/rcfg-sim/host-keys/$ip.key" | sudo tee -a "$env" >/dev/null ;;
  esac
done
sudo make install && sudo systemctl daemon-reload && sudo systemctl restart 'rcfg-sim@*'
```

Manifests with relative `config_file` paths that only worked from the directory `rcfg-sim` was started in (for example made with a relative `--output-dir`): make the paths absolute from that directory (the one-liner assumes no field contains a comma).

```bash
cd <the directory rcfg-sim was started from>
awk -F, -v OFS=, -v d="$PWD" 'NR>1 && $9 !~ /^\// {$9 = d "/" $9} 1' manifest.csv > manifest.abs.csv && mv manifest.abs.csv manifest.csv
```

### Added

- Device profiles (`hang`, `latency`, `refuse`, `disconnect`) give chosen devices the same misbehaviour on every run. Assign them to a share of the fleet with `--device-profiles` and `--profile-seed`, or pin one device with a new optional `profile` manifest column. See [Device profiles](README.md#device-profiles).
- `--fault-rates` sets a separate probability for each fault type, e.g. `auth_fail=0.02,disconnect_mid=0.005`.
- `--active-devices` limits how many devices accept sessions, and `--max-session` (default `5m`) sets how long a session may last.
- `--allow-empty` lets an instance with no devices in the manifest start and idle (health check and admin API up, no SSH listeners) instead of exiting. It is off by default, in the systemd unit too (`ALLOW_EMPTY=false`); `make setup` and the web UI turn it on for the instances they manage, so an instance a scenario leaves without devices no longer fails and restarts in a loop.
- The systemd unit passes the new flags through env variables, and every variable now falls back to the flag's default when left out.
- An optional admin API (`--admin-addr`, env `ADMIN_ADDR`) lets you change faults, profiles, delays and active devices at runtime and watch live activity. It has no authentication, so it only listens on a loopback address. See [Admin API](README.md#admin-api).
- New optional web UI, `rcfg-sim-ui`, with a single-user login, for controlling instances, setting up faults, regenerating the fleet, watching live traffic, building testbenches for enterprise IP, optical (TL1) or mixed fleets in a guided flow with a record of every run, running curated topology scenarios such as mesh-campus (add your own with `--scenarios-dir`), and listing every device with its status, a Test login and CSV or JSON export (also with `curl -u`). Install it with `make install-ui`; see [Web UI](README.md#web-ui), [Testbenches](README.md#testbenches), [Scenario packages](README.md#scenario-packages) and [Devices](README.md#devices).
- `rcfg-sim-gen --counts` generates exactly the devices you ask for per model instead of percentages, and `rcfg-sim-gen catalogue --json` lists the device families, models, their options and the drivers. `--distribution` output is unchanged. See [rcfg-sim-gen](README.md#rcfg-sim-gen).
- `sudo make setup` sets up a fresh host in one step: users, install, IP aliases, env files, a first build and the UI with a login, with metrics on loopback unless you set `METRICS_BIND`. See [One-step setup](README.md#one-step-setup).
- `make adopt-data` moves an existing install's configs and manifest into the versioned `data/` layout used by the Build screen.
- In the mesh-campus scenario, access-01 now answers `show mac address-table` and `show ip arp`, and its `show interfaces` and config list every port they use, all agreeing with its neighbours. See [mesh-campus](scenarios/mesh-campus/README.md).

### Changed

- Building from source now needs Go 1.26 or later.
- A `hang` device's session cap is extended by the length of its hang, so long hangs are no longer cut short.

### Security

- Go dependencies updated, including the SSH library (`golang.org/x/crypto` v0.62.0), fixing
  known SSH server vulnerabilities.

## [0.0.5] — 2026-09-27

### Breaking

- Ciena neighbour discovery now uses `RTRV-NE-LIST` with the real 6500 response format, replacing the invented `RTRV-NBR`. The metric label changes from `CmdTL1RtrvNbr` to `CmdTL1RtrvNeList`.
- rcfg-sim now refuses to start when the manifest names an unknown driver, instead of quietly serving it as Cisco IOS.

#### Migration

Send `RTRV-NE-LIST:<tid>:<ctag>;` instead of `RTRV-NBR` and update dashboards to `command="CmdTL1RtrvNeList"`. Fix any manifest `template` value the new startup error reports, or set it to `cisco_ios`.

### Added

- New Infinera DTN-X (`infinera-dtnx-tl1`) and Cisco ONS 15454 (`cisco-ons15454-tl1`) TL1 gateway models. Each uses its vendor's own neighbour-listing format, and Infinera splits long responses across pages the way real hardware does.
- `--commands-root DIR` lets a device answer any command from `DIR/<hostname>/<slug>.txt`, for `cisco_ios` and `junos` devices.
- New minimal Juniper `junos` driver for `show configuration` and `set cli` commands.
- New `scenarios/mesh-campus/` with three multi-vendor devices whose neighbour data agrees, for testing topology discovery.

### Changed

- `--rne-dual-home-pct` makes a share of remote NEs reachable through several gateways, as real optical networks are built. It defaults to 0, so output is unchanged unless you set it.

### Fixed

- TL1 `ACT-USER` now accepts quoted passwords.
- Fixed two integration tests that failed now and then: one on port collisions, one on a race.

## [0.0.4] — 2026-06-07

### Added

- New `ciena-6500-tl1-gne` model: a Ciena gateway node that relays `RTRV-*` commands to 2–5 remote nodes behind it, addressed by their TID.

## [0.0.3] — 2026-06-06

### Added

- Multi-vendor driver framework: the manifest `template` column now picks each device's CLI behaviour. Cisco output is unchanged.
- New Ciena 6500 TL1 model (`ciena-6500-tl1`) with `ACT-USER` login and the common `RTRV-*` commands.
- `--ssh-auth` (`password`, `driver`, `none`) controls whether devices ask for an SSH password, to match how real TL1 devices are reached.

### Changed

- Building from source now needs Go 1.24 or later.

## [0.0.2] — 2026-05-19

### Breaking

- Size buckets were renamed `small`/`medium`/`large`/`huge` → `sm`/`md`/`lg`/`xl`, which breaks existing `--distribution` strings and manifests.

#### Migration

```bash
rcfg-sim-gen --distribution "sm:40,md:40,lg:15,xl:5"   # was small:40,medium:40,large:15,huge:5
sed -i 's/,small$/,sm/; s/,medium$/,md/; s/,large$/,lg/; s/,huge$/,xl/' manifest.csv
```

### Added

- Five larger stress-test sizes, `2xl` to `6xl`, from about 6 MB to about 107 MB per config.

## [0.0.1] — 2026-04-21

### Added

- First public release: a Cisco IOS SSH simulator that serves 50,000+ devices from one host, plus a deterministic config generator, Prometheus metrics, fault injection and systemd deployment files.

[Unreleased]: https://github.com/rconfig/rconfig-sim/compare/v0.0.5...HEAD
[0.0.5]: https://github.com/rconfig/rconfig-sim/releases/tag/v0.0.5
[0.0.4]: https://github.com/rconfig/rconfig-sim/releases/tag/v0.0.4
[0.0.3]: https://github.com/rconfig/rconfig-sim/releases/tag/v0.0.3
[0.0.2]: https://github.com/rconfig/rconfig-sim/releases/tag/v0.0.2
[0.0.1]: https://github.com/rconfig/rconfig-sim/releases/tag/v0.0.1
