# mesh-campus scenario

A small multi-vendor campus for the rConfig Mesh (LLDP/CDP) prototype. Every link is written so both ends agree.

| Device | OS | Driver | Port | Chassis / base MAC | Mgmt IP (advertised) |
| --- | --- | --- | --- | --- | --- |
| core-01 | Arista EOS 4.31 | cisco_ios | 12700 | 5254.00aa.0101 (Management1) | 10.20.0.1 |
| dist-01 | Junos 22.4 | junos | 12701 | 2c:6b:f5:aa:02:01 (fxp0) | 10.20.0.2 |
| access-01 | IOS 15.2 (C2960X) | cisco_ios | 12702 | 7c95.f3aa.0300 (Vlan1) | 10.20.0.3 |
| nx-01 | NX-OS 9.3 (N9K) | cisco_ios | 12703 | 5254.00cc.0400 (mgmt0) | 10.20.0.204 |
| xr-01 | IOS XR 7.5 | cisco_ios | 12704 | 5254.00dd.0500 (MgmtEth0/RP0/CPU0/0) | 10.20.0.205 |
| asa-01 | ASA 9.16 | cisco_ios | 12705 | 5254.00ee.0611 (inside) | 10.20.0.206 (inside, not advertised) |
| smb-01 | Cisco CBS350 | cisco_ios | 12706 | 52:54:00:ff:07:00 | 10.20.0.207 |

Links:

| A side | B side | Protocol | Expected in Mesh |
| --- | --- | --- | --- |
| core-01 Ethernet1 | dist-01 ge-0/0/0 | LLDP | bidirectional |
| core-01 Ethernet2 | access-01 GigabitEthernet0/1 | LLDP | bidirectional (tests Et2 and Gi0/1 short names) |
| core-01 Ethernet3 | nx-01 Ethernet1/1 | LLDP | bidirectional |
| nx-01 Ethernet1/2 | xr-01 GigabitEthernet0/0/0/0 | LLDP and CDP | bidirectional |
| nx-01 Ethernet1/4 | smb-01 gi1/0/1 | LLDP and CDP | bidirectional |
| nx-01 Ethernet1/3 | asa-01 GigabitEthernet0/1 | none | no link: an ASA has no LLDP or CDP. nx-01's MAC table has its MAC on Eth1/3 |
| access-01 GigabitEthernet0/24 | ap-lobby-01 (not in rConfig) | LLDP | unknown device, unidirectional |
| access-01 GigabitEthernet0/2 | router1 GigabitEthernet2 (real lab CSR) | CDP | one-sided, the real CSR never sees the sim |

Chassis IDs match a MAC in each device's `show interfaces`, so Mesh should resolve identities by MAC. smb-01 is the exception: its interface command prints no MACs, so it is known by its name and its management address.

access-01 also answers `show mac address-table` and `show ip arp`, and both agree with its neighbours:

- The MAC table holds 20 entries: three CPU entries, six MACs learned on the Gi0/1 uplink (core-01's `5254.00aa.0101` among them), ap-lobby-01's `00a2.eeb1.5c10` on Gi0/24, and ten endpoints on Gi0/3 to Gi0/12, five in VLAN 10 and five in VLAN 20.
- The ARP table holds 5 Vlan1 entries: the gateway core-01 (10.20.0.1), dist-01 (10.20.0.2), access-01 itself (10.20.0.3) and two hosts (10.20.0.10 and 10.20.0.11). Each MAC is also in the MAC table on Gi0/1.
- ap-lobby-01 (10.20.10.50) is not in the ARP table, because access-01 has no address in its subnet.
- `show interfaces` lists Vlan1, Gi0/2 (router1) and every port the MAC table uses (Gi0/1, Gi0/3 to Gi0/12 and Gi0/24), each with a description, as the config does. Two descriptions are wrong on purpose, for a Mesh check: Gi0/7 says `spare` but has an endpoint on it, and Gi0/11 says `AP meeting room` but has an ordinary endpoint and no LLDP neighbour.

core-01 also answers `show mac address-table` and `show ip arp`, and both agree with its neighbours:

- The MAC table holds 21 entries: dist-01 on Et1, access-01 and the endpoints behind it on Et2, nx-01 and the three devices behind it on Et3, and four hosts on Et4, among them 10.20.0.10 and 10.20.0.11. Ethernet4 goes to a virtual machine host that sends no LLDP, so it is the edge port those hosts are on: access-01 and dist-01 only see them through their uplinks.
- A multicast table with one entry and a total of its own follows, as EOS prints it. A parser must not read it as part of the first.
- The ARP table holds the 8 other devices of the management subnet on Management1, where core-01 has its address.
- Both are written by hand in the shape Arista documents. They prove the session, not the format.

dist-01 also answers `show ethernet-switching table` (the ELS layout) and `show arp no-resolve`, and both agree with its neighbours:

- The MAC table holds 4 entries in VLAN `default`, all learned on ge-0/0/0.0, its only link up: core-01, access-01 and the two hosts (10.20.0.10 and 10.20.0.11).
- The ARP table holds the same 4 devices on fxp0.0, where dist-01 has its address.
- Both are written by hand in the shape Juniper documents. They prove the session, not the format.

nx-01, xr-01, asa-01 and smb-01 answer the commands their rConfig drivers send, written by hand in the shape Cisco documents. They prove the session, not the format:

- nx-01: `show lldp neighbors detail`, `show cdp neighbors detail`, `show interface`, `show mac address-table` (one supervisor entry and 11 learned) and `show ip arp vrf all`.
- xr-01: `show lldp neighbors detail`, `show cdp neighbors detail`, `show interfaces` and `show arp`.
- asa-01: `show interface` and `show arp`. It has no neighbour command.
- smb-01: `show lldp neighbors`, `show cdp neighbors detail`, `show interfaces status`, `show mac address-table` (port 0 is the switch itself) and `show arp`.

Two things the simulator cannot show. It speaks SSH only, and rConfig's Cisco SMB driver uses Telnet, so smb-01's files can be read but its session cannot be proved. It also gives all four an IOS prompt (`nx-01#`), where a real IOS XR router prints `RP/0/RSP0/CPU0:xr-01#`. Cisco WLC is not in the scenario: the simulator cannot print its prompt, and rConfig has no Mesh commands for it yet.

## Run

The manifest `ip` column holds the address rConfig reaches the sim on (checked in as `10.1.1.2`), and `config_file` paths are absolute. Adjust both for your host, then:

```
rcfg-sim --manifest scenarios/mesh-campus/manifest.csv --listen-ip <SIM_IP> --port-start 12700 --port-count 7 --commands-root scenarios/mesh-campus/commands
```

For the full walkthrough (starting the sim, adding the devices to rConfig, collecting, expected links, pitfalls and troubleshooting), see the [playbook](PLAYBOOK.md).

The `TestMeshCampus_CommandFiles` integration test serves this scenario on loopback and checks every command file byte for byte.
