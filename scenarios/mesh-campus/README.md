# mesh-campus scenario

A small multi-vendor campus for the rConfig Mesh (LLDP/CDP) prototype. Every link is written so both ends agree.

| Device | OS | Driver | Port | Chassis / base MAC | Mgmt IP (advertised) |
| --- | --- | --- | --- | --- | --- |
| core-01 | Arista EOS 4.31 | cisco_ios | 12700 | 5254.00aa.0101 (Management1) | 10.20.0.1 |
| dist-01 | Junos 22.4 | junos | 12701 | 2c:6b:f5:aa:02:01 (fxp0) | 10.20.0.2 |
| access-01 | IOS 15.2 (C2960X) | cisco_ios | 12702 | 7c95.f3aa.0300 (Vlan1) | 10.20.0.3 |

Links:

| A side | B side | Protocol | Expected in Mesh |
| --- | --- | --- | --- |
| core-01 Ethernet1 | dist-01 ge-0/0/0 | LLDP | bidirectional |
| core-01 Ethernet2 | access-01 GigabitEthernet0/1 | LLDP | bidirectional (tests Et2 and Gi0/1 short names) |
| access-01 GigabitEthernet0/24 | ap-lobby-01 (not in rConfig) | LLDP | unknown device, unidirectional |
| access-01 GigabitEthernet0/2 | router1 GigabitEthernet2 (real lab CSR) | CDP | one-sided, the real CSR never sees the sim |

Chassis IDs match a MAC in each device's `show interfaces`, so Mesh should resolve identities by MAC.

access-01 also answers `show mac address-table` and `show ip arp`, and both agree with its neighbours:

- The MAC table holds 20 entries: three CPU entries, six MACs learned on the Gi0/1 uplink (core-01's `5254.00aa.0101` among them), ap-lobby-01's `00a2.eeb1.5c10` on Gi0/24, and ten endpoints on Gi0/3 to Gi0/12, five in VLAN 10 and five in VLAN 20.
- The ARP table holds 5 Vlan1 entries: the gateway core-01 (10.20.0.1), dist-01 (10.20.0.2), access-01 itself (10.20.0.3) and two hosts (10.20.0.10 and 10.20.0.11). Each MAC is also in the MAC table on Gi0/1.
- ap-lobby-01 (10.20.10.50) is not in the ARP table, because access-01 has no address in its subnet.
- `show interfaces` lists Vlan1, Gi0/2 (router1) and every port the MAC table uses (Gi0/1, Gi0/3 to Gi0/12 and Gi0/24), each with a description, as the config does. Two descriptions are wrong on purpose, for a Mesh check: Gi0/7 says `spare` but has an endpoint on it, and Gi0/11 says `AP meeting room` but has an ordinary endpoint and no LLDP neighbour.

## Run

The manifest `ip` column holds the address rConfig reaches the sim on (checked in as `10.1.1.2`); adjust it for your host. The `config_file` paths are relative to the manifest, so the folder can live anywhere. Then:

```
rcfg-sim --manifest scenarios/mesh-campus/manifest.csv --listen-ip <SIM_IP> --port-start 12700 --port-count 3 --commands-root scenarios/mesh-campus/commands
```

For the full walkthrough (starting the sim, adding the devices to rConfig, collecting, expected links, pitfalls and troubleshooting), see the [playbook](PLAYBOOK.md).

## Run from the web UI

This folder is also a scenario package: `scenario.json` describes it for `rcfg-sim-ui`, which ships it built in. Start the shipped testbench *Topology: mesh campus*, or open it on the Scenarios screen (topology diagram, devices) and create your own testbench from it. The UI installs it as a build, moves the three devices onto the first instance (ports from its `PORT_START`, hostnames kept), turns on the command files, accepts any password, and stops the instances it does not need. See [Scenario packages](../../README.md#scenario-packages).

The `TestMeshCampus_CommandFiles` integration test serves this scenario on loopback and checks every command file byte for byte.
