# EVPN Multi-Site Interconnect with Cisco Nexus 9000v

This example deploys two independent EVPN/VXLAN Fabrics (`az1` in AS `65001`, `az2` in AS `65002`) connected through four unmanaged FRR ISN routers, and interconnects them using `evpn.wireapi.dev/Interconnect`.

## Topology

- **AZ-1 (`az1`, AS `65001`, Site ID `1`, VIP `10.1.9.1/32`):** `spine-1`, `leaf-1` (+ `host-1` on `eth1/4`), `bgw-1a`, `bgw-1b`
- **AZ-2 (`az2`, AS `65002`, Site ID `2`, VIP `10.2.9.1/32`):** `spine-2`, `leaf-2` (+ `host-2` on `eth1/4`), `bgw-2a`, `bgw-2b`
- **ISN (unmanaged FRR `10.2.1`, OSPF Area 0):** `isn-1a`, `isn-1b`, `isn-2a`, `isn-2b`

## Deployment Order

1. Deploy the containerlab topology and wait for all 8 Nexus 9000v switches to boot (~10–15 minutes):
   ```bash
   containerlab deploy -t topology.clab.yml
   ```
   *(Update `kubernetes/01-fabrics/01-devices.yaml` endpoints if your operator reaches the switches via different management IPs or forwarded ports.)*

2. Apply both Fabrics and wait until both report `Ready=True`:
   ```bash
   kubectl apply -k kubernetes/01-fabrics
   kubectl get devices,fabrics -o wide
   ```

3. Apply the site-ID/VIP pools and both `Interconnect` resources:
   ```bash
   kubectl apply -k kubernetes/02-interconnect
   kubectl get interconnects,claims,bordergateways -o wide
   ```
   Wait for `interconnect-az1` and `interconnect-az2` to report `UnderlayConverged=True`, `OverlayConverged=True`, and `Ready=True` (NX-OS holds `Loopback9` down for the initial 300-second `delay-restore` timer).

4. Run declarative gNOI `Ping` probes (probes reference the predictable `az1-<device>-lo0` Interfaces created in step 2):
   ```bash
   kubectl apply -k kubernetes/03-probes
   kubectl get netprobe \
     -o custom-columns='NAME:.metadata.name,DEVICE:.spec.deviceRef.name,READY:.status.conditions[?(@.type=="Ready")].status,DESCRIPTION:.metadata.annotations.description'
   ```
   Expected results: the four `*-expect-true` probes report `True`, and `cross-az-leaf-underlay-isolation-expect-false` reports `False` (proving site underlays remain isolated).

5. *(Optional)* Stretch a pure Layer 2 tenant `Network` (VLAN `200`) across both AZs using only the leaf host-facing trunk ports (`leaf-1` and `leaf-2`, no BGW trunks):
   ```bash
   kubectl apply -k kubernetes/04-tenant-l2
   kubectl get network,networkattachment,evpninstance,evpninstanceconfig -l evpn.wireapi.dev/network=tenant-l2-demo -o wide
   ```
   `NetworkReconciler` detects that `tenant-l2-demo` spans `az1` and `az2` and automatically realizes `VLAN 200`, the shared bridged `EVPNInstance`, and `nx.cisco.wireapi.dev/EVPNInstanceConfig` (`multisiteIngressReplication: Enabled`) on all four Border Gateways (`bgw-1a`, `bgw-1b`, `bgw-2a`, `bgw-2b`) without creating any SVI. Verify on the switches:
   - On `bgw-1a`: `show nve vni` (shows the shared L2VNI with `MS-IR` enabled) and `show nve peers` (`10.2.9.1` `Up`).
   - On `leaf-1`: `show bgp l2vpn evpn route-type 2`, `show bgp l2vpn evpn route-type 3`, and `show l2route evpn mac all` (remote-site routes and MACs learned via the local Multi-Site VIP `10.1.9.1`).

6. *(Optional)* Stretch a Layer 3 `RoutingDomain` (`TENANT-L3`) and routed `Network` (VLAN `210`, anycast gateway `172.16.210.1/24`) across both AZs using only leaf host-facing trunk ports (no BGW ports):
   ```bash
   kubectl apply -k kubernetes/05-tenant-l3
   kubectl get routingdomain,vrf,evpninstance,bgp -l evpn.wireapi.dev/routing-domain=tenant-l3-demo -o wide
   kubectl get network,evpninstance,evpninstanceconfig -l evpn.wireapi.dev/network=tenant-l3-net -o wide
   ```
   `RoutingDomainReconciler` automatically realizes `VRF TENANT-L3`, the shared VLAN-less L3VNI (`vni <N> l3`), VRF BGP, and `nx.cisco.wireapi.dev/BGPConfig` (`advertiseL2vpnEvpn: true`) on `leaf-1`, `leaf-2`, and all four Border Gateways. `NetworkReconciler` verifies that `az1` and `az2` share the same `spec.vtep.anycastGateway.virtualMAC` and extends `VLAN 210` and the bridged L2VNI with `multisiteIngressReplication: Enabled` onto the BGWs while keeping the anycast gateway SVI on `leaf-1` and `leaf-2`. Verify on the switches:
   - On `bgw-1a`: `show nve vni` (shows both the shared L3VNI `l3` and L2VNI with `MS-IR`) and `show bgp l2vpn evpn route-type 5` (Type-5 routes re-originated across sites with `Loopback9` VIP `10.1.9.1` / `10.2.9.1`).
   - On `leaf-1`: `show ip route vrf TENANT-L3` and `show bgp l2vpn evpn route-type 5`.

## Known N9Kv Limitations

- **MTU:** Containerlab/clabernetes may create FRR veth interfaces with MTU `9500`, which exceeds NX-OS's maximum (`9216`). `topology.clab.yml` sets `eth1`/`eth2` to `1500` on startup to match `02-interconnects.yaml`.
- **Data plane:** Cisco Nexus 9000v (`10.6(4)`) validates the full EVPN Multi-Site **control plane** (OSPF DCI, `fabric-external` eBGP, `BorderGateway`, Type-2/Type-3/Type-5 route re-origination with `Loopback9` VIP, per-VNI `multisite ingress-replication`, and remote VIP `nve1` peers), but its virtual software data plane does not forward VLAN-less L3VNI (`vni N l3`) or cross-AZ Multi-Site VXLAN packets. Cross-AZ tenant data-plane forwarding requires physical Nexus 9300 hardware.
