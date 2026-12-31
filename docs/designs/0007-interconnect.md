# 0007: EVPN Multi-Site Interconnect (`evpn.wireapi.dev/Interconnect`)

- **Status:** Proposed
- **Date:** 2026-12-29
- **Authors:** @network-operator-maintainers

## Summary

Introduce a vendor-neutral `Interconnect` custom resource (`evpn.wireapi.dev/v1alpha1`, short name `evic`) to orchestrate EVPN Multi-Site Border Gateways across Fabrics. Each `Interconnect` coordinates site-wide Multi-Site configuration across its member devices, keeps `Device` objects read-only, and reserves one site identifier per Fabric using a label-held pool `Claim`.

## Motivation

Connecting EVPN Fabrics across sites requires coordinating configuration across multiple Border Gateway devices per site: a unique site identifier, a shared anycast VTEP address, Data Center Interconnect (DCI) underlay routing, inter-site EVPN peering, and site-level tracking.

Managing these stanzas individually per device is error-prone and duplicates addressing across manifests. A single, vendor-neutral `Interconnect` resource gives operators one place to declare a site's DCI ports and peering policy while delegating device-specific realization to each device's provider.

## Goals

- Provide a single, vendor-neutral `Interconnect` resource per Fabric that orchestrates a site's Border Gateway devices.
- Realize vendor-specific behavior per member device provider without exposing vendor knobs in the v1 API.
- Guarantee one-`Interconnect`-per-Fabric exclusivity, including during foreground cascading deletion.
- Keep `Device` objects strictly read-only.
- Provide a single place (`spec.interfaceRefs`) to declare DCI port IPv4 addresses and optional MTUs without duplicating them on separate `Interface` manifests.
- Support both fixed and ASN-derived Fabric route-target strategies when all participating Fabrics use the same strategy.

## Non-Goals

- Configuring unmanaged external interconnect (ISN) routers.
- Selective per-VNI extension on Border Gateways (deferred to a follow-up).
- BGP DCI underlays, ISIS Fabric underlays for Border Gateways, cross-cluster/namespace discovery, and watch-filtered managers in v1.
- Vendor-specific API overrides in v1 (to be added additively via `spec.providerConfigRef` per ADR `0002` and ADR `0006` when needed).
- Moving Border Gateway devices between Fabrics while managed by an `Interconnect`.

## Decision

### 1. API Placement and Vendor Neutrality

- `Interconnect` lives in `evpn.wireapi.dev/v1alpha1` (short name `evic`) and is reconciled alongside `Fabric` and the other EVPN orchestrators.
- The API expresses only vendor-neutral intent: DCI ports and addresses, underlay/overlay protocols, remote peer selection, and pool references.
- Device-specific realization is chosen per member `Device` provider; unsupported providers are rejected cleanly in status conditions.

### 2. Ownership Model and ADR 0005 Deviation

- Owned configuration bricks carry a **controller** owner reference to the `Interconnect`, matching `RoutingDomain` and `NetworkAttachment`. Children are discovered via the `evpn.wireapi.dev/interconnect` label and verified against their controller owner reference.
- **Deviation from ADR 0005:** Because brick controllers skip adding a `Device` owner reference when a controller owner reference is already present, `Interconnect`-owned bricks carry no `Device` owner reference; deleting a `Device` neither cascades to nor blocks on them.
  - *Mitigation:* Any member `Device` marked for deletion puts the `Interconnect` into a waiting state so no new bricks are created or patched for it. Operators must delete the `Interconnect` before its `Fabric` and member `Device`s while devices remain reachable.
- **Fabric convergence isolation:** `Interconnect` bricks and addressed DCI ports do not carry the `evpn.wireapi.dev/fabric` label, keeping DCI routing and peering resources out of `Fabric` convergence counts. The site-ID `Claim` is the sole exception, solely to record its Fabric binding.

### 3. Site Exclusivity and Pool Claims

- **Site lock:** Before creating any bricks, the controller atomically creates a pool `Claim` named `<fabric>-site-id` labeled with both the `Interconnect` and `Fabric` names. Competing `Interconnect`s targeting the same Fabric see the existing holder and report a conflict without creating any resources.
- **Shared anycast address:** A second `Claim` named `<interconnect>-anycast-vip` allocates the shared `/32` VIP used by member devices when required by their provider.
- **Claims are excluded from garbage collection:** Neither `Claim` carries an `Interconnect` owner reference or finalizer. Because the pool controller also owns every `Claim`, foreground deletion could otherwise strip the `Interconnect`'s owner reference or trigger premature release while bricks are still cleaning up. Instead, finalization deletes both `Claim`s explicitly (VIP first, site lock last) only after all owned bricks are removed.
- **Pre-provisioning and `Retain` rebinding:** Predictable `Claim` names allow operators to pre-provision a specific site ID or VIP. Because pools clear `claimRef` on release, rebinding a retained allocation requires waiting for the old `Claim` to finish deleting, restoring `claimRef.name` and the binding annotation on the retained allocation, and then recreating the `Interconnect`.

### 4. Read-Only Devices and DCI Port Addressing

- `Device` objects are never modified (`get;list;watch` RBAC only).
- Operators create a plain physical `Interface` for each DCI port and reference it in `spec.interfaceRefs` with its IPv4 prefix and optional MTU.
- The controller atomically patches the IPv4 address, optional MTU, and the controller-managed `evpn.wireapi.dev/interconnect` label onto the user's `Interface` (skipping writes when unchanged and adopting an identical pre-existing address). Ports that are switchports, unnumbered, already claimed by another `Interconnect`, matched by the `Fabric`'s underlay selector, or carrying a different IPv4 address are rejected.
- **Operator contract:** While a DCI port is managed by an `Interconnect`, users and GitOps tools must not manage its IPv4 address, manage its MTU when set by the `Interconnect`, or remove/modify the `evpn.wireapi.dev/interconnect` label.
- **Clean release:** Stale-resource pruning and DCI port release run at the end of reconciliation after all phases succeed (so removed ports or members are released once remaining member prerequisites resolve). When a port is removed from `spec.interfaceRefs` or the `Interconnect` is deleted, the controller removes the IPv4 address and `evpn.wireapi.dev/interconnect` label once no routing or gateway brick still references it. The `Interface` object and its MTU remain intact.

### 5. Routing, Route Targets, and Convergence

- **Underlay loopback enrollment:** `Fabric` gains an opt-in `spec.underlay.loopbackSelector` that passively enrolls matching, non-terminating `Loopback` interfaces with IPv4 addresses into the Fabric underlay without mutating them. The `Interconnect`'s DCI `OSPF` instance runs on the DCI links and redistributes each member's router-ID loopback (`lo0`, for inter-AZ eBGP EVPN sessions), local VTEP loopback (`lo1`, required by NX-OS Anycast BGW Type-3 IMET BUM ingress replication), and shared anycast VIP (`lo9`, used for Type-2/Type-5 unicast without `dci-advertise-pip`) via direct-route redistribution.
- **Parallel links:** `OSPF` neighbor status uses an atomic, deterministically sorted list so parallel DCI or underlay links sharing a remote router ID do not collide.
- **Route-target alignment and per-remote isolation:** All participating Fabrics must use the same route-target allocation strategy (and value when using a fixed global administrator), unique iBGP ASNs, and the same site-ID pool. Misconfigured or unresolved remote `Interconnect`s are excluded individually (carrying over their existing peers) without blocking healthy remotes. A VNI-pool mismatch emits a warning event without blocking Layer 1 peering.
- **Truthful convergence:** `UnderlayConverged` and `OverlayConverged` are computed only from freshly reconciled bricks whose observed status matches their current generation; `Ready` rolls up both.

### 6. Vendor-specific configuration

The v1 implementation supports Cisco NX-OS Border Gateways (2..6 members per Fabric, OSPF Fabric underlay, no `anycastVTEP` on the hosting Fabric, and no `VPCDomain` on member devices):

- **Border Gateway brick:** Each member receives an `nx.cisco.wireapi.dev/BorderGateway` resource with fixed defaults (`delayRestoreTime: 300s`, storm-control `60`/`70`/`95` for broadcast/multicast/unicast), `Loopback9` as the shared anycast VIP source interface, Fabric-uplink and DCI-link tracking, and `FabricExternal` peer types.
- **Route-target ASN rewrite:** When participating Fabrics use `ASNDerived` route targets, inter-site `BGPPeer` resources reference a shared `nx.cisco.wireapi.dev/BGPPeerConfig` enabling `rewriteRouteTargetASN`. Under `FixedGlobalAdministrator`, no `BGPPeerConfig` is created.
- **eBGP multihop:** Inter-site sessions default to TTL `5` (overridable via `spec.dci.overlay.bgp.ttl`) to accommodate multi-hop ISN paths.
- **Brick preconditions and coexistence:** The NX-OS `BorderGateway` provider waits (`FailedPrecondition`) until `nve1` and all referenced BGP peers exist on the device. Because both `BGPPeer` and `BorderGateway` touch the default-VRF BGP peer entry on NX-OS, `BGPPeer` reconciliation preserves the peer-type leaf set by `BorderGateway` in the default VRF only. Moving `peerType` into `nx.cisco.wireapi.dev/BGPPeerConfig` is tracked as future cleanup.

### 7. Layer 2 Stretched Networks (BGW-Side Extension)

The Layer 2 segment of any `Network` resource (pure Layer 2 or routed) is extended across Border Gateways automatically when its non-terminating `NetworkAttachment`s resolve to more than one `Fabric` and at least one involved `Fabric` has an active `Interconnect`:

- **Implicit trigger:** Selective VNI extension requires no new API field. Single-Fabric `Network`s never touch BGWs. Multi-Fabric `Network`s whose Fabrics have no active `Interconnect` (for example, Multi-Pod topologies without BGWs) remain unaffected.
- **Same VLAN ID across sites:** All non-terminating `NetworkAttachment`s of a stretched `Network` must declare the same VLAN encapsulation ID, which is also realized on each participating BGW. Mismatched VLAN IDs report `Ready=False` (`EncapsulationConflict`) without mutating BGWs; collisions with an existing VLAN or VNI on a BGW report `Ready=False` (`ResourceConflict`).
- **Anycast gateway consistency for routed Networks:** When a stretched `Network` references a `RoutingDomain` (`spec.routingDomainRef != nil`), all attached `Fabric`s must declare the same `spec.vtep.anycastGateway.virtualMAC` (case-insensitively, or leave it unset on every Fabric). Mismatches report `Ready=False` (`FabricConflict`) without mutating BGWs so cross-site host mobility keeps a consistent distributed gateway MAC. Gateway IP and SVI MTU are already uniform by construction (`Network.spec.ipv4` and fixed MTU `9000`).
- **`Network` ownership:** `NetworkReconciler` owns the BGW-side `VLAN`, bridged `EVPNInstance`, and `nx.cisco.wireapi.dev/EVPNInstanceConfig` bricks (`network-<hash(network, device)>-{vlan,evi}`), discovered via `evpn.wireapi.dev/network` and verified with `metav1.IsControlledBy`. Because extension is a per-`Network` property while `NetworkAttachment`s are per site, owning BGW bricks on `Network` avoids cross-attachment conflicts and reuses `NetworkReconciler.finalize()`'s VNI `Claim` release gate.
- **Route targets:** Extended L2VNIs use each Fabric's existing route-target allocation strategy (`FixedGlobalAdministrator` or `ASNDerived`, introduced in `fd896d5e`), superseding ADR 0448's `0:<VNI>` convention. All participating Fabrics must use the same strategy as enforced by `Interconnect`.
- **BUM traffic:** Each `Fabric` retains its intra-AZ PIM multicast BUM domain unchanged. On Cisco NX-OS BGW members, `NetworkReconciler` creates an owned `nx.cisco.wireapi.dev/EVPNInstanceConfig` with `multisiteIngressReplication: Enabled` and references it from each BGW's bridged `EVPNInstance`.
- **BGW set consistency and joining:** Every involved `Fabric` must have a `Ready` `Interconnect` before BGW bricks are realized. Every member `Device` of each participating `Interconnect` receives the same extended VLAN and L2VNI; a newly joining BGW member receives all extended `Network`s automatically via the `Interconnect` watch.
- **L2-only BGW realization:** BGW members receive only `VLAN`, bridged `EVPNInstance`, and `EVPNInstanceConfig` — no tenant-facing host ports, no SVI (`RoutedVLAN`), no `DHCPRelay`, and no `SuppressARP` override (the distributed anycast gateway SVI remains on the leaf VTEPs for symmetric IRB). When a `Network` shrinks back to one `Fabric`, loses its active `Interconnect`s, or is deleted, `EVPNInstance`s are removed before their `VLAN`s and `EVPNInstanceConfig`s, and before the shared VNI `Claim` is released.
- **Scale:** The Cisco NX-OS verified Anycast BGW (VIP-only, no-PIP) limit of 3,900 L2VNIs per BGW node is documented rather than enforced by the controller.

### 8. Stretched Layer 3 RoutingDomains (Port-Free BGW Extension)

`RoutingDomain` resources whose attached `Network`s span more than one `Fabric` are extended port-free onto participating Border Gateways so BGWs re-originate EVPN Type-5 routes across sites:

- **Implicit trigger:** When the attachment `Device`s of a `RoutingDomain` resolve to more than one `Fabric`, `RoutingDomainReconciler` adds the active member `Device`s of each involved `Fabric`'s bound `Interconnect` into its target device set. Single-Fabric `RoutingDomain`s and multi-Fabric `RoutingDomain`s on Fabrics without an `Interconnect` never touch BGWs.
- **Active-Interconnect gating:** Unlike `Network`'s `Ready` gate in §7, `RoutingDomain` gates per Fabric on a non-terminating `Interconnect` that holds its `<fabric>-site-id` `Claim` without requiring `Interconnect` `Ready=True`. A transiently down inter-AZ BGP session in one site therefore does not block provisioning new `RoutingDomain`s across other sites, and a `Fabric` without an active `Interconnect` is skipped without stalling realization on the remaining Fabrics.
- **Port-free realization and VLAN-less L3VNI:** BGW members require no tenant-facing ports or `NetworkAttachment`s. `RoutingDomainReconciler` reuses its existing per-device `routing-<hash(rd, device)>-*` pipeline on every BGW member, creating the `VRF`, VLAN-less routed `EVPNInstance` (`Type: Routed`, `vni <N> l3`), `RoutingPolicy`, VRF-scoped `BGP`, and (on Cisco NX-OS) `nx.cisco.wireapi.dev/BGPConfig` with `advertiseL2vpnEvpn: true`. If a BGW is also selected by a `NetworkAttachment`, the shared device map deduplicates it with identical brick names.
- **Route targets and `ASNDerived`:** Each BGW member's `VRF` route target is derived from its own `Fabric`'s route-target allocation strategy (`FixedGlobalAdministrator` or `ASNDerived`). Under `ASNDerived`, the inter-AZ `BGPPeerConfig`'s `rewrite-evpn-rt-asn` aligns Type-5 route targets across sites.
- **Membership tracking and teardown:** BGW members are counted in `status.deviceCount` (`Total` and `Realized`), and `RoutingDomainReconciler` watches `Interconnect`s, site `Claim`s, DCI `Interface`s, `Device`s, and default-VRF `BGP`s. Shrinking back to one `Fabric`, removing a BGW member, or deleting an `Interconnect` prunes `BGP` and `EVPNInstance` before `VRF`, `RoutingPolicy`, and `BGPConfig`; deleting the `RoutingDomain` retains the shared VNI `Claim` until every `VRF` is gone.
- **Hardware verification gate:** Cisco Nexus 9000v (`10.6(4)`) validates the full Multi-Site Type-5 control plane (`vrf`, `vni N l3`, `advertise l2vpn evpn`, remote VIP NVE peers, and Type-5 re-origination via `Loopback9`), but its software data plane does not forward VLAN-less L3VNI or cross-AZ Multi-Site VXLAN traffic. Cross-AZ tenant data-plane forwarding with VLAN-less L3VNI must be validated on physical Nexus 9300 hardware before finalizing the L3VNI mode; if hardware requires classic VLAN-backed L3VNIs on BGWs, that decision will be revisited additively.

## Consequences

- Clear ownership boundaries between user-managed `Device`/`Interface` objects, `Fabric`-managed intra-site bricks, and `Interconnect`-managed DCI/gateway bricks.
- Force-removing an `Interconnect`'s finalizer skips DCI port release and leaves its two label-held `Claim`s behind until deleted manually or with their pool.
- Out-of-order `Device` deletion requires restoring the `Device` or manually removing stuck brick finalizers after device cleanup.

## Alternatives Considered

- **Plain (non-controller) owner references on bricks:** Rejected to stay consistent with `RoutingDomain` and `NetworkAttachment`, and because `Claim`s must have no `Interconnect` owner reference at all under foreground garbage collection.
- **Writing labels onto `Device` objects:** Rejected to keep `Device` objects read-only across all orchestrators.
- **Managing DCI port IPv4 addresses on separate `Interface` manifests:** Rejected because point-to-point DCI ranges are agreed with the external DCI/ISN owners and keeping them in `Interconnect.spec.interfaceRefs` avoids splitting that coordination across separate `Interface` and `Interconnect` resources.
- **Controller-created DCI `Interface` objects:** Rejected because physical port inventory, admin state, and descriptions belong to the device owner.
