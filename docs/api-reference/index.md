# API Reference

## Packages
- [evpn.wireapi.dev/v1alpha1](#evpn-wireapi-dev-v1alpha1)
- [nx.cisco.wireapi.dev/v1alpha1](#nx-cisco-wireapi-dev-v1alpha1)
- [overlay.wireapi.dev/v1alpha1](#overlay-wireapi-dev-v1alpha1)
- [pool.wireapi.dev/v1alpha1](#pool-wireapi-dev-v1alpha1)
- [wireapi.dev/v1alpha1](#wireapi-dev-v1alpha1)
- [xe.cisco.wireapi.dev/v1alpha1](#xe-cisco-wireapi-dev-v1alpha1)
- [xr.cisco.wireapi.dev/v1alpha1](#xr-cisco-wireapi-dev-v1alpha1)


## evpn.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the evpn.wireapi.dev v1alpha1 API group.

### Resource Types
- [Fabric](#fabric)
- [Interconnect](#interconnect)



#### AnycastRendezvousPoint



AnycastRendezvousPoint defines an anycast PIM rendezvous point group.



_Appears in:_
- [FabricPIMSpec](#fabricpimspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is a unique identifier for this rendezvous point group within the fabric. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `multicastGroups` _[IPPrefix](#ipprefix) array_ | multicastGroups lists the multicast group address ranges served by this<br />rendezvous point. Each entry must be a valid IPv4 multicast CIDR prefix. |  | Format: cidr <br />MinItems: 1 <br />Type: string <br />Required: \{\} <br /> |
| `deviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | deviceSelector identifies which devices are configured as rendezvous points<br />in this group. |  | Required: \{\} <br /> |
| `clientDeviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | clientDeviceSelector identifies the devices that register with the rendezvous<br />points in this group. |  | Required: \{\} <br /> |


#### BUMType

_Underlying type:_ _string_

BUMType is the mechanism used to handle BUM (Broadcast, Unknown unicast,
Multicast) traffic in the fabric.

_Validation:_
- Enum: [Multicast]

_Appears in:_
- [FabricBUMSpec](#fabricbumspec)

| Field | Description |
| --- | --- |
| `Multicast` | BUMTypeMulticast uses PIM sparse mode for BUM traffic forwarding.<br /> |


#### Fabric



Fabric is the Schema for the fabrics API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `evpn.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Fabric` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[FabricSpec](#fabricspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[FabricStatus](#fabricstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### FabricAnycastGatewaySpec



FabricAnycastGatewaySpec configures the anycast gateway on VTEP devices.



_Appears in:_
- [FabricVTEPSpec](#fabricvtepspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `virtualMAC` _string_ | virtualMAC is the shared MAC address used by all anycast gateway instances<br />across the fabric. Must be a valid IEEE 802 MAC address in colon-separated<br />hexadecimal notation (e.g. f0:0c:c1:5c:00:00). |  | Pattern: `^([0-9a-fA-F]\{2\}:)\{5\}[0-9a-fA-F]\{2\}$` <br />Required: \{\} <br /> |


#### FabricBUMSpec



FabricBUMSpec defines how BUM (Broadcast, Unknown unicast, Multicast) traffic
is forwarded across the fabric.



_Appears in:_
- [FabricSpec](#fabricspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[BUMType](#bumtype)_ | type selects the BUM forwarding mechanism. |  | Enum: [Multicast] <br />Required: \{\} <br /> |
| `pim` _[FabricPIMSpec](#fabricpimspec)_ | pim configures PIM sparse mode when type is Multicast. |  | Optional: \{\} <br /> |
| `defaultMulticastGroup` _[IPPrefix](#ipprefix)_ | defaultMulticastGroup is the IPv4 multicast group programmed as the global<br />Layer 2 BUM mcast-group on every VTEP NVE. Required when type is Multicast.<br />Per-VNI mcast-group overrides are not supported. |  | Format: cidr <br />Type: string <br />Optional: \{\} <br /> |


#### FabricIBGPSpec



FabricIBGPSpec configures the iBGP overlay control plane.



_Appears in:_
- [FabricOverlaySpec](#fabricoverlayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | asNumber is the BGP autonomous system number shared by all devices in the<br />iBGP fabric. Supports both plain format (1-4294967295) and dotted notation<br />(1-65535.0-65535) as per RFC 5396. |  | Required: \{\} <br /> |
| `routeReflectors` _[RouteReflectorGroup](#routereflectorgroup) array_ | routeReflectors lists the route reflector groups that provide iBGP scalability.<br />Each group designates a set of reflectors and their client devices. |  | MinItems: 1 <br />Required: \{\} <br /> |
| `maximumPaths` _integer_ | maximumPaths sets the maximum number of equal-cost iBGP paths used for<br />multipath load balancing on every device in the fabric. It applies to the<br />L2VPN EVPN address family of the overlay BGP instance and to the IPv4<br />unicast address family of the VRF-scoped BGP instances of RoutingDomains.<br />When omitted, the platform default (single best path) applies. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### FabricLoopbacksSpec



FabricLoopbacksSpec configures IP address allocation for loopback interfaces.



_Appears in:_
- [FabricSpec](#fabricspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ipAddressPoolRef` _[LocalObjectReference](#localobjectreference)_ | ipAddressPoolRef references the IPAddressPool from which loopback addresses<br />are allocated for devices in the fabric. |  | Required: \{\} <br /> |


#### FabricOverlaySpec



FabricOverlaySpec defines the overlay control-plane configuration.



_Appears in:_
- [FabricSpec](#fabricspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `protocol` _[OverlayProtocol](#overlayprotocol)_ | protocol is the control-plane protocol used for the EVPN overlay. |  | Enum: [IBGP] <br />Required: \{\} <br /> |
| `ibgp` _[FabricIBGPSpec](#fabricibgpspec)_ | ibgp configures the iBGP overlay when protocol is IBGP. |  | Optional: \{\} <br /> |
| `routeTargetAllocation` _[FabricRouteTargetAllocationSpec](#fabricroutetargetallocationspec)_ | routeTargetAllocation controls how auto-derived route targets source their<br />Global Administrator sub-field. Defaults to the ASNDerived strategy (RFC 8365<br />auto-derivation from the fabric iBGP AS number). It is immutable: changing it<br />would re-derive every route target on the fabric and break established EVPN<br />adjacencies. | \{ strategy:ASNDerived \} | Required: \{\} <br /> |


#### FabricPIMSpec



FabricPIMSpec configures PIM sparse mode for BUM traffic.



_Appears in:_
- [FabricBUMSpec](#fabricbumspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `anycastRendezvousPoints` _[AnycastRendezvousPoint](#anycastrendezvouspoint) array_ | anycastRendezvousPoints lists the anycast rendezvous point groups used for<br />PIM sparse mode. Anycast RPs share the same IP address across multiple<br />devices for redundancy. |  | MinItems: 1 <br />Required: \{\} <br /> |


#### FabricRouteTargetAllocationSpec



FabricRouteTargetAllocationSpec controls route-target derivation per
RFC 8365 section 5.1.2.1.



_Appears in:_
- [FabricOverlaySpec](#fabricoverlayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `strategy` _[RouteTargetAllocationStrategy](#routetargetallocationstrategy)_ | strategy selects how the Global Administrator sub-field is sourced. |  | Enum: [ASNDerived FixedGlobalAdministrator] <br />Required: \{\} <br /> |
| `fixedGlobalAdministrator` _integer_ | fixedGlobalAdministrator is the Global Administrator value used when strategy<br />is FixedGlobalAdministrator. |  | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### FabricSpec



FabricSpec defines the desired state of Fabric.



_Appears in:_
- [Fabric](#fabric)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | deviceSelector identifies which devices are members of this fabric.<br />All devices whose labels match this selector will be enrolled.<br />A device must not match the deviceSelector of more than one Fabric;<br />overlapping selectors lead to undefined behaviour as both controllers<br />will compete for ownership of the device's sub-resources. |  | Required: \{\} <br /> |
| `loopbacks` _[FabricLoopbacksSpec](#fabricloopbacksspec)_ | loopbacks configures IP address allocation for loopback interfaces on<br />fabric devices. |  | Required: \{\} <br /> |
| `underlay` _[FabricUnderlaySpec](#fabricunderlayspec)_ | underlay defines the underlay routing configuration for the fabric. |  | Required: \{\} <br /> |
| `overlay` _[FabricOverlaySpec](#fabricoverlayspec)_ | overlay defines the overlay control-plane configuration for the fabric. |  | Required: \{\} <br /> |
| `bum` _[FabricBUMSpec](#fabricbumspec)_ | bum defines how BUM traffic is forwarded across the fabric. |  | Required: \{\} <br /> |
| `vtep` _[FabricVTEPSpec](#fabricvtepspec)_ | vtep identifies the VTEP devices and configures their anycast gateway. |  | Required: \{\} <br /> |
| `vniPool` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | vniPool references an IndexPool from which VNIs are allocated for Networks<br />realized by this Fabric. |  | Required: \{\} <br /> |


#### FabricStatus



FabricStatus defines the observed state of Fabric.



_Appears in:_
- [Fabric](#fabric)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the Fabric resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### FabricUnderlayAddressingSpec



FabricUnderlayAddressingSpec configures how IP addresses are assigned to
underlay point-to-point links.



_Appears in:_
- [FabricUnderlaySpec](#fabricunderlayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ipPrefixPoolRef` _[LocalObjectReference](#localobjectreference)_ | ipPrefixPoolRef references the IPPrefixPool from which point-to-point<br />prefixes are allocated for underlay interfaces. |  | Optional: \{\} <br /> |
| `unnumbered` _boolean_ | unnumbered controls whether underlay interfaces use unnumbered addressing<br />(borrowing from loopback0) instead of dedicated point-to-point addresses. | false | Optional: \{\} <br /> |


#### FabricUnderlaySpec



FabricUnderlaySpec defines the underlay network configuration.



_Appears in:_
- [FabricSpec](#fabricspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `protocol` _[UnderlayProtocol](#underlayprotocol)_ | protocol is the routing protocol used to build IP reachability across the<br />fabric underlay. |  | Enum: [OSPF ISIS] <br />Required: \{\} <br /> |
| `interfaceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | interfaceSelector identifies which interfaces participate in the underlay.<br />Interfaces on fabric devices matching these labels will be enrolled in the<br />underlay routing process. |  | Required: \{\} <br /> |
| `loopbackSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | loopbackSelector optionally selects additional Loopback interfaces on fabric<br />devices to enroll passively into the underlay routing process without mutating<br />them (for example, an Interconnect's Loopback9 selected via<br />evpn.wireapi.dev/interconnect Exists). Only non-terminating Loopback interfaces<br />with IPv4 addressing are enrolled. |  | Optional: \{\} <br /> |
| `addressing` _[FabricUnderlayAddressingSpec](#fabricunderlayaddressingspec)_ | addressing configures how IP addresses are assigned to underlay interfaces. |  | Required: \{\} <br /> |


#### FabricVTEPSpec



FabricVTEPSpec identifies which devices act as VXLAN Tunnel Endpoints (VTEPs)
and optionally configures their shared anycast gateway.



_Appears in:_
- [FabricSpec](#fabricspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | deviceSelector identifies which devices are configured as VTEPs. |  | Required: \{\} <br /> |
| `anycastVTEP` _boolean_ | anycastVTEP enables allocation of an anycast VTEP loopback (lo2) on each<br />VTEP device. Disabling it removes the lo2 Claim and Interface the fabric<br />previously created; the underlying IP is released or retained per the<br />pool's reclaim policy. | false | Optional: \{\} <br /> |
| `anycastGateway` _[FabricAnycastGatewaySpec](#fabricanycastgatewayspec)_ | anycastGateway configures the anycast gateway shared across all VTEP devices. |  | Optional: \{\} <br /> |


#### Interconnect



Interconnect is the Schema for the interconnects API.
It orchestrates Layer 1 EVPN Multi-Site Border Gateways for one Fabric.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `evpn.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Interconnect` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[InterconnectSpec](#interconnectspec)_ | spec defines the desired state of Interconnect |  | Required: \{\} <br /> |
| `status` _[InterconnectStatus](#interconnectstatus)_ | status defines the observed state of Interconnect |  | Optional: \{\} <br /> |


#### InterconnectDCISpec



InterconnectDCISpec defines the DCI underlay and overlay protocol configuration.



_Appears in:_
- [InterconnectSpec](#interconnectspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `underlay` _[InterconnectUnderlaySpec](#interconnectunderlayspec)_ | underlay configures the DCI underlay routing protocol. |  | Required: \{\} <br /> |
| `overlay` _[InterconnectOverlaySpec](#interconnectoverlayspec)_ | overlay configures the inter-AZ EVPN overlay peering. |  | Required: \{\} <br /> |


#### InterconnectInterface



InterconnectInterface references a user-owned Physical DCI Interface and defines
the IPv4 address and optional MTU applied to it by the Interconnect controller.



_Appears in:_
- [InterconnectSpec](#interconnectspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `address` _[IPPrefix](#ipprefix)_ | address is the IPv4 CIDR prefix (typically a /31 agreed with the ISN side)<br />patched onto the referenced DCI Interface. |  | Format: cidr <br />MaxLength: 18 <br />Type: string <br />Required: \{\} <br /> |
| `mtu` _integer_ | mtu optionally overrides the MTU patched onto the referenced DCI Interface.<br />When unset, the Interface's existing MTU is left untouched. |  | Maximum: 9216 <br />Minimum: 576 <br />Optional: \{\} <br /> |


#### InterconnectOverlayBGP



InterconnectOverlayBGP holds optional BGP settings for inter-AZ EVPN sessions.



_Appears in:_
- [InterconnectOverlaySpec](#interconnectoverlayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ttl` _integer_ | ttl sets the eBGP multihop TTL (time-to-live) for inter-AZ sessions.<br />Defaults to 5. | 5 | Maximum: 255 <br />Minimum: 2 <br />Optional: \{\} <br /> |


#### InterconnectOverlayProtocol

_Underlying type:_ _string_

InterconnectOverlayProtocol is the peering protocol used for inter-AZ EVPN overlay sessions.

_Validation:_
- Enum: [BGP]

_Appears in:_
- [InterconnectOverlaySpec](#interconnectoverlayspec)

| Field | Description |
| --- | --- |
| `BGP` | InterconnectOverlayProtocolBGP uses eBGP L2VPN EVPN for inter-AZ peering.<br /> |


#### InterconnectOverlaySpec



InterconnectOverlaySpec configures inter-AZ EVPN overlay peering.



_Appears in:_
- [InterconnectDCISpec](#interconnectdcispec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `protocol` _[InterconnectOverlayProtocol](#interconnectoverlayprotocol)_ | protocol is the peering protocol used for inter-AZ EVPN sessions. |  | Enum: [BGP] <br />Required: \{\} <br /> |
| `interconnectSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | interconnectSelector selects remote Interconnect resources in the same namespace<br />to peer with. An empty selector matches all other Interconnects (self and same-Fabric<br />Interconnects are always excluded). Selectors must be configured reciprocally across<br />participating sites (for example via a shared evpn.wireapi.dev/interconnect-group label). |  | Required: \{\} <br /> |
| `bgp` _[InterconnectOverlayBGP](#interconnectoverlaybgp)_ | bgp holds optional BGP peering overrides. |  | Optional: \{\} <br /> |


#### InterconnectSpec



InterconnectSpec defines the desired state of Interconnect.



_Appears in:_
- [Interconnect](#interconnect)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `interfaceRefs` _[InterconnectInterface](#interconnectinterface) array_ | interfaceRefs lists the Physical DCI Interfaces on member Border Gateway devices<br />together with their IPv4 addresses and optional MTUs. The Interconnect controller<br />atomically patches the IPv4 address, optional MTU, and the evpn.wireapi.dev/interconnect<br />label onto each referenced Interface, and removes the address and label when the<br />port leaves the Interconnect. Users must not manage ipv4, manage mtu when set here,<br />or remove/modify the controller-managed evpn.wireapi.dev/interconnect label while<br />the port is managed. |  | MaxItems: 24 <br />MinItems: 2 <br />Required: \{\} <br /> |
| `dci` _[InterconnectDCISpec](#interconnectdcispec)_ | dci configures the Data Center Interconnect underlay and overlay protocols. |  | Required: \{\} <br /> |
| `siteIDPoolRef` _[LocalObjectReference](#localobjectreference)_ | siteIDPoolRef references the IndexPool from which this site's unique Multi-Site<br />identifier is allocated (one identifier per site). On Cisco NX-OS this is rendered<br />as `evpn multisite border-gateway <id>`. The Claim is named `<fabric>-site-id`<br />so operators may pre-provision a specific site ID.<br />Immutable. |  | Required: \{\} <br /> |
| `anycastAddressPoolRef` _[LocalObjectReference](#localobjectreference)_ | anycastAddressPoolRef references the IPAddressPool from which the shared anycast<br />VTEP VIP (`Loopback9`) is allocated. Required for members whose provider uses a<br />shared anycast address (Cisco NX-OS Anycast Border Gateway). The Claim is named<br />`<interconnect>-anycast-vip` so operators may pre-provision a specific VIP.<br />Immutable once set. |  | Optional: \{\} <br /> |


#### InterconnectStatus



InterconnectStatus defines the observed state of Interconnect.



_Appears in:_
- [Interconnect](#interconnect)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `siteId` _integer_ | siteID is the allocated Multi-Site identifier for this site. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the Interconnect resource. |  | Optional: \{\} <br /> |


#### InterconnectUnderlayProtocol

_Underlying type:_ _string_

InterconnectUnderlayProtocol is the routing protocol used on DCI underlay links.

_Validation:_
- Enum: [OSPF]

_Appears in:_
- [InterconnectUnderlaySpec](#interconnectunderlayspec)

| Field | Description |
| --- | --- |
| `OSPF` | InterconnectUnderlayProtocolOSPF uses OSPF (instance DCI) on DCI links.<br /> |


#### InterconnectUnderlaySpec



InterconnectUnderlaySpec configures the DCI underlay protocol.



_Appears in:_
- [InterconnectDCISpec](#interconnectdcispec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `protocol` _[InterconnectUnderlayProtocol](#interconnectunderlayprotocol)_ | protocol is the routing protocol used on DCI links. |  | Enum: [OSPF] <br />Required: \{\} <br /> |


#### OverlayProtocol

_Underlying type:_ _string_

OverlayProtocol is the control-plane protocol used for the overlay network.

_Validation:_
- Enum: [IBGP]

_Appears in:_
- [FabricOverlaySpec](#fabricoverlayspec)

| Field | Description |
| --- | --- |
| `IBGP` | OverlayProtocolIBGP uses iBGP EVPN for the overlay control plane.<br /> |


#### RouteReflectorGroup



RouteReflectorGroup defines a set of BGP route reflectors and their clients.



_Appears in:_
- [FabricIBGPSpec](#fabricibgpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is a unique identifier for this route reflector group within the fabric. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `deviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | deviceSelector identifies which devices act as route reflectors in this group. |  | Required: \{\} <br /> |
| `clientDeviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | clientDeviceSelector identifies the devices that are route reflector clients<br />for this group. |  | Required: \{\} <br /> |


#### RouteTargetAllocationStrategy

_Underlying type:_ _string_

RouteTargetAllocationStrategy selects how the Global Administrator sub-field
of auto-derived route targets (RFC 8365 section 5.1.2.1) is sourced. The Local
Administrator sub-field is always auto-derived (A=0, Type=VXLAN, D-ID=0,
Service ID=VNI) regardless of strategy.

The Global Administrator is capped at 2 octets (1..65535) for every strategy:
the 24-bit VNI must occupy the Local Administrator's Service ID field, leaving
no room to widen the Global Administrator without losing the VNI.

_Validation:_
- Enum: [ASNDerived FixedGlobalAdministrator]

_Appears in:_
- [FabricRouteTargetAllocationSpec](#fabricroutetargetallocationspec)

| Field | Description |
| --- | --- |
| `ASNDerived` | RouteTargetAllocationStrategyASNDerived uses the fabric iBGP AS number as the<br />Global Administrator; the ASN must be 2-octet (1..65535).<br /> |
| `FixedGlobalAdministrator` | RouteTargetAllocationStrategyFixedGlobalAdministrator uses a fixed value as<br />the Global Administrator so route targets stay identical across fabrics. Use<br />it when a VNI/Network must span multiple fabrics (e.g. an EVPN Border Gateway<br />scenario). The fabric ASN never enters the route target, so it may be 4-octet;<br />a deliberate deviation from RFC 8365 ASN-based RT auto-derivation.<br /> |


#### UnderlayProtocol

_Underlying type:_ _string_

UnderlayProtocol is the routing protocol used for the underlay network.

_Validation:_
- Enum: [OSPF ISIS]

_Appears in:_
- [FabricUnderlaySpec](#fabricunderlayspec)

| Field | Description |
| --- | --- |
| `OSPF` | UnderlayProtocolOSPF uses OSPF for underlay routing.<br /> |
| `ISIS` | UnderlayProtocolISIS uses IS-IS for underlay routing.<br /> |



## nx.cisco.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the nx.cisco.wireapi.dev v1alpha1 API group.

### Resource Types
- [AAAConfig](#aaaconfig)
- [BGPConfig](#bgpconfig)
- [BGPPeerConfig](#bgppeerconfig)
- [BorderGateway](#bordergateway)
- [DHCPRelayConfig](#dhcprelayconfig)
- [EVPNInstanceConfig](#evpninstanceconfig)
- [EthernetSegmentConfig](#ethernetsegmentconfig)
- [InterfaceConfig](#interfaceconfig)
- [LLDPConfig](#lldpconfig)
- [ManagementAccessConfig](#managementaccessconfig)
- [NetworkVirtualizationEdgeConfig](#networkvirtualizationedgeconfig)
- [PIMConfig](#pimconfig)
- [System](#system)
- [VPCDomain](#vpcdomain)



#### AAAConfig



AAAConfig is the Schema for the aaaconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `AAAConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[AAAConfigSpec](#aaaconfigspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |


#### AAAConfigSpec



AAAConfigSpec defines the desired state of AAAConfig



_Appears in:_
- [AAAConfig](#aaaconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `loginErrorEnable` _boolean_ | LoginErrorEnable enables login error messages. |  | Optional: \{\} <br /> |
| `keyEncryption` _[TACACSKeyEncryption](#tacacskeyencryption)_ | KeyEncryption specifies the default encryption type for TACACS+ keys. | Type7 | Enum: [Type6 Type7 Clear] <br /> |
| `radiusKeyEncryption` _[RADIUSKeyEncryption](#radiuskeyencryption)_ | RADIUSKeyEncryption specifies the default encryption type for RADIUS server keys. | Type7 | Enum: [Type6 Type7 Clear] <br /> |


#### AutoRecovery



AutoRecovery holds settings to automatically restore vPC domain's operation after detecting
that the peer is no longer reachable via the keepalive link.



_Appears in:_
- [Peer](#peer)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled indicates whether auto-recovery is enabled.<br />When enabled, the switch will wait for ReloadDelay seconds after peer failure<br />before assuming the peer is dead and restoring the vPC's domain functionality. |  | Required: \{\} <br /> |
| `reloadDelay` _integer_ | ReloadDelay is the time in seconds (60-3600) to wait before assuming the peer is dead<br />and automatically attempting to restore the communication with the peer. | 240 | Maximum: 3600 <br />Minimum: 60 <br />Optional: \{\} <br /> |


#### BGPConfig



BGPConfig is the Schema for the bgpconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `BGPConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BGPConfigSpec](#bgpconfigspec)_ | spec defines the desired state of BGPConfig |  | Required: \{\} <br /> |


#### BGPConfigAddressFamilies



BGPConfigAddressFamilies defines the Cisco NX-OS specific configuration for supported BGP address families.



_Appears in:_
- [BGPConfigSpec](#bgpconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `l2vpnEvpn` _[BGPL2vpnEvpn](#bgpl2vpnevpn)_ | L2vpnEvpn configures L2VPN EVPN address family support. |  | Optional: \{\} <br /> |
| `ipv4Unicast` _[BGPConfigUnicastAddressFamily](#bgpconfigunicastaddressfamily)_ | Ipv4Unicast configures specific IPv4 unicast address family settings. |  | Optional: \{\} <br /> |
| `ipv6Unicast` _[BGPConfigUnicastAddressFamily](#bgpconfigunicastaddressfamily)_ | Ipv6Unicast configures specific IPv6 unicast address family settings. |  | Optional: \{\} <br /> |


#### BGPConfigSpec



BGPConfigSpec defines the Cisco NX-OS specific BGP configuration.



_Appears in:_
- [BGPConfig](#bgpconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `addressFamilies` _[BGPConfigAddressFamilies](#bgpconfigaddressfamilies)_ | AddressFamilies configures supported BGP address families and their Cisco NX-OS specific settings. |  | Optional: \{\} <br /> |


#### BGPConfigUnicastAddressFamily



BGPConfigUnicastAddressFamily defines specific configuration shared
across unicast BGP address families.



_Appears in:_
- [BGPConfigAddressFamilies](#bgpconfigaddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `exportGatewayIP` _boolean_ | ExportGatewayIP enables advertising the gateway IP in EVPN Type-5 routes,<br />required for symmetric IRB in VXLAN BGP EVPN topologies. |  | Optional: \{\} <br /> |
| `advertiseL2vpnEvpn` _boolean_ | AdvertiseL2vpnEvpn enables advertising EVPN routes within the VRF<br />unicast address family. Required on border gateway nodes for cross-site<br />EVPN Type-5 IP prefix route advertisement. |  | Optional: \{\} <br /> |


#### BGPL2vpnEvpn



BGPL2vpnEvpn defines the configuration for L2VPN EVPN address family.



_Appears in:_
- [BGPConfigAddressFamilies](#bgpconfigaddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `advertisePIP` _boolean_ | AdvertisePIP controls whether the BGP EVPN address-family should advertise the primary IP address (PIP) as the next-hop<br />when advertising prefix routes or loopback interface routes in BGP on vPC enabled leaf or border leaf switches. | false | Optional: \{\} <br /> |


#### BGPPeerConfig



BGPPeerConfig is the Schema for the bgppeerconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `BGPPeerConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BGPPeerConfigSpec](#bgppeerconfigspec)_ | spec defines the desired state of BGPPeerConfig |  | Required: \{\} <br /> |


#### BGPPeerConfigAddressFamilies



BGPPeerConfigAddressFamilies defines the Cisco NX-OS specific configuration for a BGP peer's
supported address families. Only l2vpn-evpn is configurable, which is enforced structurally
by exposing solely the L2vpnEvpn field.



_Appears in:_
- [BGPPeerConfigSpec](#bgppeerconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `l2vpnEvpn` _[BGPPeerConfigL2vpnEvpn](#bgppeerconfigl2vpnevpn)_ | L2vpnEvpn configures L2VPN EVPN address family support for this peer. |  | Optional: \{\} <br /> |


#### BGPPeerConfigL2vpnEvpn



BGPPeerConfigL2vpnEvpn defines the Cisco NX-OS specific configuration for the
L2VPN EVPN address family of a BGP peer.



_Appears in:_
- [BGPPeerConfigAddressFamilies](#bgppeerconfigaddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `rewriteRouteTargetASN` _boolean_ | RewriteRouteTargetASN rewrites the AS portion of auto-generated EVPN Route Targets<br />when advertising to this peer. Only valid for l2vpn-evpn with rt auto. |  | Optional: \{\} <br /> |


#### BGPPeerConfigSpec



BGPPeerConfigSpec defines the Cisco NX-OS specific BGP peer configuration.



_Appears in:_
- [BGPPeerConfig](#bgppeerconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `addressFamilies` _[BGPPeerConfigAddressFamilies](#bgppeerconfigaddressfamilies)_ | AddressFamilies configures supported BGP address families and their Cisco NX-OS specific settings. |  | Optional: \{\} <br /> |


#### BGPPeerReference



BGPPeerReference defines a BGP peer used for border gateway with peer type configuration.



_Appears in:_
- [BorderGatewaySpec](#bordergatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `peerType` _[BGPPeerType](#bgppeertype)_ | PeerType specifies the role of this BGP peer in the EVPN multisite topology.<br />FabricExternal is used for peers outside the fabric, while FabricBorderLeaf is used<br />for border leaf peers within the fabric. |  | Enum: [FabricExternal FabricBorderLeaf] <br />Required: \{\} <br /> |


#### BGPPeerType

_Underlying type:_ _string_

BGPPeerType defines the peer type for border gateway BGP peers.

_Validation:_
- Enum: [FabricExternal FabricBorderLeaf]

_Appears in:_
- [BGPPeerReference](#bgppeerreference)

| Field | Description |
| --- | --- |
| `FabricExternal` | BGPPeerTypeFabricExternal represents a BGP peer outside the fabric.<br />Used for external peers in EVPN multisite configurations.<br /> |
| `FabricBorderLeaf` | BGPPeerTypeFabricBorderLeaf represents a BGP peer that is a border leaf within the fabric.<br />Used for border leaf peers in EVPN multisite configurations.<br /> |


#### BorderGateway



BorderGateway is the Schema for the bordergateways API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `BorderGateway` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BorderGatewaySpec](#bordergatewayspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[BorderGatewayStatus](#bordergatewaystatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### BorderGatewaySpec



BorderGatewaySpec defines the desired state of BorderGateway



_Appears in:_
- [BorderGateway](#bordergateway)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the BorderGateway instance is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `multisiteId` _integer_ | MultisiteID is the identifier for the multisite border gateway. |  | ExclusiveMaximum: false <br />Maximum: 2.81474976710655e+14 <br />Minimum: 1 <br />Required: \{\} <br /> |
| `sourceInterfaceRef` _[LocalObjectReference](#localobjectreference)_ | SourceInterfaceRef is a reference to the loopback interface used as the source for the<br />border gateway virtual IP address. A best practice is to use a separate loopback address<br />for the NVE source interface and multi-site source interface. The loopback interface must<br />be configured with a /32 IPv4 address. This /32 IP address needs be known by the transient<br />devices in the transport network and the remote VTEPs. |  | Required: \{\} <br /> |
| `delayRestoreTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | DelayRestoreTime specifies the time to wait before restoring EVPN multisite border gateway<br />functionality after a failure. This allows time for the network to stabilize before resuming<br />traffic forwarding across sites. | 180s | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |
| `interconnectInterfaceRefs` _[InterconnectInterfaceReference](#interconnectinterfacereference) array_ | InterconnectInterfaceRefs is a list of interfaces that provide connectivity to the border gateway.<br />Each interface can be configured with object tracking to monitor its availability. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `bgpPeerRefs` _[BGPPeerReference](#bgppeerreference) array_ | BGPPeerRefs is a list of BGP peers that are part of the border gateway configuration.<br />Each peer can be configured with a peer type to specify its role in the EVPN multisite topology. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `stormControl` _[StormControl](#stormcontrol) array_ | StormControl is the storm control configuration for the border gateway, allowing to rate-limit<br />BUM (Broadcast, Unknown unicast, Multicast) traffic on the border gateway interface. |  | MinItems: 1 <br />Optional: \{\} <br /> |


#### BorderGatewayStatus



BorderGatewayStatus defines the observed state of BorderGateway.



_Appears in:_
- [BorderGateway](#bordergateway)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Banner. |  | Optional: \{\} <br /> |


#### BufferBoost



BufferBoost defines the buffer boost configuration for an interface.



_Appears in:_
- [InterfaceConfigSpec](#interfaceconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled indicates whether buffer boost is enabled on the interface.<br />Maps to CLI command: hardware profile buffer boost |  | Required: \{\} <br /> |


#### Console



Console defines the configuration for the terminal console access on the device.



_Appears in:_
- [ManagementAccessConfigSpec](#managementaccessconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `timeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Timeout defines the inactivity timeout for console sessions.<br />If a session is inactive for the specified duration, it will be automatically disconnected.<br />The format is a string representing a duration (e.g., "10m" for 10 minutes). | 10m | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |


#### DHCP



DHCP groups DHCP-related system settings. They only exist while the dhcp feature is
enabled; the operator enables it when any setting here is active or explicitly set.
An unset relay flag below is applied as its NX-OS default, and deleting the System
resets all of them to the NX-OS default.



_Appears in:_
- [SystemSpec](#systemspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `relayServerIdOverrideDisable` _boolean_ | RelayServerIDOverrideDisable enables the global command<br />"ip dhcp relay information option server-id-override-disable".<br />It prevents the DHCP relay agent from overriding the Server-ID (Option 54) in<br />relayed requests, which otherwise causes DHCP servers to drop the request.<br />Disabled by default. Enabling it activates the dhcp feature automatically. | false | Optional: \{\} <br /> |
| `relayInformationOption` _boolean_ | RelayInformationOption controls the global command<br />"ip dhcp relay information option", which inserts DHCP option 82<br />(relay agent information) into relayed requests. NX-OS default: disabled.<br />If unset, the NX-OS default is applied. |  | Optional: \{\} <br /> |
| `relayInformationOptionVPN` _boolean_ | RelayInformationOptionVPN controls the global command<br />"ip dhcp relay information option vpn", which includes the VRF name in<br />DHCP option 82. NX-OS default: disabled.<br />If unset, the NX-OS default is applied. |  | Optional: \{\} <br /> |
| `relayIPv4Enabled` _boolean_ | RelayIPv4Enabled controls the global IPv4 DHCP relay ("ip dhcp relay").<br />NX-OS default: enabled; false issues "no ip dhcp relay".<br />If unset, the NX-OS default is applied. |  | Optional: \{\} <br /> |
| `relayIPv6Enabled` _boolean_ | RelayIPv6Enabled controls the global IPv6 DHCP relay ("ipv6 dhcp relay").<br />NX-OS default: enabled; false issues "no ipv6 dhcp relay".<br />If unset, the NX-OS default is applied. |  | Optional: \{\} <br /> |


#### DHCPRelayConfig



DHCPRelayConfig is the Schema for the DHCPRelayConfig API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `DHCPRelayConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DHCPRelayConfigSpec](#dhcprelayconfigspec)_ | spec defines the desired state of the DHCP relay provider configuration |  | Required: \{\} <br /> |


#### DHCPRelayConfigSpec



DHCPRelayConfigSpec defines the Cisco NX-OS specific DHCP relay configuration
for the interface referenced by the owning DHCPRelay.



_Appears in:_
- [DHCPRelayConfig](#dhcprelayconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `informationTrusted` _boolean_ | InformationTrusted enables "ip dhcp relay information trusted" on the relay interface,<br />instructing the relay to accept incoming DHCP packets that already contain relay-agent<br />information (Option 82).<br />Disabled by default. | false | Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | SourceInterfaceName is the interface used as the DHCP relay source<br />("ip dhcp relay source-interface"), typically a loopback (e.g. "Loopback10"). |  | MaxLength: 100 <br />Optional: \{\} <br /> |


#### EVPNInstanceConfig



EVPNInstanceConfig is the Schema for the evpninstanceconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `EVPNInstanceConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[EVPNInstanceConfigSpec](#evpninstanceconfigspec)_ | spec defines the desired state of the EVPNInstanceConfig |  | Required: \{\} <br /> |


#### EVPNInstanceConfigSpec



EVPNInstanceConfigSpec defines the Cisco NX-OS-specific configuration of an EVPNInstance.



_Appears in:_
- [EVPNInstanceConfig](#evpninstanceconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `multisiteIngressReplication` _[MultisiteIngReplMode](#multisiteingreplmode)_ | MultisiteIngressReplication controls per-VNI multisite ingress replication.<br />When enabled, BUM traffic for this VNI is replicated to remote VTEP peers<br />in the multisite domain via ingress replication.<br />Typically used on Border Gateway (BGW) nodes. | Disabled | Enum: [Disabled Enabled EnabledOptimized] <br />Optional: \{\} <br /> |


#### EVPNMultihoming



EVPNMultihoming defines EVPN ESI multihoming settings for an interface.



_Appears in:_
- [InterfaceConfigSpec](#interfaceconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `coreTracking` _boolean_ | CoreTracking enables core-link tracking on the interface.<br />When enabled on uplink (core) interfaces, the switch shuts down<br />ESI-attached access links if all tracked core-links go down,<br />preventing traffic blackholing. |  | Required: \{\} <br /> |


#### Enabled



Enabled represents a simple enabled/disabled configuration.



_Appears in:_
- [Peer](#peer)
- [VPCDomainSpec](#vpcdomainspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled indicates whether a configuration property is administratively enabled (true) or disabled (false). |  | Required: \{\} <br /> |


#### EthernetSegmentConfig



EthernetSegmentConfig is the Schema for the ethernetsegmentconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `EthernetSegmentConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[EthernetSegmentConfigSpec](#ethernetsegmentconfigspec)_ | spec defines the desired state of the EthernetSegmentConfig |  | Required: \{\} <br /> |


#### EthernetSegmentConfigSpec



EthernetSegmentConfigSpec defines the Cisco NX-OS-specific configuration of an EthernetSegment.



_Appears in:_
- [EthernetSegmentConfig](#ethernetsegmentconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `frrAnycastSourceIP` _string_ | FRRAnycastSourceIP sets the EVPN ES fast-reroute anycast source IP<br />(evpn esi multihoming / frr-anycast-src-ip). It is applied to the device-global<br />EVPN multihoming configuration. Omit to leave it unmanaged. |  | Format: ip <br />Optional: \{\} <br /> |


#### InterconnectInterfaceReference



InterconnectInterfaceReference defines an interface used for border gateway interconnectivity
with optional object tracking configuration.



_Appears in:_
- [BorderGatewaySpec](#bordergatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `tracking` _[InterconnectTrackingType](#interconnecttrackingtype)_ | Tracking specifies the EVPN multisite tracking mode for this interconnect interface. |  | Enum: [DataCenterInterconnect Fabric] <br />Required: \{\} <br /> |


#### InterconnectTrackingType

_Underlying type:_ _string_

InterconnectTrackingType defines the tracking mode for border gateway interconnect interfaces.

_Validation:_
- Enum: [DataCenterInterconnect Fabric]

_Appears in:_
- [InterconnectInterfaceReference](#interconnectinterfacereference)

| Field | Description |
| --- | --- |
| `DataCenterInterconnect` | InterconnectTrackingTypeDCI represents Data Center Interconnect tracking mode.<br />Used for interfaces connecting to remote data centers.<br /> |
| `Fabric` | InterconnectTrackingTypeFabric represents Fabric tracking mode.<br />Used for interfaces connecting to the local fabric.<br /> |


#### InterfaceConfig



InterfaceConfig is the Schema for the interfaceconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `InterfaceConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[InterfaceConfigSpec](#interfaceconfigspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |


#### InterfaceConfigIPv6



InterfaceConfigIPv6 defines IPv6 settings for an interface.



_Appears in:_
- [InterfaceConfigSpec](#interfaceconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `suppressRouterAdvertisement` _boolean_ | SuppressRouterAdvertisement stops the interface from sending IPv6 Router<br />Advertisements. NX-OS sends them by default. Neighbours that discover<br />each other over their link-local addresses, such as unnumbered BGP peers,<br />depend on them, so this must stay disabled for such interfaces.<br />Only applied to interfaces that carry IPv6 configuration.<br />Maps to CLI command: ipv6 nd suppress-ra | false | Optional: \{\} <br /> |
| `routerAdvertisementInterval` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | RouterAdvertisementInterval is the maximum interval between periodic<br />IPv6 Router Advertisements, between 4s and 30m in whole seconds. The<br />minimum interval is derived from it the way NX-OS does for the CLI<br />command: a third of this value, but no less than 3s.<br />Unnumbered BGP peers only discover each other once an advertisement is<br />received, so a short interval speeds up session establishment.<br />If not specified, the interface is reset to the NX-OS default of 600s.<br />Maps to CLI command: ipv6 nd ra-interval |  | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |


#### InterfaceConfigLACP



InterfaceConfigLACP defines LACP options for PortChannel interfaces.



_Appears in:_
- [InterfaceConfigSpec](#interfaceconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `vpcConvergence` _boolean_ | VPCConvergence enables faster LACP convergence in a vPC topology. |  | Optional: \{\} <br /> |
| `suspendIndividual` _boolean_ | SuspendIndividual controls whether a member port is suspended when<br />LACP PDUs are not received. Set to false to keep the port forwarding. |  | Optional: \{\} <br /> |


#### InterfaceConfigSpec



InterfaceConfigSpec defines the desired state of InterfaceConfig



_Appears in:_
- [InterfaceConfig](#interfaceconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `spanningTree` _[SpanningTree](#spanningtree)_ | SpanningTree defines the spanning tree configuration for the interface. |  | Optional: \{\} <br /> |
| `bufferBoost` _[BufferBoost](#bufferboost)_ | BufferBoost defines the buffer boost configuration for the interface.<br />Buffer boost increases the shared buffer space allocation for the interface. |  | Optional: \{\} <br /> |
| `lacp` _[InterfaceConfigLACP](#interfaceconfiglacp)_ | LACP defines LACP options for PortChannel (Aggregate) interfaces. |  | Optional: \{\} <br /> |
| `evpnMultihoming` _[EVPNMultihoming](#evpnmultihoming)_ | EVPNMultihoming defines EVPN ESI multihoming settings for the interface. |  | Optional: \{\} <br /> |
| `ipv6` _[InterfaceConfigIPv6](#interfaceconfigipv6)_ | IPv6 defines IPv6 settings for the interface that have no equivalent in<br />the core Interface API. Neighbor Discovery is managed on every interface<br />that carries IPv6 configuration: settings left out here, and every setting<br />of an interface without this field, are reset to the platform default. |  | Optional: \{\} <br /> |


#### KeepAlive



KeepAlive defines the vPCDomain keepalive link configuration.
The keep-alive is an out-of-band connection (often over mgmt0) used to monitor
peer health. It does not carry data traffic.



_Appears in:_
- [Peer](#peer)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `destination` _string_ | Destination is the destination IP address of the vPC's domain peer keepalive interface.<br />This is the IP address the local switch will send keepalive messages to. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `source` _string_ | Source is the source IP address for keepalive messages.<br />This is the local IP address used to send keepalive packets to the peer. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `vrfName` _string_ | The name of the vrf used to send keepalive packets to the peer.<br />Mutually exclusive with VrfRef. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | The reference to a VRF resource used to send keepalive packets to the peer.<br />Mutually exclusive with VrfName. |  | Optional: \{\} <br /> |


#### L2RIB



L2RIB groups L2RIB duplicate host IP address detection settings,
realized as "l2rib dup-host-ip-addr-detection" on the device.



_Appears in:_
- [SystemSpec](#systemspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `moves` _integer_ | Moves is the number of host IP moves allowed within DurationSeconds before<br />the host IP address is flagged as a duplicate (CLI: num-moves). | 5 | Maximum: 1000 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `durationSeconds` _integer_ | DurationSeconds is the detection window in seconds during which moves are<br />counted (CLI: num-moves-interval). | 180 | Maximum: 36000 <br />Minimum: 2 <br />Optional: \{\} <br /> |
| `recoveryTimeoutSeconds` _integer_ | RecoveryTimeoutSeconds is the time in seconds after which a duplicate-marked<br />host IP address is re-evaluated (CLI: retry-timeout). Minimum is 30. | 30 | Maximum: 36000 <br />Minimum: 30 <br />Optional: \{\} <br /> |
| `recoveryCount` _integer_ | RecoveryCount is the number of recovery attempts before the duplicate<br />detection is considered permanent (CLI: retry-count). | 5 | Maximum: 3000 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### LLDPConfig



LLDPConfig is the Schema for the LLDPConfig API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `LLDPConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[LLDPConfigSpec](#lldpconfigspec)_ | spec defines the desired state of LLDP |  | Required: \{\} <br /> |


#### LLDPConfigSpec



LLDPConfigSpec defines the Cisco NX-OS specific LLDP configuration.



_Appears in:_
- [LLDPConfig](#lldpconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `initDelay` _integer_ | InitDelay defines the delay in seconds before LLDP starts sending packets after interface comes up. | 2 | Maximum: 10 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `holdTime` _integer_ | HoldTime defines the time in seconds that the receiving device should hold the LLDP information before discarding it. | 120 | Maximum: 255 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### ManagementAccessConfig



ManagementAccessConfig is the Schema for the managementaccessconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ManagementAccessConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ManagementAccessConfigSpec](#managementaccessconfigspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |


#### ManagementAccessConfigSpec



ManagementAccessConfigSpec defines the desired state of ManagementAccessConfig



_Appears in:_
- [ManagementAccessConfig](#managementaccessconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `console` _[Console](#console)_ | Console defines the configuration for the terminal console access on the device. | \{ timeout:10m \} | Optional: \{\} <br /> |
| `ssh` _[SSH](#ssh)_ | SSH defines the SSH server configuration for the VTY terminal access on the device. |  | Optional: \{\} <br /> |


#### MultisiteIngReplMode

_Underlying type:_ _string_

MultisiteIngReplMode defines the per-VNI multisite ingress-replication mode.

_Validation:_
- Enum: [Disabled Enabled EnabledOptimized]

_Appears in:_
- [EVPNInstanceConfigSpec](#evpninstanceconfigspec)

| Field | Description |
| --- | --- |
| `Disabled` | MultisiteIngReplDisabled disables multisite ingress replication (default).<br /> |
| `Enabled` | MultisiteIngReplEnabled enables multisite ingress replication.<br /> |
| `EnabledOptimized` | MultisiteIngReplEnabledOptimized enables optimized multisite ingress replication.<br /> |


#### NetworkVirtualizationEdgeConfig



NetworkVirtualizationEdgeConfig is the Schema for the NetworkVirtualizationEdgeConfig API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `NetworkVirtualizationEdgeConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NetworkVirtualizationEdgeConfigSpec](#networkvirtualizationedgeconfigspec)_ | spec defines the desired state of NVE |  | Required: \{\} <br /> |


#### NetworkVirtualizationEdgeConfigSpec



NetworkVirtualizationEdgeConfig defines the Cisco-specific configuration of a Network Virtualization Edge (NVE) object.



_Appears in:_
- [NetworkVirtualizationEdgeConfig](#networkvirtualizationedgeconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `advertiseVirtualMAC` _boolean_ | AdvertiseVirtualMAC controls if the NVE should advertise a virtual MAC address | false | Optional: \{\} <br /> |
| `holdDownTime` _integer_ | HoldDownTime defines the duration for which the switch suppresses the advertisement of the NVE loopback address. | 180 | Maximum: 1500 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `infraVLANs` _[VLANListItem](#vlanlistitem) array_ | InfraVLANs specifies VLANs used by all SVI interfaces for uplink and vPC peer-links in VXLAN as infra-VLANs.<br />Valid VLAN IDs are 1-4092 because NX-OS always reserves VLANs 4093-4095 for internal use.<br />The provider also checks these VLANs against the device's configurable internal reserved VLAN range.<br />The total number of VLANs configured must not exceed 512.<br />Elements in the list must not overlap with each other. |  | MaxItems: 10 <br />Optional: \{\} <br /> |


#### PIMConfig



PIMConfig is the Schema for the PIMConfig API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `PIMConfig` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PIMConfigSpec](#pimconfigspec)_ | spec defines the desired state of PIMConfig |  | Required: \{\} <br /> |


#### PIMConfigSpec



PIMConfigSpec defines the Cisco NX-OS specific PIM configuration.



_Appears in:_
- [PIMConfig](#pimconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `logNeighborChanges` _boolean_ | LogNeighborChanges enables logging when a PIM neighbor is added or removed. |  | Optional: \{\} <br /> |


#### Peer



Peer defines settings to configure peer settings



_Appears in:_
- [VPCDomainSpec](#vpcdomainspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `adminState` _[AdminState](#adminstate)_ | AdminState defines the administrative state of the peer-link. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to an Interface resource and identifies the interface to be used as the vPC domain's peer-link.<br />This interface carries control and data traffic between the two vPC domain peers.<br />It is usually dedicated port-channel, but it can also be a single physical interface. |  | Required: \{\} <br /> |
| `keepalive` _[KeepAlive](#keepalive)_ | KeepAlive defines the out-of-band keepalive configuration. |  | Required: \{\} <br /> |
| `autoRecovery` _[AutoRecovery](#autorecovery)_ | AutoRecovery defines auto-recovery settings for restoring vPC domain after peer failure. |  | Optional: \{\} <br /> |
| `switch` _[Enabled](#enabled)_ | Switch enables peer-switch functionality on this peer.<br />When enabled, both vPC domain peers use the same spanning-tree bridge ID, allowing both<br />to forward traffic for all VLANs without blocking any ports. | \{ enabled:false \} | Optional: \{\} <br /> |
| `gateway` _[Enabled](#enabled)_ | Gateway enables peer-gateway functionality on this peer.<br />When enabled, each vPC domain peer can act as the active gateway for packets destined to the<br />peer's MAC address, improving convergence. | \{ enabled:false \} | Optional: \{\} <br /> |
| `l3router` _[Enabled](#enabled)_ | L3Router enables Layer 3 peer-router functionality on this peer. | \{ enabled:false \} | Optional: \{\} <br /> |


#### RADIUSKeyEncryption

_Underlying type:_ _string_

RADIUSKeyEncryption defines the encryption type for RADIUS server keys.

_Validation:_
- Enum: [Type6 Type7 Clear]

_Appears in:_
- [AAAConfigSpec](#aaaconfigspec)

| Field | Description |
| --- | --- |
| `Type6` | RADIUSKeyEncryptionType6 uses AES encryption (more secure).<br /> |
| `Type7` | RADIUSKeyEncryptionType7 uses Cisco Type 7 encryption (reversible).<br /> |
| `Clear` | RADIUSKeyEncryptionClear sends the key in cleartext.<br /> |


#### SSH







_Appears in:_
- [ManagementAccessConfigSpec](#managementaccessconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `accessControlListName` _string_ | AccessControlListName defines the name of the access control list (ACL) to apply for incoming<br />SSH connections on the VTY terminal. The ACL must be configured separately on the device. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SpanningTree



SpanningTree defines the spanning tree configuration for an interface.



_Appears in:_
- [InterfaceConfigSpec](#interfaceconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `portType` _[SpanningTreePortType](#spanningtreeporttype)_ | PortType defines the spanning tree port type. |  | Enum: [Normal Edge Network Trunk] <br />Required: \{\} <br /> |
| `bpduGuard` _boolean_ | BPDUGuard enables BPDU guard on the interface.<br />When enabled, the port is shut down if a BPDU is received. |  | Optional: \{\} <br /> |
| `bpduFilter` _boolean_ | BPDUFilter enables BPDU filter on the interface.<br />When enabled, BPDUs are not sent or received on the port. |  | Optional: \{\} <br /> |


#### SpanningTreePortType

_Underlying type:_ _string_

SpanningTreePortType represents the spanning tree port type.

_Validation:_
- Enum: [Normal Edge Network Trunk]

_Appears in:_
- [SpanningTree](#spanningtree)

| Field | Description |
| --- | --- |
| `Normal` | SpanningTreePortTypeNormal indicates a normal spanning tree port.<br /> |
| `Edge` | SpanningTreePortTypeEdge indicates an edge port (connects to end devices).<br /> |
| `Trunk` | SpanningTreePortTypeTrunk indicates a trunk port performing spanning tree calculations for multiple VLANs (connects to end devices and carries multiple VLANs).<br /> |
| `Network` | SpanningTreePortTypeNetwork indicates a network port (connects to other switches).<br /> |


#### Status

_Underlying type:_ _string_





_Appears in:_
- [VPCDomainStatus](#vpcdomainstatus)

| Field | Description |
| --- | --- |
| `Unknown` |  |
| `Up` |  |
| `Down` |  |


#### StormControl



StormControl defines the storm control configuration for the border gateway, allowing to rate-limit
BUM (Broadcast, Unknown unicast, Multicast) traffic on the border gateway interface.



_Appears in:_
- [BorderGatewaySpec](#bordergatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `level` _string_ | Level is the suppression level as a percentage of the interface bandwidth.<br />Must be a floating point number between 1.0 and 100.0. |  | Pattern: `^([1-9][0-9]?(\.[0-9]+)?\|100(\.0+)?)$` <br />Required: \{\} <br /> |
| `traffic` _[TrafficType](#traffictype)_ | Traffic specifies the type of BUM traffic the storm control applies to. |  | Enum: [Broadcast Multicast Unicast] <br />Required: \{\} <br /> |


#### Syslog



Syslog groups syslog-related system settings.



_Appears in:_
- [SystemSpec](#systemspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `timestampFormat` _[SyslogTimestampFormat](#syslogtimestampformat)_ | TimestampFormat sets the granularity of timestamps in syslog messages. | Seconds | Enum: [Microseconds Milliseconds Seconds] <br />Required: \{\} <br /> |


#### SyslogTimestampFormat

_Underlying type:_ _string_

SyslogTimestampFormat controls the timestamp granularity in syslog messages.

_Validation:_
- Enum: [Microseconds Milliseconds Seconds]

_Appears in:_
- [Syslog](#syslog)

| Field | Description |
| --- | --- |
| `Microseconds` |  |
| `Milliseconds` |  |
| `Seconds` |  |


#### System



System is the Schema for the systems API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `System` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[SystemSpec](#systemspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[SystemStatus](#systemstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### SystemSpec



SystemSpec defines the desired state of System



_Appears in:_
- [System](#system)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `jumboMtu` _integer_ | JumboMtu defines the system-wide jumbo MTU setting.<br />Valid values are from 1501 to 9216. | 9216 | ExclusiveMaximum: false <br />Maximum: 9216 <br />Minimum: 1501 <br />Optional: \{\} <br /> |
| `reservedVlan` _integer_ | ReservedVlan specifies the VLAN ID to be reserved for system use.<br />Valid values are from 1 to 4032. | 3968 | ExclusiveMaximum: false <br />Maximum: 4032 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `vlanLongName` _boolean_ | VlanLongName enables or disables 128-character VLAN names<br />Disabled by default. | false | Optional: \{\} <br /> |
| `relayServerIdOverrideDisable` _boolean_ | RelayServerIDOverrideDisable enables the global command<br />"ip dhcp relay information option server-id-override-disable".<br />Deprecated: use dhcp.relayServerIdOverrideDisable instead. This field is kept<br />only for migration and will be removed in a future release. While both are set,<br />the setting is enabled if either is true. | false | Optional: \{\} <br /> |
| `dhcp` _[DHCP](#dhcp)_ | DHCP groups DHCP-related system settings. | \{ relayServerIdOverrideDisable:false \} | Optional: \{\} <br /> |
| `l2rib` _[L2RIB](#l2rib)_ | L2RIB groups L2RIB (Layer-2 Routing Information Base) system settings.<br />Configures duplicate host IP address detection<br />(CLI: "l2rib dup-host-ip-addr-detection").<br />This path only exists when the EVPN feature is enabled on the device;<br />setting it on a device without EVPN is rejected. |  | Optional: \{\} <br /> |
| `syslog` _[Syslog](#syslog)_ | Syslog groups syslog-related system settings. |  | Optional: \{\} <br /> |


#### SystemStatus



SystemStatus defines the observed state of System.



_Appears in:_
- [System](#system)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Banner. |  | Optional: \{\} <br /> |


#### TACACSKeyEncryption

_Underlying type:_ _string_

TACACSKeyEncryption defines the encryption type for TACACS+ server keys.

_Validation:_
- Enum: [Type6 Type7 Clear]

_Appears in:_
- [AAAConfigSpec](#aaaconfigspec)

| Field | Description |
| --- | --- |
| `Type6` | TACACSKeyEncryptionType6 uses AES encryption (more secure).<br /> |
| `Type7` | TACACSKeyEncryptionType7 uses Cisco Type 7 encryption (reversible).<br /> |
| `Clear` | TACACSKeyEncryptionClear sends the key in cleartext.<br /> |


#### TrafficType

_Underlying type:_ _string_

TrafficType defines the type of traffic for storm control.

_Validation:_
- Enum: [Broadcast Multicast Unicast]

_Appears in:_
- [StormControl](#stormcontrol)

| Field | Description |
| --- | --- |
| `Broadcast` | TrafficTypeBroadcast represents broadcast traffic.<br /> |
| `Multicast` | TrafficTypeMulticast represents multicast traffic.<br /> |
| `Unicast` | TrafficTypeUnicast represents unicast traffic.<br /> |


#### VLANListItem



VLANListItem represents a single VLAN ID or a range start-end. If ID is set, rangeMin and rangeMax must be absent. If ID is absent, both rangeMin
and rangeMax must be set.



_Appears in:_
- [NetworkVirtualizationEdgeConfigSpec](#networkvirtualizationedgeconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _integer_ |  |  | Maximum: 4092 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `rangeMin` _integer_ |  |  | Maximum: 4092 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `rangeMax` _integer_ |  |  | Maximum: 4092 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### VPCDomain



VPCDomain is the Schema for the VPCDomains API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `nx.cisco.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `VPCDomain` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[VPCDomainSpec](#vpcdomainspec)_ | spec defines the desired state of VPCDomain resource |  | Required: \{\} <br /> |
| `status` _[VPCDomainStatus](#vpcdomainstatus)_ | status defines the observed state of VPCDomain resource |  | Optional: \{\} <br /> |


#### VPCDomainRole

_Underlying type:_ _string_

The VPCDomainRole type represents the operational role of a vPC domain peer as returned by the device.



_Appears in:_
- [VPCDomainStatus](#vpcdomainstatus)

| Field | Description |
| --- | --- |
| `Primary` |  |
| `Primary/Secondary` |  |
| `Secondary` |  |
| `Secondary/Primary` |  |
| `Unknown` |  |


#### VPCDomainSpec



VPCDomainSpec defines the desired state of a vPC domain (Virtual Port Channel Domain)



_Appears in:_
- [VPCDomain](#vpcdomain)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `domainId` _integer_ | DomainID is the vPC domain ID (1-1000).<br />This uniquely identifies the vPC domain and must match on both peer switches.<br />Changing this value will recreate the vPC domain and flap the peer-link. |  | Maximum: 1000 <br />Minimum: 1 <br />Required: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState is the administrative state of the vPC domain (enabled/disabled).<br />When disabled, the vPC domain is administratively shut down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `rolePriority` _integer_ | RolePriority is the role priority for this vPC domain (1-65535).<br />The switch with the lower role priority becomes the operational primary. | 32667 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `systemPriority` _integer_ | SystemPriority is the system priority for this vPC domain (1-65535).<br />Used to ensure that the vPC domain devices are primary devices on LACP. Must match on both peers. | 32667 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `delayRestoreSVI` _integer_ | DelayRestoreSVI is the delay in seconds (1-3600) before bringing up interface-vlan (SVI) after peer-link comes up.<br />This prevents traffic blackholing during convergence. | 10 | Maximum: 3600 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `delayRestoreVPC` _integer_ | DelayRestoreVPC is the delay in seconds (1-3600) before bringing up the member ports after the peer-link is restored. | 30 | Maximum: 3600 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `fastConvergence` _[Enabled](#enabled)_ | FastConvergence ensures that both SVIs and member ports are shut down simultaneously when the peer-link goes down.<br />This synchronization helps prevent traffic loss. | \{ enabled:false \} | Optional: \{\} <br /> |
| `peer` _[Peer](#peer)_ | Peer contains the vPC's domain peer configuration including peer-link, keepalive. |  | Required: \{\} <br /> |


#### VPCDomainStatus



VPCDomainStatus defines the observed state of VPCDomain.



_Appears in:_
- [VPCDomain](#vpcdomain)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions represent the latest available observations about the vPCDomain state.<br />Standard conditions include:<br />- Ready: overall readiness of the vPC domain<br />- Configured: whether the vPCDomain configuration was successfully applied to the device<br />- Operational: whether the vPC domain is operationally up. This condition is true when<br />  the status fields `PeerLinkIfOperStatus`, `KeepAliveStatus`, and `PeerStatus` are all set<br />  to `UP`.<br />For this Cisco model there is not one single unique operational property that reflects the<br />operational status of the vPC domain. The combination of peer status, keepalive status, and<br />the interface used as peer-link determine the overall health and operational condition of<br />the vPC domain. |  | Optional: \{\} <br /> |
| `role` _[VPCDomainRole](#vpcdomainrole)_ | Role indicates the current operational role of this vPC domain peer. | Unknown | Optional: \{\} <br /> |
| `keepaliveStatus` _[Status](#status)_ | KeepAliveStatus indicates the status of the peer via the keepalive link. | Unknown | Optional: \{\} <br /> |
| `keepaliveStatusMsg` _string array_ | KeepAliveStatusMsg provides additional information about the keepalive status, a list of strings reported by the device. |  | Optional: \{\} <br /> |
| `peerStatus` _[Status](#status)_ | PeerStatus indicates the status of the vPC domain peer-link in the latest consistency check with the peer. This means that if<br />the adjacency is lost, e.g., due to a shutdown link, the device will not be able to perform such check and the reported status<br />will remain unchanged (with the value of the last check). | Unknown | Optional: \{\} <br /> |
| `peerStatusMsg` _string array_ | PeerStatusMsg provides additional information about the peer status, a list of strings reported by the device. |  | Optional: \{\} <br /> |
| `peerUptime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | PeerUptime indicates how long the vPC domain peer has been up and reachable via keepalive. |  | Optional: \{\} <br /> |
| `peerLinkIf` _string_ | PeerLinkIf is the name of the interface used as the vPC domain peer-link. |  | Optional: \{\} <br /> |
| `peerLinkIfOperStatus` _[Status](#status)_ | PeerLinkIfOperStatus is the Operational status of `PeerLinkIf`. | Unknown | Optional: \{\} <br /> |



## overlay.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the overlay.wireapi.dev v1alpha1 API group.

### Resource Types
- [ExternalPeering](#externalpeering)
- [Network](#network)
- [NetworkAttachment](#networkattachment)
- [RoutingDomain](#routingdomain)



#### BGPPeerAddressFamilies



BGPPeerAddressFamilies defines the address family specific configuration for a BGP peer.
Presence of an address-family field enables its SAFI.
Use an empty object ({}) to enable it with default settings.



_Appears in:_
- [Peering](#peering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ipv4Unicast` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | Ipv4Unicast enables IPv4 unicast and configures its settings for this peer. |  | Optional: \{\} <br /> |
| `ipv6Unicast` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | Ipv6Unicast enables IPv6 unicast and configures its settings for this peer. |  | Optional: \{\} <br /> |
| `l2vpnEvpn` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | L2vpnEvpn enables L2VPN EVPN and configures its settings for this peer. |  | Optional: \{\} <br /> |


#### BGPPeerAddressFamily



BGPPeerAddressFamily defines common configuration for an enabled BGP peer address family.



_Appears in:_
- [BGPPeerAddressFamilies](#bgppeeraddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sendCommunity` _[BGPCommunityType](#bgpcommunitytype)_ | SendCommunity specifies which community attributes should be sent to this BGP peer<br />for this address family. If not specified, no community attributes are sent. |  | Enum: [Standard Extended Both] <br />Optional: \{\} <br /> |
| `inboundRoutingPolicy` _[RoutingPolicy](#routingpolicy)_ | InboundRoutingPolicy defines a RoutingPolicy applied to routes received from this peer<br />for this address family. |  | Optional: \{\} <br /> |
| `outboundRoutingPolicy` _[RoutingPolicy](#routingpolicy)_ | OutboundRoutingPolicy defines a RoutingPolicy applied to routes advertised to this peer<br />for this address family. |  | Optional: \{\} <br /> |


#### BgpActions



BgpActions defines BGP-specific actions for a policy statement.



_Appears in:_
- [PolicyActions](#policyactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `setCommunity` _[SetCommunityAction](#setcommunityaction)_ | SetCommunity configures BGP standard community attributes. |  | Optional: \{\} <br /> |
| `setExtCommunity` _[SetExtCommunityAction](#setextcommunityaction)_ | SetExtCommunity configures BGP extended community attributes. |  | Optional: \{\} <br /> |
| `setASPath` _[SetASPathAction](#setaspathaction)_ | SetASPath configures modifications to the BGP AS path attribute. |  | Optional: \{\} <br /> |
| `setNextHop` _[SetNextHopAction](#setnexthopaction)_ | SetNextHop configures the BGP next-hop for advertised routes. |  | Optional: \{\} <br /> |


#### CommunitySet







_Appears in:_
- [CommunitySetMatchCondition](#communitysetmatchcondition)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `template` _[CommunitySetTemplate](#communitysettemplate)_ | Template defines the template for the CommunitySet. |  | Required: \{\} <br /> |


#### CommunitySetMatchCondition



CommunitySetMatchCondition defines the condition for matching against a CommunitySet.



_Appears in:_
- [PolicyConditions](#policyconditions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communitySet` _[CommunitySet](#communityset)_ | CommunitySet defines the template for the CommunitySet. |  | Required: \{\} <br /> |
| `matchSetOption` _[MatchSetOption](#matchsetoption)_ | MatchSetOption defines if the route must match 'Any' or 'All' of the community members in the set. | Any | Enum: [Any All] <br />Optional: \{\} <br /> |


#### CommunitySetSpec



CommunitySetSpec defines the desired state of CommunitySet. Its type is given by the
PolicyCondition using it: Standard for matchCommunitySet, Extended for matchExtendedCommunitySet.



_Appears in:_
- [CommunitySetTemplate](#communitysettemplate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `members` _[CommunityMember](#communitymember) array_ | Members is the ordered list of community-list entries. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### CommunitySetTemplate







_Appears in:_
- [CommunitySet](#communityset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `spec` _[CommunitySetSpec](#communitysetspec)_ | Spec defines the desired state of the CommunitySet. |  | Required: \{\} <br /> |


#### DHCPRelay



DHCPRelay defines the DHCP relay configuration of a Network's Anycast Gateway.



_Appears in:_
- [IPv4](#ipv4)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `servers` _string array_ | servers is a list of DHCP server IPv4 addresses to which DHCP messages are relayed. |  | MinItems: 1 <br />items:Format: ipv4 <br />Required: \{\} <br /> |


#### DeviceCounts



DeviceCounts describes on how many Devices a RoutingDomain is realized.



_Appears in:_
- [RoutingDomainStatus](#routingdomainstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `realized` _integer_ | realized is the number of Devices on which the VRF, the routed EVPNInstance and the VRF BGP instance of the RoutingDomain are configured. |  | Required: \{\} <br /> |
| `total` _integer_ | total is the number of Devices selected by the NetworkAttachments of all Networks referencing the RoutingDomain. |  | Required: \{\} <br /> |


#### Encapsulation



Encapsulation defines the encapsulation parameters for a NetworkAttachment.



_Appears in:_
- [NetworkAttachmentSpec](#networkattachmentspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[EncapsulationType](#encapsulationtype)_ | Type is the encapsulation method. |  | Enum: [VLAN] <br />Required: \{\} <br /> |
| `id` _integer_ | Id is the identifier for the encapsulation method. For VLAN, this is the VLAN ID. |  | Maximum: 4094 <br />Minimum: 1 <br />Required: \{\} <br /> |


#### EncapsulationType

_Underlying type:_ _string_

EncapsulationType is the encapsulation method used for a NetworkAttachment.

_Validation:_
- Enum: [VLAN]

_Appears in:_
- [Encapsulation](#encapsulation)

| Field | Description |
| --- | --- |
| `VLAN` | EncapsulationTypeVLAN uses IEEE 802.1Q VLAN tagging.<br /> |


#### ExternalPeering



ExternalPeering is the Schema for the externalpeerings API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `overlay.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ExternalPeering` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ExternalPeeringSpec](#externalpeeringspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ExternalPeeringStatus](#externalpeeringstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ExternalPeeringSpec



ExternalPeeringSpec defines the desired state of ExternalPeering



_Appears in:_
- [ExternalPeering](#externalpeering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | deviceSelector identifies which devices are members of this external peering.<br />All devices whose labels match this selector will be enrolled. |  | Required: \{\} <br /> |
| `routingDomainRef` _[LocalObjectReference](#localobjectreference)_ | routingDomainRef references the [RoutingDomain] used by this external peering.<br />The BGP sessions of this external peering attach to the BGP instance of the RoutingDomain's VRF on each selected device.<br />Immutable. |  | Required: \{\} <br /> |
| `peering` _[Peering](#peering)_ | peering is the specification of the bgp session attributes. |  | Required: \{\} <br /> |


#### ExternalPeeringStatus



ExternalPeeringStatus defines the observed state of ExternalPeering.



_Appears in:_
- [ExternalPeering](#externalpeering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the ExternalPeering resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### IPv4







_Appears in:_
- [NetworkSpec](#networkspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _[IPPrefix](#ipprefix)_ | Address is the IP prefix for the SVI's Anycast Gateway |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `dhcpRelay` _[DHCPRelay](#dhcprelay)_ | dhcpRelay configures DHCP relay on the SVI's Anycast Gateway towards the given servers.<br />Requires routingDomainRef to be set on the Network. |  | Optional: \{\} <br /> |


#### Network



Network is the Schema for the networks API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `overlay.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Network` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NetworkSpec](#networkspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[NetworkStatus](#networkstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### NetworkAttachment



NetworkAttachment is the Schema for the networkattachments API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `overlay.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `NetworkAttachment` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NetworkAttachmentSpec](#networkattachmentspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[NetworkAttachmentStatus](#networkattachmentstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### NetworkAttachmentInterfaceStatus



NetworkAttachmentInterfaceStatus records realized VLAN membership on an Interface.



_Appears in:_
- [NetworkAttachmentStatus](#networkattachmentstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | deviceRef references the Device that owns the Interface. |  | Required: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | interfaceRef references the realized Interface. |  | Required: \{\} <br /> |


#### NetworkAttachmentSpec



NetworkAttachmentSpec defines the desired state of NetworkAttachment



_Appears in:_
- [NetworkAttachment](#networkattachment)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `networkRef` _[LocalObjectReference](#localobjectreference)_ | NetworkRef references the [Network] this attachment is associated with.<br />Immutable. |  | Required: \{\} <br /> |
| `interfaceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#labelselector-v1-meta)_ | InterfaceSelector selects Interface resources to attach to the network.<br />Type filtering (Physical ∪ Aggregate) is enforced by the controller at<br />reconcile time, not by the selector itself. |  | Required: \{\} <br /> |
| `encapsulation` _[Encapsulation](#encapsulation)_ | Encapsulation defines the encapsulation parameters for this attachment. |  | Required: \{\} <br /> |


#### NetworkAttachmentStatus



NetworkAttachmentStatus defines the observed state of NetworkAttachment.



_Appears in:_
- [NetworkAttachment](#networkattachment)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the NetworkAttachment resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |
| `forwardingContextRefs` _[TypedLocalObjectReference](#typedlocalobjectreference) array_ | forwardingContextRefs references the forwarding contexts realizing this attachment, sorted by name. |  | Optional: \{\} <br /> |
| `interfaces` _[NetworkAttachmentInterfaceStatus](#networkattachmentinterfacestatus) array_ | interfaces records Interface/VLAN memberships owned by this attachment.<br />Entries may represent memberships being provisioned or cleaned up. |  | Optional: \{\} <br /> |


#### NetworkSpec



NetworkSpec defines the desired state of Network



_Appears in:_
- [Network](#network)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routingDomainRef` _[LocalObjectReference](#localobjectreference)_ | routingDomainRef is a reference to the [RoutingDomain] that this Network is associated with, turning the Network into a Layer 3 network. |  | Optional: \{\} <br /> |
| `ipv4` _[IPv4](#ipv4)_ | ipv4 defines the SVI's Anycast Gateway used in conjunction with the RoutingDomain |  | Optional: \{\} <br /> |


#### NetworkStatus



NetworkStatus defines the observed state of Network.



_Appears in:_
- [Network](#network)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the Network resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### Peering







_Appears in:_
- [ExternalPeeringSpec](#externalpeeringspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sourceAddress` _[SourceAddress](#sourceaddress)_ | sourceAddress specifies the source address configuration for the BGP session. |  | Required: \{\} <br /> |
| `remoteASNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | remoteASNumber is the autonomous system number (ASN) of the external BGP peer.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.<br />Immutable. |  | Required: \{\} <br /> |
| `listenRange` _[IPPrefix](#ipprefix)_ | listenRange is the IPv4 address (range) of the external BGP peer in CIDR notation.<br />A /32 peers with a single address; a shorter prefix accepts sessions from any<br />address in the range.<br />Immutable. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `addressFamilies` _[BGPPeerAddressFamilies](#bgppeeraddressfamilies)_ | AddressFamilies configures address family specific settings for this BGP peer.<br />Presence of an address-family field enables its SAFI; use an empty object (\{\}) to enable it with default settings. |  | Optional: \{\} <br /> |
| `localAS` _[LocalAS](#localas)_ | LocalAS configures the local AS number and how it factors into BGP announcements for this peer.<br />When unset, the session uses the AS number of the RoutingDomain's BGP instance. |  | Optional: \{\} <br /> |
| `ttl` _integer_ | TTL sets the time-to-live for eBGP sessions that span multiple hops.<br />When set, allows establishing eBGP sessions with non-directly-connected peers<br />by setting the IP TTL of outgoing BGP packets to this value.<br />When unset, eBGP multihop is disabled (equivalent to TTL=1 — directly connected peers only). |  | Maximum: 255 <br />Minimum: 2 <br />Optional: \{\} <br /> |
| `bfd` _[BFD](#bfd)_ | BFD defines the Bidirectional Forwarding Detection configuration for the interface.<br />BFD is only applicable for Layer 3 interfaces. |  | Optional: \{\} <br /> |


#### PolicyActions



PolicyActions defines the actions to take when a policy statement matches.



_Appears in:_
- [PolicyStatement](#policystatement)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routeDisposition` _[RouteDisposition](#routedisposition)_ | RouteDisposition specifies whether to accept or reject the route. |  | Enum: [AcceptRoute RejectRoute] <br />Required: \{\} <br /> |
| `bgpActions` _[BgpActions](#bgpactions)_ | BgpActions specifies BGP-specific actions to apply when the route is accepted.<br />Only applicable when RouteDisposition is AcceptRoute. |  | Optional: \{\} <br /> |


#### PolicyConditions



PolicyConditions defines the match criteria for a policy statement.



_Appears in:_
- [PolicyStatement](#policystatement)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `matchPrefixSet` _[PrefixSetMatchCondition](#prefixsetmatchcondition)_ | MatchPrefixSet matches routes against a PrefixSet resource. |  | Optional: \{\} <br /> |
| `matchCommunitySet` _[CommunitySetMatchCondition](#communitysetmatchcondition)_ | MatchCommunitySet matches routes against a CommunitySet resource of type Standard. |  | Optional: \{\} <br /> |
| `matchExtendedCommunitySet` _[CommunitySetMatchCondition](#communitysetmatchcondition)_ | MatchExtendedCommunitySet matches routes against a CommunitySet resource of type Extended. |  | Optional: \{\} <br /> |




#### PrefixSet







_Appears in:_
- [PrefixSetMatchCondition](#prefixsetmatchcondition)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `template` _[PrefixSetTemplate](#prefixsettemplate)_ | Template defines the template for the PrefixSet. |  | Required: \{\} <br /> |


#### PrefixSetMatchCondition



PrefixSetMatchCondition defines the condition for matching against a PrefixSet.



_Appears in:_
- [PolicyConditions](#policyconditions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefixSet` _[PrefixSet](#prefixset)_ | PrefixSet defines the template for the PrefixSet. |  | Required: \{\} <br /> |


#### PrefixSetSpec



PrefixSetSpec defines the desired state of PrefixSet



_Appears in:_
- [PrefixSetTemplate](#prefixsettemplate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `entries` _[PrefixEntry](#prefixentry) array_ | A list of entries to apply.<br />The address families (IPv4, IPv6) of all prefixes in the list must match. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### PrefixSetTemplate







_Appears in:_
- [PrefixSet](#prefixset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `spec` _[PrefixSetSpec](#prefixsetspec)_ | Spec defines the desired state of the PrefixSet. |  | Required: \{\} <br /> |


#### RoutingDomain



RoutingDomain is the Schema for the routingdomains API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `overlay.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `RoutingDomain` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[RoutingDomainSpec](#routingdomainspec)_ | spec defines the desired state of RoutingDomain |  | Required: \{\} <br /> |
| `status` _[RoutingDomainStatus](#routingdomainstatus)_ | status defines the observed state of RoutingDomain |  | Optional: \{\} <br /> |


#### RoutingDomainEncapsulation



RoutingDomainEncapsulation describes a single encapsulation allocated for a RoutingDomain.



_Appears in:_
- [RoutingDomainStatus](#routingdomainstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[RoutingDomainEncapsulationType](#routingdomainencapsulationtype)_ | type is the encapsulation method. |  | Enum: [VXLAN] <br />Required: \{\} <br /> |
| `id` _integer_ | id is the identifier for the encapsulation method. For VXLAN, this is the VNI. |  | Minimum: 1 <br />Required: \{\} <br /> |


#### RoutingDomainEncapsulationType

_Underlying type:_ _string_

RoutingDomainEncapsulationType is the encapsulation method used by a RoutingDomain.

_Validation:_
- Enum: [VXLAN]

_Appears in:_
- [RoutingDomainEncapsulation](#routingdomainencapsulation)

| Field | Description |
| --- | --- |
| `VXLAN` | RoutingDomainEncapsulationTypeVXLAN uses VXLAN with an L3 VNI.<br /> |


#### RoutingDomainSpec



RoutingDomainSpec defines the desired state of RoutingDomain



_Appears in:_
- [RoutingDomain](#routingdomain)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name of the VRF created for the RoutingDomain. |  | MaxLength: 32 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### RoutingDomainStatus



RoutingDomainStatus defines the observed state of RoutingDomain.



_Appears in:_
- [RoutingDomain](#routingdomain)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `encapsulations` _[RoutingDomainEncapsulation](#routingdomainencapsulation) array_ | encapsulations lists the encapsulations allocated for the RoutingDomain in a stable order. |  | Optional: \{\} <br /> |
| `networkCount` _integer_ | networkCount is the number of Networks referencing the RoutingDomain. |  | Optional: \{\} <br /> |
| `deviceCount` _[DeviceCounts](#devicecounts)_ | deviceCount reports the total number of Devices selected by the NetworkAttachments of Networks referencing the RoutingDomain, and how many of those Devices have the RoutingDomain realized. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the RoutingDomain resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### RoutingPolicy







_Appears in:_
- [BGPPeerAddressFamily](#bgppeeraddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `template` _[RoutingPolicyTemplate](#routingpolicytemplate)_ | Template defines the template for the RoutingPolicy. |  | Required: \{\} <br /> |


#### RoutingPolicySpec



RoutingPolicySpec defines the desired state of RoutingPolicy



_Appears in:_
- [RoutingPolicyTemplate](#routingpolicytemplate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `statements` _[PolicyStatement](#policystatement) array_ | A list of policy statements to apply. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### RoutingPolicyTemplate







_Appears in:_
- [RoutingPolicy](#routingpolicy)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `spec` _[RoutingPolicySpec](#routingpolicyspec)_ | Spec defines the desired state of the RoutingPolicy. |  | Required: \{\} <br /> |


#### SetCommunityAction



SetCommunityAction defines the action to set BGP standard communities.



_Appears in:_
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communities` _string array_ | Communities is the list of BGP standard communities to set.<br />The communities must be in the format defined by [RFC 1997].<br />[RFC 1997]: https://datatracker.ietf.org/doc/html/rfc1997 |  | MinItems: 1 <br />Required: \{\} <br /> |
| `operation` _[CommunityOperation](#communityoperation)_ | Operation controls whether attributes are added (Add) to the communities or<br />if the communities attributes are replaced (Replace). | Replace | Enum: [Add Replace] <br />Optional: \{\} <br /> |


#### SetExtCommunityAction



SetExtCommunityAction defines the action to set BGP extended communities.



_Appears in:_
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communities` _string array_ | Communities is the list of BGP extended communities to set.<br />The communities must be in the format defined by [RFC 4360].<br />[RFC 4360]: https://datatracker.ietf.org/doc/html/rfc4360 |  | MinItems: 1 <br />Required: \{\} <br /> |
| `operation` _[CommunityOperation](#communityoperation)_ | Operation controls whether the communities are added to the route's existing<br />communities (Add) or replace them (Replace). | Replace | Enum: [Add Replace] <br />Optional: \{\} <br /> |


#### SourceAddress







_Appears in:_
- [Peering](#peering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[SourceAddressType](#sourceaddresstype)_ | type is the type of source address used for the BGP session. |  | Enum: [Loopback] <br />Required: \{\} <br /> |
| `name` _string_ | Name is the name of the interface.<br />ExternalPeerings selecting the same device and interface name share a loopback and address Claim.<br />They must reference the same RoutingDomain and IPAddressPool. Shared resources are retained<br />until the last consumer releases them, including when a device no longer matches its selector. |  | MaxLength: 255 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `ipAddressPoolRef` _[LocalObjectReference](#localobjectreference)_ | ipAddressPoolRef references the [IPAddressPool] used for allocating interfaces addresses on the device(s).<br />Immutable. |  | Required: \{\} <br /> |


#### SourceAddressType

_Underlying type:_ _string_

SourceAddressType defines the type of source address used for the BGP session.
It can only be "Loopback".

_Validation:_
- Enum: [Loopback]

_Appears in:_
- [SourceAddress](#sourceaddress)

| Field | Description |
| --- | --- |
| `Loopback` |  |



## pool.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the pool.wireapi.dev v1alpha1 API group.

### Resource Types
- [Claim](#claim)
- [IPAddress](#ipaddress)
- [IPAddressPool](#ipaddresspool)
- [IPPrefix](#ipprefix)
- [IPPrefixPool](#ipprefixpool)
- [Index](#index)
- [IndexPool](#indexpool)





#### Claim



Claim is the Schema for the claims API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Claim` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ClaimSpec](#claimspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ClaimStatus](#claimstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ClaimRef



ClaimRef identifies the Claim bound to an allocation object.



_Appears in:_
- [IPAddressSpec](#ipaddressspec)
- [IPPrefixSpec](#ipprefixspec)
- [IndexSpec](#indexspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the name of the Claim. |  | Required: \{\} <br /> |
| `uid` _[UID](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#uid-types-pkg)_ | UID is the UID of the Claim. When both name and UID match, the<br />allocation is considered fully bound. When the name matches but the<br />UID is stale or empty (e.g. after the original Claim was deleted and<br />recreated), the claim controller will only rebind if the allocation<br />carries the 'pool.wireapi.dev/allow-binding' annotation. |  | Required: \{\} <br /> |


#### ClaimSpec



ClaimSpec defines the desired state of Claim.



_Appears in:_
- [Claim](#claim)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `poolRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | PoolRef references the allocation pool to allocate from.<br />PoolRef is immutable once set. |  | Required: \{\} <br /> |


#### ClaimStatus



ClaimStatus defines the observed state of Claim.



_Appears in:_
- [Claim](#claim)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the Claim resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |
| `allocationRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | AllocationRef references the bound allocation object (Index, IPAddress, or IPPrefix).<br />Set by the claim controller after successful binding. |  | Optional: \{\} <br /> |
| `value` _string_ | Value is the allocated resource as a string, mirrored from the bound allocation<br />for convenient access without chasing the reference. |  | Optional: \{\} <br /> |


#### IPAddress



IPAddress is the Schema for the ipaddresses API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `IPAddress` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IPAddressSpec](#ipaddressspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IPAddressStatus](#ipaddressstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IPAddressPool



IPAddressPool is the Schema for the ipaddresspools API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `IPAddressPool` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IPAddressPoolSpec](#ipaddresspoolspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IPAddressPoolStatus](#ipaddresspoolstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IPAddressPoolSpec



IPAddressPoolSpec defines the desired state of IPAddressPool



_Appears in:_
- [IPAddressPool](#ipaddresspool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefixes` _[IPPrefix](#ipprefix) array_ | Prefixes defines the CIDR ranges that can be allocated. |  | Format: cidr <br />MinItems: 1 <br />Type: string <br />Required: \{\} <br /> |
| `reclaimPolicy` _[ReclaimPolicy](#reclaimpolicy)_ | ReclaimPolicy controls what happens to an allocation when a claim is deleted.<br />Recycle returns the allocation to the pool. Retain keeps it reserved.<br />Immutable. | Recycle | Enum: [Recycle Retain] <br />Optional: \{\} <br /> |


#### IPAddressPoolStatus



IPAddressPoolStatus defines the observed state of IPAddressPool.



_Appears in:_
- [IPAddressPool](#ipaddresspool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allocated` _integer_ | Allocated is the number of allocated IP addresses. |  | Optional: \{\} <br /> |
| `total` _string_ | Total is the number of allocatable IP addresses. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the IPAddressPool resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### IPAddressSpec



IPAddressSpec defines the desired state of IPAddress.



_Appears in:_
- [IPAddress](#ipaddress)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `poolRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | PoolRef references the IPAddressPool this address was allocated from.<br />Immutable. |  | Required: \{\} <br /> |
| `address` _[IPAddr](#ipaddr)_ | Address is the reserved IP address.<br />Immutable. |  | Format: ip <br />Type: string <br />Required: \{\} <br /> |
| `claimRef` _[ClaimRef](#claimref)_ | ClaimRef references the Claim bound to this address.<br />Nil when the address is unbound (pre-provisioned or retained). |  | Optional: \{\} <br /> |


#### IPAddressStatus



IPAddressStatus defines the observed state of IPAddress.



_Appears in:_
- [IPAddress](#ipaddress)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the IPAddress resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### IPPrefix



IPPrefix is the Schema for the ipprefixes API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `IPPrefix` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IPPrefixSpec](#ipprefixspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IPPrefixStatus](#ipprefixstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IPPrefixPool



IPPrefixPool is the Schema for the ipprefixpools API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `IPPrefixPool` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IPPrefixPoolSpec](#ipprefixpoolspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IPPrefixPoolStatus](#ipprefixpoolstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IPPrefixPoolSpec



IPPrefixPoolSpec defines the desired state of IPPrefixPool



_Appears in:_
- [IPPrefixPool](#ipprefixpool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefixes` _[IPPrefix](#ipprefix) array_ | Prefixes defines the base prefixes to allocate from. |  | Format: cidr <br />MinItems: 1 <br />Type: string <br />Required: \{\} <br /> |
| `allocationPrefixLength` _integer_ | AllocationPrefixLength is the prefix length to allocate within each base prefix. |  | Maximum: 128 <br />Minimum: 0 <br />Required: \{\} <br /> |
| `reclaimPolicy` _[ReclaimPolicy](#reclaimpolicy)_ | ReclaimPolicy controls what happens to an allocation when a claim is deleted.<br />Recycle returns the allocation to the pool. Retain keeps it reserved.<br />Immutable. | Recycle | Enum: [Recycle Retain] <br />Optional: \{\} <br /> |


#### IPPrefixPoolStatus



IPPrefixPoolStatus defines the observed state of IPPrefixPool.



_Appears in:_
- [IPPrefixPool](#ipprefixpool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allocated` _integer_ | Allocated is the number of allocated prefixes. |  | Optional: \{\} <br /> |
| `total` _string_ | Total is the number of allocatable prefixes. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the IPPrefixPool resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### IPPrefixSpec



IPPrefixSpec defines the desired state of IPPrefix.



_Appears in:_
- [IPPrefix](#ipprefix)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `poolRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | PoolRef references the IPPrefixPool this prefix was allocated from.<br />Immutable. |  | Required: \{\} <br /> |
| `prefix` _[IPPrefix](#ipprefix)_ | Prefix is the reserved CIDR prefix.<br />Immutable. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `claimRef` _[ClaimRef](#claimref)_ | ClaimRef references the Claim bound to this prefix.<br />Nil when the prefix is unbound (pre-provisioned or retained). |  | Optional: \{\} <br /> |


#### IPPrefixStatus



IPPrefixStatus defines the observed state of IPPrefix.



_Appears in:_
- [IPPrefix](#ipprefix)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the IPPrefix resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### Index



Index is the Schema for the indices API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Index` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IndexSpec](#indexspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IndexStatus](#indexstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IndexPool



IndexPool is the Schema for the indexpools API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `pool.wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `IndexPool` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[IndexPoolSpec](#indexpoolspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[IndexPoolStatus](#indexpoolstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### IndexPoolSpec



IndexPoolSpec defines the desired state of IndexPool



_Appears in:_
- [IndexPool](#indexpool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ranges` _[IndexRange](#indexrange) array_ | Ranges defines the inclusive index ranges that can be allocated.<br />Example: "64512..65534". |  | MinItems: 1 <br />Pattern: `^[0-9]+(\.\.[0-9]+)?$` <br />Type: string <br />XIntOrString: \{\} <br />Required: \{\} <br /> |
| `reclaimPolicy` _[ReclaimPolicy](#reclaimpolicy)_ | ReclaimPolicy controls what happens to an allocation when a claim is deleted.<br />Recycle returns the allocation to the pool. Retain keeps it reserved.<br />Immutable. | Recycle | Enum: [Recycle Retain] <br />Optional: \{\} <br /> |


#### IndexPoolStatus



IndexPoolStatus defines the observed state of IndexPool.



_Appears in:_
- [IndexPool](#indexpool)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allocated` _integer_ | Allocated is the number of allocated indices. |  | Optional: \{\} <br /> |
| `total` _string_ | Total is the number of allocatable indices. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the IndexPool resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### IndexSpec



IndexSpec defines the desired state of Index.



_Appears in:_
- [Index](#index)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `poolRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | PoolRef references the IndexPool this index was allocated from.<br />Immutable. |  | Required: \{\} <br /> |
| `index` _integer_ | Index is the reserved value.<br />Immutable. |  | Minimum: 0 <br />Required: \{\} <br /> |
| `claimRef` _[ClaimRef](#claimref)_ | ClaimRef references the Claim bound to this index.<br />Nil when the index is unbound (pre-provisioned or retained). |  | Optional: \{\} <br /> |


#### IndexStatus



IndexStatus defines the observed state of Index.



_Appears in:_
- [Index](#index)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the Index resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |




#### ReclaimPolicy

_Underlying type:_ _string_

ReclaimPolicy defines how allocations are handled on claim deletion.

_Validation:_
- Enum: [Recycle Retain]

_Appears in:_
- [IPAddressPoolSpec](#ipaddresspoolspec)
- [IPPrefixPoolSpec](#ipprefixpoolspec)
- [IndexPoolSpec](#indexpoolspec)

| Field | Description |
| --- | --- |
| `Recycle` |  |
| `Retain` |  |



## wireapi.dev/v1alpha1


Package v1alpha1 contains API Schema definitions for the wireapi.dev v1alpha1 API group.


### Resource Types
- [AAA](#aaa)
- [BGP](#bgp)
- [BGPPeer](#bgppeer)
- [Banner](#banner)
- [Certificate](#certificate)
- [CommunitySet](#communityset)
- [ConfigBackup](#configbackup)
- [ConsoleConnection](#consoleconnection)
- [DHCPRelay](#dhcprelay)
- [DNS](#dns)
- [Device](#device)
- [EVPNInstance](#evpninstance)
- [EthernetSegment](#ethernetsegment)
- [ISIS](#isis)
- [Interface](#interface)
- [LLDP](#lldp)
- [MacSec](#macsec)
- [ManagementAccess](#managementaccess)
- [NTP](#ntp)
- [NetworkVirtualizationEdge](#networkvirtualizationedge)
- [OSPF](#ospf)
- [PIM](#pim)
- [PrefixSet](#prefixset)
- [Probe](#probe)
- [RoutingPolicy](#routingpolicy)
- [SNMP](#snmp)
- [StaticRoute](#staticroute)
- [Syslog](#syslog)
- [User](#user)
- [VLAN](#vlan)
- [VRF](#vrf)



#### AAA



AAA is the Schema for the aaa API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `AAA` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[AAASpec](#aaaspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[AAAStatus](#aaastatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### AAAAccounting



AAAAccounting defines the AAA accounting method list.



_Appears in:_
- [AAASpec](#aaaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `methods` _[AAAMethod](#aaamethod) array_ | Methods is the ordered list of accounting methods.<br />Methods are tried in order until one succeeds or all fail. |  | MaxItems: 4 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### AAAAuthentication



AAAAuthentication defines the AAA authentication method list.



_Appears in:_
- [AAASpec](#aaaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `methods` _[AAAMethod](#aaamethod) array_ | Methods is the ordered list of authentication methods.<br />Methods are tried in order until one succeeds or all fail. |  | MaxItems: 4 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### AAAAuthorization



AAAAuthorization defines the AAA authorization method list.



_Appears in:_
- [AAASpec](#aaaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `methods` _[AAAMethod](#aaamethod) array_ | Methods is the ordered list of authorization methods.<br />Methods are tried in order until one succeeds or all fail. |  | MaxItems: 4 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### AAAMethod



AAAMethod represents an AAA method.



_Appears in:_
- [AAAAccounting](#aaaaccounting)
- [AAAAuthentication](#aaaauthentication)
- [AAAAuthorization](#aaaauthorization)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[AAAMethodType](#aaamethodtype)_ | Type is the type of AAA method. |  | Enum: [Group Local None] <br />Required: \{\} <br /> |
| `groupName` _string_ | GroupName is the name of the server group when Type is Group. |  | MaxLength: 63 <br />Optional: \{\} <br /> |


#### AAAMethodType

_Underlying type:_ _string_

AAAMethodType defines the type of AAA method.

_Validation:_
- Enum: [Group Local None]

_Appears in:_
- [AAAMethod](#aaamethod)

| Field | Description |
| --- | --- |
| `Group` | AAAMethodTypeGroup uses a server group (e.g., TACACS+ group).<br /> |
| `Local` | AAAMethodTypeLocal uses the local user database.<br /> |
| `None` | AAAMethodTypeNone allows access without authentication.<br /> |


#### AAAServer



AAAServer represents a single AAA server within a group.



_Appears in:_
- [AAAServerGroup](#aaaservergroup)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | Address is the IP address or hostname of the server. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `timeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Timeout is the response timeout for this server. |  | Optional: \{\} <br /> |
| `tacacs` _[AAAServerTACACS](#aaaservertacacs)_ | TACACS contains TACACS+ specific server configuration.<br />Required when the parent server group type is TACACS. |  | Optional: \{\} <br /> |
| `radius` _[AAAServerRADIUS](#aaaserverradius)_ | RADIUS contains RADIUS specific server configuration.<br />Required when the parent server group type is RADIUS. |  | Optional: \{\} <br /> |


#### AAAServerGroup



AAAServerGroup represents a named group of AAA servers.



_Appears in:_
- [AAASpec](#aaaspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the name of the server group. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `type` _[AAAServerGroupType](#aaaservergrouptype)_ | Type is the protocol type of this server group. |  | Enum: [TACACS RADIUS] <br />Required: \{\} <br /> |
| `servers` _[AAAServer](#aaaserver) array_ | Servers is the list of servers in this group. |  | MaxItems: 16 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `vrfName` _string_ | VrfName is the VRF to use for communication with the servers in this group. |  | MaxLength: 63 <br />Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | SourceInterfaceName is the source interface to use for communication with the servers. |  | MaxLength: 63 <br />Optional: \{\} <br /> |


#### AAAServerGroupType

_Underlying type:_ _string_

AAAServerGroupType defines the protocol type of an AAA server group.

_Validation:_
- Enum: [TACACS RADIUS]

_Appears in:_
- [AAAServerGroup](#aaaservergroup)

| Field | Description |
| --- | --- |
| `TACACS` | AAAServerGroupTypeTACACS is a TACACS+ server group.<br /> |
| `RADIUS` | AAAServerGroupTypeRADIUS is a RADIUS server group.<br /> |


#### AAAServerRADIUS



AAAServerRADIUS contains RADIUS specific server configuration.



_Appears in:_
- [AAAServer](#aaaserver)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `authenticationPort` _integer_ | AuthenticationPort is the UDP port for RADIUS authentication requests.<br />Defaults to 1812 if not specified. | 1812 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `accountingPort` _integer_ | AccountingPort is the UDP port for RADIUS accounting requests.<br />Defaults to 1813 if not specified. | 1813 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `keySecretRef` _[SecretKeySelector](#secretkeyselector)_ | KeySecretRef is a reference to a secret containing the plain text shared key for this RADIUS server.<br />The secret must contain a key specified in the SecretKeySelector. |  | Required: \{\} <br /> |


#### AAAServerTACACS



AAAServerTACACS contains TACACS+ specific server configuration.



_Appears in:_
- [AAAServer](#aaaserver)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `port` _integer_ | Port is the TCP port of the TACACS+ server.<br />Defaults to 49 if not specified. | 49 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `keySecretRef` _[SecretKeySelector](#secretkeyselector)_ | KeySecretRef is a reference to a secret containing the plain text shared key for this TACACS+ server.<br />The secret must contain a key specified in the SecretKeySelector. |  | Required: \{\} <br /> |


#### AAASpec



AAASpec defines the desired state of AAA.

It models the Authentication, Authorization, and Accounting (AAA) configuration on a network device.



_Appears in:_
- [AAA](#aaa)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this AAA.<br />This reference is used to link the AAA to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `serverGroups` _[AAAServerGroup](#aaaservergroup) array_ | ServerGroups is the list of AAA server groups. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `authentication` _[AAAAuthentication](#aaaauthentication)_ | Authentication defines the AAA authentication method list. |  | Optional: \{\} <br /> |
| `authorization` _[AAAAuthorization](#aaaauthorization)_ | Authorization defines the AAA authorization method list. |  | Optional: \{\} <br /> |
| `accounting` _[AAAAccounting](#aaaaccounting)_ | Accounting defines the AAA accounting method list. |  | Optional: \{\} <br /> |


#### AAAStatus



AAAStatus defines the observed state of AAA.



_Appears in:_
- [AAA](#aaa)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the AAA. |  | Optional: \{\} <br /> |


#### ACLAction

_Underlying type:_ _string_

ACLAction represents the type of action that can be taken by an ACL rule.

_Validation:_
- Enum: [Permit Deny]

_Appears in:_
- [ACLEntry](#aclentry)

| Field | Description |
| --- | --- |
| `Permit` | ActionPermit allows traffic that matches the rule.<br /> |
| `Deny` | ActionDeny blocks traffic that matches the rule.<br /> |


#### ACLEntry







_Appears in:_
- [AccessControlListSpec](#accesscontrollistspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sequence` _integer_ | The sequence number of the ACL entry. |  | Minimum: 1 <br />Required: \{\} <br /> |
| `action` _[ACLAction](#aclaction)_ | The forwarding action of the ACL entry. |  | Enum: [Permit Deny] <br />Required: \{\} <br /> |
| `protocol` _[Protocol](#protocol)_ | The protocol to match. If not specified, defaults to "IP".<br />Available options are: ICMP, IP, OSPF, PIM, TCP, UDP. | IP | Enum: [ICMP IP OSPF PIM TCP UDP] <br />Optional: \{\} <br /> |
| `sourceAddress` _[IPPrefix](#ipprefix)_ | Source IP address prefix. Can be IPv4 or IPv6.<br />Use 0.0.0.0/0 (::/0) to represent 'any'. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `destinationAddress` _[IPPrefix](#ipprefix)_ | Destination IP address prefix. Can be IPv4 or IPv6.<br />Use 0.0.0.0/0 (::/0) to represent 'any'. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `description` _string_ | Description provides a human-readable description of the ACL entry. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |






#### AddressFamily

_Underlying type:_ _string_

AddressFamily represents the address family of an ISIS instance.

_Validation:_
- Enum: [IPv4Unicast IPv6Unicast]

_Appears in:_
- [ISISSpec](#isisspec)

| Field | Description |
| --- | --- |
| `IPv4Unicast` |  |
| `IPv6Unicast` |  |


#### AddressFamilyStatus



AddressFamilyStatus defines the prefix exchange statistics for a single address family (e.g., IPv4-Unicast).



_Appears in:_
- [BGPPeerStatus](#bgppeerstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `afiSafi` _[BGPAddressFamilyType](#bgpaddressfamilytype)_ | AfiSafi identifies the address family and subsequent address family. |  | Enum: [IPv4Unicast IPv6Unicast L2vpnEvpn] <br />Required: \{\} <br /> |
| `acceptedPrefixes` _integer_ | AcceptedPrefixes is the number of prefixes received from the peer that have passed the inbound policy<br />and are stored in the neighbor-specific table (Adj-RIB-In). |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `advertisedPrefixes` _integer_ | AdvertisedPrefixes is the number of prefixes currently being advertised to the peer after passing<br />the outbound policy. This reflects the state of the outbound routing table for the peer (Adj-RIB-Out). |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### AdminState

_Underlying type:_ _string_

AdminState represents the administrative state of a resource.
This type is used across multiple resources including interfaces, protocols (BGP, OSPF, ISIS, PIM),
and system services (NTP, DNS) to indicate whether these are administratively enabled or disabled.

_Validation:_
- Enum: [Up Down]

_Appears in:_
- [BGPPeerSpec](#bgppeerspec)
- [BGPSpec](#bgpspec)
- [BorderGatewaySpec](#bordergatewayspec)
- [DNSSpec](#dnsspec)
- [ISISSpec](#isisspec)
- [InterfaceSpec](#interfacespec)
- [LLDPInterface](#lldpinterface)
- [LLDPSpec](#lldpspec)
- [NTPSpec](#ntpspec)
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)
- [OSPFSpec](#ospfspec)
- [PIMSpec](#pimspec)
- [Peer](#peer)
- [VLANSpec](#vlanspec)
- [VPCDomainSpec](#vpcdomainspec)

| Field | Description |
| --- | --- |
| `Up` | AdminStateUp indicates that the resource is administratively enabled.<br /> |
| `Down` | AdminStateDown indicates that the resource is administratively disabled.<br /> |


#### Aggregation







_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `memberInterfaceRefs` _[LocalObjectReference](#localobjectreference) array_ | MemberInterfaceRefs is a list of interface references that are part of the aggregate interface. |  | MaxItems: 32 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `controlProtocol` _[ControlProtocol](#controlprotocol)_ | ControlProtocol defines the lacp configuration for the aggregate interface. | \{ mode:Active \} | Optional: \{\} <br /> |
| `multichassis` _[MultiChassis](#multichassis)_ | Multichassis defines the multichassis configuration for the aggregate interface. |  | Optional: \{\} <br /> |


#### AllowedVlansMode

_Underlying type:_ _string_

AllowedVlansMode defines how trunk allowed VLANs are managed.

_Validation:_
- Enum: [Exact Unmanaged]

_Appears in:_
- [Switchport](#switchport)

| Field | Description |
| --- | --- |
| `Exact` | AllowedVlansModeExact means the operator owns the complete trunk allow-list.<br /> |
| `Unmanaged` | AllowedVlansModeUnmanaged means the operator leaves the trunk allow-list unchanged.<br /> |


#### AnycastGateway



AnycastGateway defines distributed anycast gateway configuration.
Multiple NVEs in the fabric share the same virtual MAC address,
enabling active-active default gateway redundancy for hosts.



_Appears in:_
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `virtualMAC` _string_ | VirtualMAC is the shared MAC address used by all NVEs in the fabric<br />for anycast gateway functionality on RoutedVLAN (SVI) interfaces.<br />All switches in the fabric must use the same MAC address.<br />Format: IEEE 802 MAC-48 address (e.g., "00:00:5E:00:01:01") |  | Pattern: `^([0-9A-Fa-f]\{2\}:)\{5\}[0-9A-Fa-f]\{2\}$` <br />Required: \{\} <br /> |


#### BFD



BFD defines the Bidirectional Forwarding Detection configuration for interfaces, bgp peerings and static routes.



_Appears in:_
- [BGPPeerSpec](#bgppeerspec)
- [InterfaceSpec](#interfacespec)
- [Peering](#peering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled indicates whether BFD is enabled on the network object. |  | Required: \{\} <br /> |
| `desiredMinimumTxInterval` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | DesiredMinimumTxInterval is the minimum interval between transmission of BFD control<br />packets that the operator desires. This value is advertised to the peer.<br />The actual interval used is the maximum of this value and the remote<br />required-minimum-receive interval value. |  | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |
| `requiredMinimumReceive` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | RequiredMinimumReceive is the minimum interval between received BFD control packets<br />that this system should support. This value is advertised to the remote peer to<br />indicate the maximum frequency between BFD control packets that is acceptable<br />to the local system. |  | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |
| `detectionMultiplier` _integer_ | DetectionMultiplier is the number of packets that must be missed to declare<br />this session as down. The detection interval for the BFD session is calculated<br />by multiplying the value of the negotiated transmission interval by this value. |  | Maximum: 255 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### BGP



BGP is the Schema for the bgp API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `BGP` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BGPSpec](#bgpspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[BGPStatus](#bgpstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### BGPAddressFamilies



BGPAddressFamilies defines the configuration for supported BGP address families.



_Appears in:_
- [BGPSpec](#bgpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ipv4Unicast` _[BGPUnicastAddressFamily](#bgpunicastaddressfamily)_ | Ipv4Unicast configures IPv4 unicast address family support.<br />Enables exchange of IPv4 unicast routes between BGP peers. |  | Optional: \{\} <br /> |
| `ipv6Unicast` _[BGPUnicastAddressFamily](#bgpunicastaddressfamily)_ | Ipv6Unicast configures IPv6 unicast address family support.<br />Enables exchange of IPv6 unicast routes between BGP peers. |  | Optional: \{\} <br /> |
| `l2vpnEvpn` _[BGPL2vpnEvpn](#bgpl2vpnevpn)_ | L2vpnEvpn configures L2VPN EVPN address family support.<br />Enables exchange of Ethernet VPN routes for overlay network services. |  | Optional: \{\} <br /> |


#### BGPAddressFamily



BGPAddressFamily defines common configuration for a BGP address family.



_Appears in:_
- [BGPL2vpnEvpn](#bgpl2vpnevpn)
- [BGPUnicastAddressFamily](#bgpunicastaddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled determines whether this address family is activated for BGP sessions.<br />When false, the address family is not negotiated with peers. |  | Optional: \{\} <br /> |
| `multipath` _[BGPMultipath](#bgpmultipath)_ | Multipath configures address family specific multipath behavior.<br />When specified, overrides global multipath settings for this address family. |  | Optional: \{\} <br /> |


#### BGPAddressFamilyType

_Underlying type:_ _string_

BGPAddressFamilyType represents the BGP address family identifier (AFI/SAFI combination).

_Validation:_
- Enum: [IPv4Unicast IPv6Unicast L2vpnEvpn]

_Appears in:_
- [AddressFamilyStatus](#addressfamilystatus)

| Field | Description |
| --- | --- |
| `IPv4Unicast` | BGPAddressFamilyIpv4Unicast represents the IPv4 Unicast address family (AFI=1, SAFI=1).<br /> |
| `IPv6Unicast` | BGPAddressFamilyIpv6Unicast represents the IPv6 Unicast address family (AFI=2, SAFI=1).<br /> |
| `L2vpnEvpn` | BGPAddressFamilyL2vpnEvpn represents the L2VPN EVPN address family (AFI=25, SAFI=70).<br /> |


#### BGPAggregateAddress



BGPAggregateAddress configures a single BGP aggregate-address entry.



_Appears in:_
- [BGPUnicastAddressFamily](#bgpunicastaddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefix` _[IPPrefix](#ipprefix)_ | Prefix is the aggregate prefix to advertise in CIDR notation. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `summaryOnly` _boolean_ | SummaryOnly suppresses advertisement of more-specific prefixes covered by this aggregate. |  | Optional: \{\} <br /> |
| `attributeMap` _[BGPAggregateAttributeMap](#bgpaggregateattributemap)_ | AttributeMap holds an optional reference to a RoutingPolicy applied to the aggregate advertisement. |  | Optional: \{\} <br /> |


#### BGPAggregateAttributeMap



BGPAggregateAttributeMap references a RoutingPolicy to apply to a BGP aggregate advertisement.



_Appears in:_
- [BGPAggregateAddress](#bgpaggregateaddress)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | RoutingPolicyRef references the RoutingPolicy to apply. |  | Required: \{\} <br /> |


#### BGPCommunityType

_Underlying type:_ _string_

BGPCommunityType represents the type of BGP community attributes that can be sent to peers.

_Validation:_
- Enum: [Standard Extended Both]

_Appears in:_
- [BGPPeerAddressFamily](#bgppeeraddressfamily)
- [BGPPeerAddressFamily](#bgppeeraddressfamily)

| Field | Description |
| --- | --- |
| `Standard` | BGPCommunityTypeStandard sends only standard community attributes (RFC 1997)<br /> |
| `Extended` | BGPCommunityTypeExtended sends only extended community attributes (RFC 4360)<br /> |
| `Both` | BGPCommunityTypeBoth sends both standard and extended community attributes<br /> |


#### BGPL2vpnEvpn



BGPL2vpnEvpn defines the configuration for L2VPN EVPN address family.



_Appears in:_
- [BGPAddressFamilies](#bgpaddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled determines whether this address family is activated for BGP sessions.<br />When false, the address family is not negotiated with peers. |  | Optional: \{\} <br /> |
| `multipath` _[BGPMultipath](#bgpmultipath)_ | Multipath configures address family specific multipath behavior.<br />When specified, overrides global multipath settings for this address family. |  | Optional: \{\} <br /> |
| `routeTargetPolicy` _[BGPRouteTargetPolicy](#bgproutetargetpolicy)_ | RouteTargetPolicy configures route target filtering behavior for EVPN routes.<br />Controls which routes are retained based on route target matching. |  | Optional: \{\} <br /> |


#### BGPMultipath



BGPMultipath defines the configuration for BGP multipath behavior.



_Appears in:_
- [BGPAddressFamily](#bgpaddressfamily)
- [BGPL2vpnEvpn](#bgpl2vpnevpn)
- [BGPUnicastAddressFamily](#bgpunicastaddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled determines whether BGP is allowed to use multiple paths for forwarding.<br />When false, BGP will only use a single best path regardless of multiple equal-cost paths. |  | Optional: \{\} <br /> |
| `ebgp` _[BGPMultipathEbgp](#bgpmultipathebgp)_ | Ebgp configures multipath behavior for external BGP (eBGP) paths. |  | Optional: \{\} <br /> |
| `ibgp` _[BGPMultipathIbgp](#bgpmultipathibgp)_ | Ibgp configures multipath behavior for internal BGP (iBGP) paths. |  | Optional: \{\} <br /> |


#### BGPMultipathEbgp



BGPMultipathEbgp defines the configuration for eBGP multipath behavior.



_Appears in:_
- [BGPMultipath](#bgpmultipath)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allowMultipleAs` _boolean_ | AllowMultipleAs enables the use of multiple paths with different AS paths for eBGP.<br />When true, relaxes the requirement that multipath candidates must have identical AS paths.<br />This corresponds to the "RelaxAs" mode. |  | Optional: \{\} <br /> |
| `maximumPaths` _integer_ | MaximumPaths sets the maximum number of eBGP paths that can be used for multipath load balancing.<br />Valid range is 1-64 when specified. When omitted, no explicit limit is configured. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### BGPMultipathIbgp



BGPMultipathIbgp defines the configuration for iBGP multipath behavior.



_Appears in:_
- [BGPMultipath](#bgpmultipath)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `maximumPaths` _integer_ | MaximumPaths sets the maximum number of iBGP paths that can be used for multipath load balancing.<br />Valid range is 1-64 when specified. When omitted, no explicit limit is configured. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### BGPPeer



BGPPeer is the Schema for the bgppeers API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `BGPPeer` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BGPPeerSpec](#bgppeerspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[BGPPeerStatus](#bgppeerstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### BGPPeerAddressFamilies



BGPPeerAddressFamilies defines the address family specific configuration for a BGP peer.



_Appears in:_
- [BGPPeerSpec](#bgppeerspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ipv4Unicast` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | Ipv4Unicast configures IPv4 unicast address family settings for this peer.<br />Controls IPv4 unicast route exchange and peer-specific behavior. |  | Optional: \{\} <br /> |
| `ipv6Unicast` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | Ipv6Unicast configures IPv6 unicast address family settings for this peer.<br />Controls IPv6 unicast route exchange and peer-specific behavior. |  | Optional: \{\} <br /> |
| `l2vpnEvpn` _[BGPPeerAddressFamily](#bgppeeraddressfamily)_ | L2vpnEvpn configures L2VPN EVPN address family settings for this peer.<br />Controls EVPN route exchange and peer-specific behavior. |  | Optional: \{\} <br /> |


#### BGPPeerAddressFamily



BGPPeerAddressFamily defines common configuration for a BGP peer's address family.



_Appears in:_
- [BGPPeerAddressFamilies](#bgppeeraddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled determines whether this address family is activated for this specific peer.<br />When false, the address family is not negotiated with this peer.<br />Defaults to false. |  | Optional: \{\} <br /> |
| `sendCommunity` _[BGPCommunityType](#bgpcommunitytype)_ | SendCommunity specifies which community attributes should be sent to this BGP peer<br />for this address family. If not specified, no community attributes are sent. |  | Enum: [Standard Extended Both] <br />Optional: \{\} <br /> |
| `routeReflectorClient` _boolean_ | RouteReflectorClient indicates whether this peer should be treated as a route reflector client<br />for this specific address family. Defaults to false. |  | Optional: \{\} <br /> |
| `nextHopSelf` _boolean_ | NextHopSelf enables next-hop-self for routes advertised to this peer in this address family.<br />If a RoutingPolicy also sets the next hop, then the precedence depends on the provider and platform implementation. |  | Optional: \{\} <br /> |
| `inboundRoutingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | InboundRoutingPolicyRef references a RoutingPolicy applied to routes received from this peer<br />for this address family. |  | Optional: \{\} <br /> |
| `outboundRoutingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | OutboundRoutingPolicyRef references a RoutingPolicy applied to routes advertised to this peer<br />for this address family. |  | Optional: \{\} <br /> |


#### BGPPeerLocalAddress



BGPPeerLocalAddress defines the local address configuration for a BGP peer.



_Appears in:_
- [BGPPeerSpec](#bgppeerspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to an Interface resource whose IP address will be used<br />as the source address for BGP packets sent to this peer.<br />The Interface object must exist in the same namespace. |  | Required: \{\} <br /> |


#### BGPPeerSessionState

_Underlying type:_ _string_

BGPPeerSessionState represents the operational state of a BGP peer session.

_Validation:_
- Enum: [Idle Connect Active OpenSent OpenConfirm Established Unknown]

_Appears in:_
- [BGPPeerStatus](#bgppeerstatus)

| Field | Description |
| --- | --- |
| `Idle` | BGPPeerSessionStateIdle indicates the peer is down and in the idle state of the FSM.<br /> |
| `Connect` | BGPPeerSessionStateConnect indicates the peer is down and the session is waiting for<br />the underlying transport session to be established.<br /> |
| `Active` | BGPPeerSessionStateActive indicates the peer is down and the local system is awaiting<br />a connection from the remote peer.<br /> |
| `OpenSent` | BGPPeerSessionStateOpenSent indicates the peer is in the process of being established.<br />The local system has sent an OPEN message.<br /> |
| `OpenConfirm` | BGPPeerSessionStateOpenConfirm indicates the peer is in the process of being established.<br />The local system is awaiting a NOTIFICATION or KEEPALIVE message.<br /> |
| `Established` | BGPPeerSessionStateEstablished indicates the peer is up - the BGP session with the peer is established.<br /> |
| `Unknown` | BGPPeerSessionStateUnknown indicates the peer state is unknown.<br /> |


#### BGPPeerSpec



BGPPeerSpec defines the desired state of BGPPeer



_Appears in:_
- [BGPPeer](#bgppeer)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the BGPPeer to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `bgpRef` _[LocalObjectReference](#localobjectreference)_ | BgpRef is a reference to the BGP instance this peer belongs to.<br />The BGP object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether this BGP peer is administratively up or down.<br />When Down, the BGP session with this peer is administratively shut down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `address` _string_ | Address is the IPv4 address of the BGP peer.<br />Mutually exclusive with Prefix and InterfaceRef: exactly one of them must be specified.<br />Immutable. |  | Format: ipv4 <br />Optional: \{\} <br /> |
| `prefix` _[IPPrefix](#ipprefix)_ | Prefix is an IPv4 prefix in CIDR notation from which BGP sessions are accepted<br />dynamically, so a single peer configuration serves every peer in that range.<br />Mutually exclusive with Address and InterfaceRef: exactly one of them must be specified.<br />Immutable. |  | Format: cidr <br />Type: string <br />Optional: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to an Interface resource over which an unnumbered<br />(interface-based) BGP session is established. The peers discover each other over<br />their IPv6 link-local addresses, so the link needs no addressing of its own.<br />The referenced Interface must belong to the same Device, exist in the same namespace,<br />and be configured for link-local operation (spec.ipv6.useLinkLocalOnly).<br />Mutually exclusive with Address and Prefix: exactly one of them must be specified.<br />Immutable. |  | Optional: \{\} <br /> |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber is the autonomous system number (ASN) of the BGP peer.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.<br />The special value "external" configures a dynamic AS number, accepting any AS number<br />that differs from the local one. It is only valid together with InterfaceRef. |  | Required: \{\} <br /> |
| `description` _string_ | Description is an optional human-readable description for this BGP peer.<br />This field is used for documentation purposes and may be displayed in management interfaces. |  | Optional: \{\} <br /> |
| `localAddress` _[BGPPeerLocalAddress](#bgppeerlocaladdress)_ | LocalAddress specifies the local address configuration for the BGP session with this peer.<br />This determines the source address/interface for BGP packets sent to this peer. |  | Optional: \{\} <br /> |
| `addressFamilies` _[BGPPeerAddressFamilies](#bgppeeraddressfamilies)_ | AddressFamilies configures address family specific settings for this BGP peer.<br />Controls which address families are enabled and their specific configuration. |  | Optional: \{\} <br /> |
| `localAS` _[LocalAS](#localas)_ | LocalAS configures the local AS number and how it factors into BGP announcements for this peer. |  | Optional: \{\} <br /> |
| `ttl` _integer_ | TTL sets the time-to-live for eBGP sessions that span multiple hops.<br />When set, allows establishing eBGP sessions with non-directly-connected peers<br />by setting the IP TTL of outgoing BGP packets to this value.<br />When unset, eBGP multihop is disabled (equivalent to TTL=1 — directly connected peers only). |  | Maximum: 255 <br />Minimum: 2 <br />Optional: \{\} <br /> |
| `bfd` _[BFD](#bfd)_ | BFD defines the Bidirectional Forwarding Detection configuration for the interface.<br />BFD is only applicable for Layer 3 interfaces. |  | Optional: \{\} <br /> |


#### BGPPeerStatus



BGPPeerStatus defines the observed state of BGPPeer.



_Appears in:_
- [BGPPeer](#bgppeer)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sessionState` _[BGPPeerSessionState](#bgppeersessionstate)_ | SessionState is the current operational state of the BGP session. |  | Enum: [Idle Connect Active OpenSent OpenConfirm Established Unknown] <br />Optional: \{\} <br /> |
| `lastEstablishedTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastEstablishedTime is the timestamp when the BGP session last transitioned to the ESTABLISHED state.<br />A frequently changing timestamp indicates session instability (flapping). |  | Optional: \{\} <br /> |
| `advertisedPrefixesSummary` _string_ | AdvertisedPrefixesSummary provides a human-readable summary of advertised prefixes<br />across all address families (e.g., "10 (IPv4Unicast), 5 (IPv6Unicast)").<br />This field is computed by the controller from the AddressFamilies field. |  | Optional: \{\} <br /> |
| `addressFamilies` _[AddressFamilyStatus](#addressfamilystatus) array_ | AddressFamilies contains per-address-family statistics for this peer.<br />Only address families that are enabled and negotiated with the peer are included. |  | Optional: \{\} <br /> |
| `peerInterface` _string_ | PeerInterface is the device-level name of the interface an unnumbered peer is<br />configured over. It is recorded so that the peer can still be removed from the<br />device after the referenced Interface has been deleted. |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the .metadata.generation that was last processed by the controller. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the BGP. |  | Optional: \{\} <br /> |


#### BGPRedistributeDirectRoutes



BGPRedistributeDirectRoutes configures redistribution of directly connected
routes into a BGP address family.



_Appears in:_
- [BGPUnicastAddressFamily](#bgpunicastaddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | RoutingPolicyRef references a RoutingPolicy to apply during redistribution. |  | Required: \{\} <br /> |


#### BGPRedistributeStaticRoutes



BGPRedistributeStaticRoutes configures redistribution of static routes into
a BGP address family.



_Appears in:_
- [BGPUnicastAddressFamily](#bgpunicastaddressfamily)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | RoutingPolicyRef references a RoutingPolicy to apply during redistribution. |  | Required: \{\} <br /> |


#### BGPRouteTargetPolicy



BGPRouteTargetPolicy defines the policy for route target filtering in EVPN.



_Appears in:_
- [BGPL2vpnEvpn](#bgpl2vpnevpn)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `retainAll` _boolean_ | RetainAll controls whether all route targets are retained regardless of import policy. |  | Optional: \{\} <br /> |


#### BGPSpec



BGPSpec defines the desired state of BGP



_Appears in:_
- [BGP](#bgp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VrfRef is an optional reference to the VRF this BGP instance is scoped to.<br />When omitted, the BGP instance is configured in the default VRF.<br />Immutable. |  | Optional: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the BGP to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether this BGP router is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber is the autonomous system number (ASN) for the BGP router.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396.<br />Immutable. |  | Required: \{\} <br /> |
| `routerId` _string_ | RouterID is the BGP router identifier, used in BGP messages to identify the originating router.<br />Follows dotted quad notation (IPv4 format). |  | Format: ipv4 <br />Required: \{\} <br /> |
| `addressFamilies` _[BGPAddressFamilies](#bgpaddressfamilies)_ | AddressFamilies configures supported BGP address families and their specific settings. |  | Optional: \{\} <br /> |


#### BGPStatus



BGPStatus defines the observed state of BGP.



_Appears in:_
- [BGP](#bgp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the BGP. |  | Optional: \{\} <br /> |


#### BGPUnicastAddressFamily



BGPUnicastAddressFamily defines configuration for IPv4 and IPv6 unicast address families.



_Appears in:_
- [BGPAddressFamilies](#bgpaddressfamilies)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled determines whether this address family is activated for BGP sessions.<br />When false, the address family is not negotiated with peers. |  | Optional: \{\} <br /> |
| `multipath` _[BGPMultipath](#bgpmultipath)_ | Multipath configures address family specific multipath behavior.<br />When specified, overrides global multipath settings for this address family. |  | Optional: \{\} <br /> |
| `redistributeDirectRoutes` _[BGPRedistributeDirectRoutes](#bgpredistributedirectroutes)_ | RedistributeDirectRoutes controls redistribution of directly connected<br />routes into this BGP address family. |  | Optional: \{\} <br /> |
| `redistributeStaticRoutes` _[BGPRedistributeStaticRoutes](#bgpredistributestaticroutes)_ | RedistributeStaticRoutes controls redistribution of static routes into<br />this BGP address family. |  | Optional: \{\} <br /> |
| `aggregateAddresses` _[BGPAggregateAddress](#bgpaggregateaddress) array_ | AggregateAddresses configures BGP aggregate-address entries for this address family.<br />Each entry summarizes a group of more-specific prefixes into a single advertisement. |  | Optional: \{\} <br /> |


#### Banner



Banner is the Schema for the banners API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Banner` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[BannerSpec](#bannerspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[BannerStatus](#bannerstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### BannerSpec



BannerSpec defines the desired state of Banner



_Appears in:_
- [Banner](#banner)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the Banner to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `type` _[BannerType](#bannertype)_ | Type specifies the banner type to configure, either PreLogin or PostLogin.<br />Immutable. | PreLogin | Enum: [PreLogin PostLogin] <br />Optional: \{\} <br /> |
| `message` _[TemplateSource](#templatesource)_ | Message is the banner message to display. |  | Required: \{\} <br /> |


#### BannerStatus



BannerStatus defines the observed state of Banner.



_Appears in:_
- [Banner](#banner)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Banner. |  | Optional: \{\} <br /> |


#### BannerType

_Underlying type:_ _string_

BannerType represents the type of banner to configure

_Validation:_
- Enum: [PreLogin PostLogin]

_Appears in:_
- [BannerSpec](#bannerspec)

| Field | Description |
| --- | --- |
| `PreLogin` | BannerTypePreLogin represents the login banner displayed before user authentication.<br />This corresponds to the openconfig-system login-banner leaf.<br /> |
| `PostLogin` | BannerTypePostLogin represents the message banner displayed after user authentication.<br />This corresponds to the openconfig-system motd-banner leaf.<br /> |


#### BgpActions



BgpActions defines BGP-specific actions for a policy statement.



_Appears in:_
- [PolicyActions](#policyactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `setCommunity` _[SetCommunityAction](#setcommunityaction)_ | SetCommunity configures BGP standard community attributes. |  | Optional: \{\} <br /> |
| `setExtCommunity` _[SetExtCommunityAction](#setextcommunityaction)_ | SetExtCommunity configures BGP extended community attributes. |  | Optional: \{\} <br /> |
| `setASPath` _[SetASPathAction](#setaspathaction)_ | SetASPath configures modifications to the BGP AS path attribute. |  | Optional: \{\} <br /> |
| `setNextHop` _[SetNextHopAction](#setnexthopaction)_ | SetNextHop configures the BGP next-hop for advertised routes. |  | Optional: \{\} <br /> |


#### Certificate



Certificate is the Schema for the certificates API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Certificate` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[CertificateSpec](#certificatespec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[CertificateStatus](#certificatestatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### CertificateSource



CertificateSource represents a source for the value of a certificate.



_Appears in:_
- [TLS](#tls)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretRef` _[SecretReference](#secretreference)_ | Secret containing the certificate.<br />The secret must be of type kubernetes.io/tls and as such contain the following keys: 'tls.crt' and 'tls.key'. |  | Required: \{\} <br /> |


#### CertificateSpec



CertificateSpec defines the desired state of Certificate



_Appears in:_
- [Certificate](#certificate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the Certificate to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `id` _string_ | The certificate management id.<br />Immutable. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-zA-Z0-9]+$` <br />Required: \{\} <br /> |
| `secretRef` _[SecretReference](#secretreference)_ | Secret containing the certificate source.<br />The secret must be of type kubernetes.io/tls and as such contain the following keys: 'tls.crt' and 'tls.key'. |  | Required: \{\} <br /> |


#### CertificateStatus



CertificateStatus defines the observed state of Certificate.



_Appears in:_
- [Certificate](#certificate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Certificate. |  | Optional: \{\} <br /> |


#### ChassisIDType

_Underlying type:_ _string_

ChassisIDType represents the chassis ID subtype for LLDP neighbor information.
See IEEE 802.1AB-2016 section 8.5.2.2 for details.



_Appears in:_
- [Neighbor](#neighbor)

| Field | Description |
| --- | --- |
| `ChassisComponent` | ChassisIDTypeChassisComponent is `EntPhysicalAlias` when entPhysClass has a value of ‘chassis(3)’ (IETF RFC 6933)<br /> |
| `InterfaceAlias` | ChassisIDTypeInterfaceAlias is `ifAlias` (IETF RFC 2863)<br /> |
| `PortComponent` | ChassisIDTypePortComponent is `entPhysicalAlias` when `entPhysicalClass` has a value ‘port(10)’ or ‘backplane(4)’ (IETF RFC 6933)<br /> |
| `MACAddress` | ChassisIDTypeMACAddress is the MAC address (IEEE Std 802)<br /> |
| `NetworkAddress` | ChassisIDTypeNetworkAddress is an octet string representation of a particular network family and address.<br /> |
| `InterfaceName` | ChassisIDTypeInterfaceName is `ifName` (IETF RFC 2863)<br /> |
| `Local` | ChassisIDTypeLocal is an alphanumeric string that and is locally assigned<br /> |


#### ChecksumType

_Underlying type:_ _string_

ChecksumType defines the type of checksum used for image verification.

_Validation:_
- Enum: [SHA256 MD5]

_Appears in:_
- [Image](#image)

| Field | Description |
| --- | --- |
| `SHA256` |  |
| `MD5` |  |


#### CommunityMember



CommunityMember defines one ordered entry in a community-list with a regex pattern.



_Appears in:_
- [CommunitySetSpec](#communitysetspec)
- [CommunitySetSpec](#communitysetspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sequence` _integer_ | Sequence is the order of this entry in the community-list. |  | Minimum: 1 <br />Required: \{\} <br /> |
| `regex` _string_ | Regex is a POSIX extended regular expression matching BGP community values. |  | MinLength: 1 <br />Required: \{\} <br /> |


#### CommunityOperation

_Underlying type:_ _string_

CommunityOperation defines whether communities are added to the route's existing
set (Add) or replace it (Replace).

_Validation:_
- Enum: [Add Replace]

_Appears in:_
- [SetCommunityAction](#setcommunityaction)
- [SetCommunityAction](#setcommunityaction)
- [SetExtCommunityAction](#setextcommunityaction)
- [SetExtCommunityAction](#setextcommunityaction)

| Field | Description |
| --- | --- |
| `Add` | CommunityOperationAdd appends the communities to the route's existing set.<br /> |
| `Replace` | CommunityOperationReplace overwrites the route's communities with the configured set.<br /> |


#### CommunitySet



CommunitySet is the Schema for the communitysets API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `CommunitySet` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[CommunitySetSpec](#communitysetspec)_ |  |  | Required: \{\} <br /> |
| `status` _[CommunitySetStatus](#communitysetstatus)_ |  |  | Optional: \{\} <br /> |


#### CommunitySetMatchCondition



CommunitySetMatchCondition defines the condition for matching against a CommunitySet.



_Appears in:_
- [PolicyConditions](#policyconditions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communitySetRef` _[LocalObjectReference](#localobjectreference)_ | CommunitySetRef references a CommunitySet in the same namespace.<br />The CommunitySet must exist and belong to the same device. |  | Required: \{\} <br /> |
| `matchSetOption` _[MatchSetOption](#matchsetoption)_ | MatchSetOption defines if the route must match 'Any' or 'All' of the community members in the set. | Any | Enum: [Any All] <br />Optional: \{\} <br /> |


#### CommunitySetSpec



CommunitySetSpec defines the desired state of CommunitySet.



_Appears in:_
- [CommunitySet](#communityset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is a reference to the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the name of the CommunitySet on the device.<br />Immutable. |  | MaxLength: 32 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `type` _[CommunitySetType](#communitysettype)_ | Type is the type of the CommunitySet. It can be either "Standard" (a<br />standard BGP community-list) or "Extended" (an extended community-list).<br />Immutable. | Standard | Enum: [Standard Extended] <br />Required: \{\} <br /> |
| `members` _[CommunityMember](#communitymember) array_ | Members is the ordered list of community-list entries. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### CommunitySetStatus



CommunitySetStatus defines the observed state of CommunitySet.



_Appears in:_
- [CommunitySet](#communityset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions is a list of status conditions describing the state of the CommunitySet. |  | Optional: \{\} <br /> |


#### CommunitySetType

_Underlying type:_ _string_

CommunitySetType selects whether the CommunitySet is a standard BGP
community-list or an extended community-list.

_Validation:_
- Enum: [Standard Extended]

_Appears in:_
- [CommunitySetSpec](#communitysetspec)

| Field | Description |
| --- | --- |
| `Standard` | CommunitySetTypeStandard is a standard BGP community-list.<br /> |
| `Extended` | CommunitySetTypeExtended is an extended BGP community-list.<br /> |


#### ConfidentialityOffset

_Underlying type:_ _integer_

/ ConfidentialityOffset represents the number of octets in an Ethernet frame that are sent in unencrypted plain-text.



_Appears in:_
- [MacSecPolicy](#macsecpolicy)



#### ConfigBackup



ConfigBackup is the Schema for the configbackups API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ConfigBackup` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ConfigBackupSpec](#configbackupspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ConfigBackupStatus](#configbackupstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ConfigBackupEncryption



ConfigBackupEncryption configures encryption for remote backup objects, performed in the controller pod.



_Appears in:_
- [ConfigBackupS3](#configbackups3)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `algorithm` _[EncryptionAlgorithm](#encryptionalgorithm)_ | Algorithm is the encryption algorithm to use. |  | Enum: [AES-256-GCM ChaCha20-Poly1305] <br />Required: \{\} <br /> |
| `keySecret` _[SecretKeySelector](#secretkeyselector)_ | KeySecret references the Secret and key containing the 32-byte encryption key. |  | Required: \{\} <br /> |


#### ConfigBackupRetention



ConfigBackupRetention defines how many historical backups are kept on the device.



_Appears in:_
- [ConfigBackupSpec](#configbackupspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `keepLast` _integer_ | KeepLast is the number of most recent backups to keep for Local backups. | 1 | Maximum: 100 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### ConfigBackupRunStatus



ConfigBackupRunStatus contains the result of a single successful backup run.



_Appears in:_
- [ConfigBackupStatus](#configbackupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `timestamp` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | Timestamp is the time at which the backup was created on the device. |  | Required: \{\} <br /> |
| `duration` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Duration is the duration of the backup operation. |  | Required: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration represents the .metadata.generation that produced this backup. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `sizeBytes` _integer_ | SizeBytes is the size in bytes of the backup artifact.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `filepath` _string_ | Filepath is the device-local path of the backup artifact.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device. |  | MinLength: 1 <br />Optional: \{\} <br /> |
| `encryptionAlgorithm` _[EncryptionAlgorithm](#encryptionalgorithm)_ | EncryptionAlgorithm is the encryption algorithm used for this backup, if any.<br />Only set for encrypted Remote backups. |  | Enum: [AES-256-GCM ChaCha20-Poly1305] <br />Optional: \{\} <br /> |
| `encryptionKeySecret` _string_ | EncryptionKeySecret is the name of the Secret that provided the encryption key.<br />Only set for encrypted Remote backups. |  | Optional: \{\} <br /> |


#### ConfigBackupS3



ConfigBackupS3 configures the S3-compatible object storage destination for Remote backups.



_Appears in:_
- [ConfigBackupSpec](#configbackupspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `endpoint` _string_ | Endpoint is the S3-compatible endpoint URL (e.g., "https://s3.eu-central-1.amazonaws.com"). |  | MaxLength: 2048 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `bucket` _string_ | Bucket is the name of the S3 bucket. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `region` _string_ | Region is the endpoint region. Optional for S3-compatible stores that don't require it. |  | MaxLength: 63 <br />Optional: \{\} <br /> |
| `credentialsSecretRef` _[SecretReference](#secretreference)_ | CredentialsSecretRef references a Secret containing "accessKeyID" and "secretAccessKey" keys. |  | Required: \{\} <br /> |
| `encryption` _[ConfigBackupEncryption](#configbackupencryption)_ | Encryption configures optional encryption for backup objects, performed in the controller pod before upload.<br />If omitted, backups are stored unencrypted. |  | Optional: \{\} <br /> |


#### ConfigBackupSpec



ConfigBackupSpec defines the desired state of ConfigBackup.



_Appears in:_
- [ConfigBackup](#configbackup)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is a reference to the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the ConfigBackup to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `schedule` _string_ | Schedule is an optional cron expression.<br />If omitted, the controller performs a one-shot backup. |  | Optional: \{\} <br /> |
| `type` _[ConfigBackupType](#configbackuptype)_ | Type determines whether the backup is saved as a local file or as startup-config. |  | Enum: [Local Startup Remote] <br />Required: \{\} <br /> |
| `path` _string_ | Path is the device-local destination path for Local backups.<br />Different providers may accept different path formats, such as "bootflash:///backups/". |  | MaxLength: 255 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `retention` _[ConfigBackupRetention](#configbackupretention)_ | Retention configures automatic cleanup of older backups for Local backups. |  | Optional: \{\} <br /> |
| `storageThreshold` _[ConfigBackupStorageThreshold](#configbackupstoragethreshold)_ | StorageThreshold defines the minimum free space that must remain before creating a new Local backup. |  | Optional: \{\} <br /> |
| `s3` _[ConfigBackupS3](#configbackups3)_ | S3 configures the S3-compatible object storage destination for Remote backups. |  | Optional: \{\} <br /> |


#### ConfigBackupStatus



ConfigBackupStatus defines the observed state of ConfigBackup.



_Appears in:_
- [ConfigBackup](#configbackup)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions represent the current state of the ConfigBackup resource. |  | Optional: \{\} <br /> |
| `lastBackup` _[ConfigBackupRunStatus](#configbackuprunstatus)_ | LastBackup contains details about the most recent successful backup operation.<br />This is updated only when a backup completes successfully, and may be nil if no successful backups have occurred. |  | Optional: \{\} <br /> |
| `lastAttemptTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastAttemptTime is the timestamp of the most recent backup attempt, regardless of outcome.<br />This is updated whenever the controller attempts to perform a backup, even if it fails. |  | Optional: \{\} <br /> |
| `oldestBackupTimestamp` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | OldestBackupTimestamp is the timestamp of the oldest discovered backup on the device.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device. |  | Optional: \{\} <br /> |
| `nextScheduledBackup` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | NextScheduledBackup is the next time at which the controller intends to trigger a backup.<br />This only applies to scheduled backups, and may be unknown if the controller cannot determine the next schedule. |  | Optional: \{\} <br /> |
| `totalBackups` _integer_ | TotalBackups is the number of backups currently discovered on the device.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device.<br />For Startup backups, this is always 1, since the device only maintains a single startup configuration. |  | Optional: \{\} <br /> |
| `totalSizeBytes` _integer_ | TotalSizeBytes is the total size in bytes of the discovered backups on the device.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device. |  | Optional: \{\} <br /> |
| `storage` _[ConfigBackupStorageStatus](#configbackupstoragestatus)_ | Storage contains device-local storage statistics for the configured backup target.<br />This only applies to Local backups, and may be unknown if the controller cannot query the device. |  | Optional: \{\} <br /> |


#### ConfigBackupStorageStatus



ConfigBackupStorageStatus contains storage utilization for the configured backup target.



_Appears in:_
- [ConfigBackupStatus](#configbackupstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `totalBytes` _integer_ | TotalBytes is the total storage capacity in bytes, if known. |  | Optional: \{\} <br /> |
| `usedBytes` _integer_ | UsedBytes is the used storage in bytes, if known. |  | Optional: \{\} <br /> |
| `freeBytes` _integer_ | FreeBytes is the free storage in bytes, if known. |  | Optional: \{\} <br /> |
| `freePercent` _integer_ | FreePercent is the free storage percentage, if known. |  | Optional: \{\} <br /> |
| `thresholdBreached` _boolean_ | ThresholdBreached indicates whether the configured threshold currently blocks new backups. |  | Optional: \{\} <br /> |


#### ConfigBackupStorageThreshold



ConfigBackupStorageThreshold defines when the controller must stop writing additional backups.



_Appears in:_
- [ConfigBackupSpec](#configbackupspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `minFreeBytes` _integer_ | MinFreeBytes is the minimum number of free bytes required before a new backup can be written. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `minFreePercent` _integer_ | MinFreePercent is the minimum percentage of free storage required before a new backup can be written. |  | Maximum: 100 <br />Minimum: 0 <br />Optional: \{\} <br /> |


#### ConfigBackupType

_Underlying type:_ _string_

ConfigBackupType defines how the device should persist a configuration backup.

_Validation:_
- Enum: [Local Startup Remote]

_Appears in:_
- [ConfigBackupSpec](#configbackupspec)

| Field | Description |
| --- | --- |
| `Local` | ConfigBackupTypeLocal stores the running configuration in a device-local file path.<br /> |
| `Startup` | ConfigBackupTypeStartup stores the running configuration as the device startup configuration.<br /> |
| `Remote` | ConfigBackupTypeRemote uploads the running configuration to an S3-compatible object store.<br /> |


#### ConfigMapKeySelector



ConfigMapKeySelector contains enough information to select a key of a ConfigMap.



_Appears in:_
- [TemplateSource](#templatesource)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is unique within a namespace to reference a configmap resource. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `key` _string_ | Key is the of the entry in the configmap resource's `data` or `binaryData`<br />field to be used. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### ConfigMapReference



ConfigMapReference represents a ConfigMap Reference. It has enough information to retrieve a ConfigMap
in the referencing object's namespace.



_Appears in:_
- [ConfigMapKeySelector](#configmapkeyselector)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is unique within a namespace to reference a configmap resource. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### ConsoleConnection



ConsoleConnection is the Schema for the consoleconnections API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ConsoleConnection` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ConsoleConnectionSpec](#consoleconnectionspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ConsoleConnectionStatus](#consoleconnectionstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ConsoleConnectionSpec



ConsoleConnectionSpec defines the desired state of ConsoleConnection.



_Appears in:_
- [ConsoleConnection](#consoleconnection)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is a reference to the Device this console connection targets.<br />The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `endpoint` _[ConsoleEndpoint](#consoleendpoint)_ | Endpoint contains the console server connection details. |  | Required: \{\} <br /> |
| `verification` _[ConsoleVerification](#consoleverification)_ | Verification configures how the controller confirms the serial<br />line is alive and connected to the expected device. |  | Optional: \{\} <br /> |
| `schedule` _string_ | Schedule is an optional cron expression (e.g., "*/5 * * * *").<br />If omitted, the controller performs a one-shot check only once<br />for the resource; it does not re-execute on subsequent reconciliations.<br />If set, the controller checks periodically according to the schedule. |  | Optional: \{\} <br /> |
| `timeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Timeout is the maximum duration the controller waits for output on<br />the serial line before declaring the connection dead. | 30s | Optional: \{\} <br /> |


#### ConsoleConnectionStatus



ConsoleConnectionStatus defines the observed state of ConsoleConnection.



_Appears in:_
- [ConsoleConnection](#consoleconnection)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `lastCheckTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastCheckTime is the timestamp of the most recent check. |  | Optional: \{\} <br /> |
| `nextCheckTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | NextCheckTime is the next scheduled check. Only set when Schedule is configured. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions represent the current state of the ConsoleConnection resource.<br />The Ready condition reports the health of the console connection. |  | Optional: \{\} <br /> |


#### ConsoleEndpoint



ConsoleEndpoint contains the console server connection details.



_Appears in:_
- [ConsoleConnectionSpec](#consoleconnectionspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | Address is the console server address in IP:Port format.<br />The port identifies the serial line on the console server. |  | Pattern: `^(\d\{1,3\}\.)\{3\}\d\{1,3\}:\d\{1,5\}$` <br />Required: \{\} <br /> |
| `protocol` _[ConsoleProtocol](#consoleprotocol)_ | Protocol is the connection protocol. | SSH | Enum: [SSH] <br />Optional: \{\} <br /> |
| `secretRef` _[SecretReference](#secretreference)_ | SecretRef references a kubernetes.io/basic-auth secret containing<br />'username' and 'password' for the console server. |  | Required: \{\} <br /> |


#### ConsoleExpect



ConsoleExpect configures what the controller looks for in the serial output.



_Appears in:_
- [ConsoleVerification](#consoleverification)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `string` _string_ | String is a literal string to match in the serial output. |  | Optional: \{\} <br /> |
| `regex` _string_ | Regex is a regular expression to match in the serial output. |  | Optional: \{\} <br /> |


#### ConsoleProtocol

_Underlying type:_ _string_

ConsoleProtocol is the connection protocol used to reach the console server.

_Validation:_
- Enum: [SSH]

_Appears in:_
- [ConsoleEndpoint](#consoleendpoint)

| Field | Description |
| --- | --- |
| `SSH` |  |


#### ConsoleVerification



ConsoleVerification configures how the controller confirms the serial
line is alive and connected to the expected device.



_Appears in:_
- [ConsoleConnectionSpec](#consoleconnectionspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `strategy` _[ConsoleVerificationStrategy](#consoleverificationstrategy)_ | Strategy selects how the controller stimulates the serial line.<br />  Wait     — passively wait for output without sending anything.<br />  SendCRLF — send a carriage-return/line-feed to trigger a prompt or response.<br />  SendChar — send a single printable character to trigger a response.<br />Defaults to SendCRLF. | SendCRLF | Enum: [Wait SendCRLF SendChar] <br />Optional: \{\} <br /> |
| `char` _string_ | Char is the character to send when Strategy is SendChar.<br />Ignored for other strategies. |  | MaxLength: 1 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `expect` _[ConsoleExpect](#consoleexpect)_ | Expect configures what the controller looks for in the serial output.<br />If omitted, the controller matches the device hostname or serial number<br />from Device.Status. |  | Optional: \{\} <br /> |


#### ConsoleVerificationStrategy

_Underlying type:_ _string_

ConsoleVerificationStrategy selects how the controller stimulates the serial line.

_Validation:_
- Enum: [Wait SendCRLF SendChar]

_Appears in:_
- [ConsoleVerification](#consoleverification)

| Field | Description |
| --- | --- |
| `Wait` |  |
| `SendCRLF` |  |
| `SendChar` |  |


#### ControlProtocol







_Appears in:_
- [Aggregation](#aggregation)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[LACPMode](#lacpmode)_ | Mode defines the LACP mode for the aggregate interface. |  | Enum: [Active Passive Static] <br />Required: \{\} <br /> |


#### CryptographicAlgorithm

_Underlying type:_ _string_

CryptographicAlgorithm is the MKA key-derivation algorithm used for a pre-shared key.

_Validation:_
- Enum: [AES-128-CMAC AES-256-CMAC]

_Appears in:_
- [PreSharedKey](#presharedkey)

| Field | Description |
| --- | --- |
| `AES-128-CMAC` | AES128CMAC is the AES-128-CMAC key-derivation algorithm.<br /> |
| `AES-256-CMAC` | AES256CMAC is the AES-256-CMAC key-derivation algorithm.<br /> |


#### DFElectionMode

_Underlying type:_ _string_

DFElectionMode defines the Designated Forwarder election algorithm.

_Validation:_
- Enum: [Default HighestRandomWeight Preference]

_Appears in:_
- [DesignatedForwarder](#designatedforwarder)

| Field | Description |
| --- | --- |
| `Default` | DFElectionModeDefault uses the modulo-based DF election per RFC 7432 Section 8.5.<br /> |
| `HighestRandomWeight` | DFElectionModeHighestRandomWeight uses the HRW algorithm per RFC 8584.<br /> |
| `Preference` | DFElectionModePreference uses preference-based DF election per RFC 8584.<br /> |


#### DHCPRelay



DHCPRelay is the Schema for the DHCPRelays API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `DHCPRelay` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DHCPRelaySpec](#dhcprelayspec)_ |  |  | Required: \{\} <br /> |
| `status` _[DHCPRelayStatus](#dhcprelaystatus)_ |  |  | Optional: \{\} <br /> |


#### DHCPRelaySpec



DHCPRelaySpec defines the desired state of the DHCPRelay configuration for a single interface.
The migration path for existing DHCPRelay objects that use the deprecated InterfaceRefs field requires deleting those objects
and creating new ones using the new fields. Objects using the deprecated field InterfaceRefs likely replace the entire DHCPRelay tree and thus
would remove configuration for all interfaces, even for those that are not referenced.



_Appears in:_
- [DHCPRelay](#dhcprelay)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is a reference to the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration for this DHCPRelay.<br />If not specified the provider applies the target platform's default settings. |  | Optional: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to an interface resource on which to enable DHCP relay.<br />Immutable.<br />To be made non-pointer object and required once we remove the deprecated fields. |  | Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VrfRef is an optional reference to the VRF to use when relaying DHCP messages in the referenced interface(s). |  | Optional: \{\} <br /> |
| `servers` _string array_ | Servers is a list of DHCP server addresses to which DHCP messages will be relayed.<br />Only IPv4 addresses are currently supported. |  | MinItems: 1 <br />items:Format: ipv4 <br />Required: \{\} <br /> |
| `interfaceRefs` _[LocalObjectReference](#localobjectreference) array_ | Deprecated: Use field `InterfaceRef` instead. |  | MinItems: 1 <br />Optional: \{\} <br /> |


#### DHCPRelayStatus



DHCPRelayStatus defines the observed state of DHCPRelay.



_Appears in:_
- [DHCPRelay](#dhcprelay)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the DHCPRelay resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />Standard condition types include:<br />- "Available": the resource is fully functional<br />- "Progressing": the resource is being created or updated<br />- "Degraded": the resource failed to reach or maintain its desired state<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### DNS



DNS is the Schema for the dns API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `DNS` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DNSSpec](#dnsspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[DNSStatus](#dnsstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### DNSSpec



DNSSpec defines the desired state of DNS



_Appears in:_
- [DNS](#dns)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the DNS to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether DNS is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `domain` _string_ | Default domain name that the device uses to complete unqualified hostnames. |  | Format: hostname <br />MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `servers` _[NameServer](#nameserver) array_ | A list of DNS servers to use for address resolution. |  | MaxItems: 6 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | Source interface for all DNS traffic. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### DNSStatus



DNSStatus defines the observed state of DNS.



_Appears in:_
- [DNS](#dns)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the DNS. |  | Optional: \{\} <br /> |


#### DesignatedForwarder



DesignatedForwarder configures the DF election parameters for an Ethernet Segment.



_Appears in:_
- [EthernetSegmentSpec](#ethernetsegmentspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `electionMode` _[DFElectionMode](#dfelectionmode)_ | ElectionMode selects the DF election algorithm. | Default | Enum: [Default HighestRandomWeight Preference] <br />Optional: \{\} <br /> |
| `electionWaitTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | ElectionWaitTime is the DF election hold timer. The PE waits this<br />duration before selecting the DF based on highest preference.<br />Only applicable when ElectionMode is Preference. |  | Optional: \{\} <br /> |


#### Device



Device is the Schema for the devices API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Device` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DeviceSpec](#devicespec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  |  |
| `status` _[DeviceStatus](#devicestatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  |  |


#### DevicePhase

_Underlying type:_ _string_

DevicePhase represents the current phase of the Device as it's being provisioned and managed by the operator.

_Validation:_
- Enum: [Pending Provisioning Running Failed Provisioned]

_Appears in:_
- [DeviceStatus](#devicestatus)

| Field | Description |
| --- | --- |
| `Pending` | DevicePhasePending indicates that the device is pending and has not yet been provisioned.<br /> |
| `Provisioning` | DevicePhaseProvisioning indicates that the device is being provisioned.<br /> |
| `Provisioned` | DevicePhaseProvisioned indicates that the device provisioning has completed and the operator is performing post-provisioning tasks.<br /> |
| `Running` | DevicePhaseRunning indicates that the device has been successfully provisioned and is now ready for use.<br /> |
| `Failed` | DevicePhaseFailed indicates that the device provisioning has failed.<br /> |


#### DevicePort







_Appears in:_
- [DeviceStatus](#devicestatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the name of the port. |  | Required: \{\} <br /> |
| `type` _string_ | Type is the type of the port, e.g. "10g". |  | Optional: \{\} <br /> |
| `supportedSpeedsGbps` _integer array_ | SupportedSpeedsGbps is the list of supported speeds in Gbps for this port. |  | Optional: \{\} <br /> |
| `transceiver` _string_ | Transceiver is the type of transceiver plugged into the port, if any. |  | Optional: \{\} <br /> |
| `interfaceName` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is the reference to the corresponding Interface resource<br />configuring this port, if any. |  | Optional: \{\} <br /> |


#### DeviceSpec



DeviceSpec defines the desired state of Device.



_Appears in:_
- [Device](#device)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `paused` _boolean_ | Paused can be used to prevent controllers from processing the Device and its associated objects. | false | Optional: \{\} <br /> |
| `endpoint` _[Endpoint](#endpoint)_ | Endpoint contains the connection information for the device. |  | Required: \{\} <br /> |
| `provider` _string_ | Provider identifies the provider implementation used to reconcile this Device and all CRDs that reference it.<br />Immutable. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `provisioning` _[Provisioning](#provisioning)_ | Provisioning is an optional configuration for the device provisioning process.<br />It can be used to provide initial configuration templates or scripts that are applied during the device provisioning. |  | Optional: \{\} <br /> |


#### DeviceStatus



DeviceStatus defines the observed state of Device.



_Appears in:_
- [Device](#device)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _[DevicePhase](#devicephase)_ | Phase represents the current phase of the Device. | Pending | Enum: [Pending Provisioning Running Failed Provisioned] <br />Required: \{\} <br /> |
| `provider` _string_ | Provider is the shortened name of the provider implementation used to reconcile the Device. |  | Optional: \{\} <br /> |
| `hostname` _string_ | Hostname is the hostname of the Device. |  | Optional: \{\} <br /> |
| `manufacturer` _string_ | Manufacturer is the manufacturer of the Device. |  | Optional: \{\} <br /> |
| `model` _string_ | Model is the model identifier of the Device. |  | Optional: \{\} <br /> |
| `serialNumber` _string_ | SerialNumber is the serial number of the Device. |  | Optional: \{\} <br /> |
| `firmwareVersion` _string_ | FirmwareVersion is the firmware version running on the Device. |  | Optional: \{\} <br /> |
| `lastRebootTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastRebootTime is the timestamp of the last reboot of the Device, if known. |  | Optional: \{\} <br /> |
| `provisioning` _[ProvisioningInfo](#provisioninginfo) array_ | Provisioning is the list of provisioning attempts for the Device. |  | Optional: \{\} <br /> |
| `ports` _[DevicePort](#deviceport) array_ | Ports is the list of ports on the Device. |  | Optional: \{\} <br /> |
| `portSummary` _string_ | PortSummary shows a summary of the port configured, grouped by type, e.g. "1/4 (10g), 3/64 (100g)". |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Device. |  | Optional: \{\} <br /> |


#### ESIType

_Underlying type:_ _string_

ESIType defines the ESI derivation method per RFC 7432 Section 5.

_Validation:_
- Enum: [Arbitrary LACP MST MAC RouterID AS]

_Appears in:_
- [EthernetSegmentSpec](#ethernetsegmentspec)
- [EthernetSegmentStatus](#ethernetsegmentstatus)

| Field | Description |
| --- | --- |
| `Arbitrary` | ESITypeArbitrary indicates an operator-configured ESI value (Type 0).<br /> |
| `LACP` | ESITypeLACP indicates a LACP-based ESI derived from CE system MAC and port key (Type 1).<br /> |
| `MST` | ESITypeMST indicates a bridge-protocol-based ESI derived from root bridge parameters (Type 2).<br /> |
| `MAC` | ESITypeMAC indicates a MAC-based ESI derived from system MAC and local discriminator (Type 3).<br /> |
| `RouterID` | ESITypeRouterID indicates a router-ID-based ESI (Type 4).<br /> |
| `AS` | ESITypeAS indicates an AS-number-based ESI (Type 5).<br /> |


#### EVPNInstance



EVPNInstance is the Schema for the evpninstances API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `EVPNInstance` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[EVPNInstanceSpec](#evpninstancespec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[EVPNInstanceStatus](#evpninstancestatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### EVPNInstanceSpec



EVPNInstanceSpec defines the desired state of EVPNInstance

It models an EVPN instance (EVI) context on a single network device based on VXLAN encapsulation and the VLAN-based service type defined in [RFC 8365].
[RFC 8365]: https://datatracker.ietf.org/doc/html/rfc8365



_Appears in:_
- [EVPNInstance](#evpninstance)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the EVPNInstance to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `vni` _integer_ | VNI is the VXLAN Network Identifier.<br />Immutable. |  | Maximum: 1.6777214e+07 <br />Minimum: 1 <br />Required: \{\} <br /> |
| `type` _[EVPNInstanceType](#evpninstancetype)_ | Type specifies the EVPN instance type.<br />Immutable. |  | Enum: [Bridged Routed] <br />Required: \{\} <br /> |
| `multicastGroupAddress` _string_ | MulticastGroupAddress specifies the IPv4 multicast group address used for BUM (Broadcast, Unknown unicast, Multicast) traffic.<br />The address must be in the valid multicast range (224.0.0.0 - 239.255.255.255). |  | Format: ipv4 <br />Optional: \{\} <br /> |
| `routeDistinguisher` _string_ | RouteDistinguisher is the route distinguisher for the EVI.<br />This field is only applicable when Type is Bridged (MAC-VRF).<br />For Routed type, the route distinguisher is configured on the referenced VRF instead.<br />Set to "Auto" for automatic derivation (equivalent to "rd auto").<br />Formats supported:<br /> - "Auto" (automatic derivation)<br /> - Type 0: ASN(0-65535):Number(0-4294967295)<br /> - Type 1: IPv4:Number(0-65535)<br /> - Type 2: ASN(65536-4294967295):Number(0-65535) |  | Optional: \{\} <br /> |
| `routeTargets` _[EVPNRouteTarget](#evpnroutetarget) array_ | RouteTargets is the list of route targets for the EVI. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `vlanRef` _[LocalObjectReference](#localobjectreference)_ | VLANRef is a reference to a VLAN resource for which this EVPNInstance builds the MAC-VRF.<br />This field is only applicable when Type is Bridged (L2VNI).<br />The VLAN resource must exist in the same namespace.<br />Immutable. |  | Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VRFRef is a reference to a VRF resource for which this EVPNInstance provides the L3VNI.<br />This field is only applicable when Type is Routed (L3VNI).<br />The VRF resource must exist in the same namespace.<br />Immutable. |  | Optional: \{\} <br /> |
| `suppressARP` _boolean_ | SuppressARP overrides the NVE-level ARP suppression setting for this VNI.<br />When unset, the NVE-level SuppressARP setting takes precedence. |  | Optional: \{\} <br /> |


#### EVPNInstanceStatus



EVPNInstanceStatus defines the observed state of EVPNInstance.



_Appears in:_
- [EVPNInstance](#evpninstance)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the EVPNInstance. |  | Optional: \{\} <br /> |


#### EVPNInstanceType

_Underlying type:_ _string_

EVPNInstanceType defines the type of EVPN instance.

_Validation:_
- Enum: [Bridged Routed]

_Appears in:_
- [EVPNInstanceSpec](#evpninstancespec)

| Field | Description |
| --- | --- |
| `Bridged` | EVPNInstanceTypeBridged represents an L2VNI (MAC-VRF) EVPN instance.<br />Corresponds to OpenConfig network-instance type L2VSI.<br /> |
| `Routed` | EVPNInstanceTypeRouted represents an L3VNI (IP-VRF) EVPN instance.<br />Corresponds to OpenConfig network-instance type L3VRF.<br /> |


#### EVPNRouteTarget







_Appears in:_
- [EVPNInstanceSpec](#evpninstancespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `value` _string_ | Value is the route target value, must have the format as RouteDistinguisher. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `action` _[RouteTargetAction](#routetargetaction)_ | Action defines whether the route target is imported, exported, or both. |  | Enum: [Import Export Both] <br />Required: \{\} <br /> |


#### EncapType

_Underlying type:_ _string_

EncapType represents the encapsulation type used for a subinterface.

_Validation:_
- Enum: [802.1q 802.1ad]

_Appears in:_
- [Encapsulation](#encapsulation)

| Field | Description |
| --- | --- |
| `802.1q` | EncapsulationTypeDot1Q indicates IEEE 802.1Q encapsulation.<br /> |
| `802.1ad` | EncapsulationTypeQinQ indicates IEEE 802.1ad encapsulation.<br /> |


#### Encapsulation



Encapsulation defines config for an L3 subinterface.



_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[EncapType](#encaptype)_ |  |  | Enum: [802.1q 802.1ad] <br />Required: \{\} <br /> |
| `tag` _integer_ |  |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `innerTag` _integer_ | InnerTag specifies the inner VLAN ID for QinQ encapsulation.<br />Only applicable when Type is set to "QinQ". |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `outerTag` _integer_ | OuterTag specifies the outer VLAN ID for QinQ encapsulation.<br />Only applicable when Type is set to "QinQ". |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### EncryptionAlgorithm

_Underlying type:_ _string_

EncryptionAlgorithm defines the supported encryption algorithms for remote backups.

_Validation:_
- Enum: [AES-256-GCM ChaCha20-Poly1305]

_Appears in:_
- [ConfigBackupEncryption](#configbackupencryption)
- [ConfigBackupRunStatus](#configbackuprunstatus)

| Field | Description |
| --- | --- |
| `AES-256-GCM` | EncryptionAES256GCM uses AES-256 in GCM mode. Key must be 32 bytes.<br /> |
| `ChaCha20-Poly1305` | EncryptionChaCha20Poly1305 uses ChaCha20-Poly1305. Key must be 32 bytes.<br /> |


#### Endpoint



Endpoint contains the connection information for the device.



_Appears in:_
- [DeviceSpec](#devicespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | Address is the management address of the device provided in IP:Port format. |  | Pattern: `^(\d\{1,3\}\.)\{3\}\d\{1,3\}:\d\{1,5\}$` <br />Required: \{\} <br /> |
| `secretRef` _[SecretReference](#secretreference)_ | SecretRef is name of the authentication secret for the device containing the username and password.<br />The secret must be of type kubernetes.io/basic-auth and as such contain the following keys: 'username' and 'password'. |  | Optional: \{\} <br /> |
| `tls` _[TLS](#tls)_ | Transport credentials for grpc connection to the switch. |  | Optional: \{\} <br /> |


#### Ethernet



Ethernet defines the ethernet-specific configuration for physical interfaces.



_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `fecMode` _[FECMode](#fecmode)_ | FECMode specifies the Forward Error Correction mode for the interface.<br />FEC provides error detection and correction at the physical layer, improving link reliability.<br />When not specified, the FEC mode defaults to "auto" where the device negotiates the appropriate mode. |  | Enum: [FC RS528 Disabled] <br />Optional: \{\} <br /> |


#### EthernetSegment



EthernetSegment is the Schema for the ethernetsegments API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `EthernetSegment` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[EthernetSegmentSpec](#ethernetsegmentspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[EthernetSegmentStatus](#ethernetsegmentstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### EthernetSegmentSpec



EthernetSegmentSpec defines the desired state of EthernetSegment.

It models an EVPN Ethernet Segment for multihoming as defined in [RFC 7432] Section 5.
An Ethernet Segment associates an Aggregate interface with a 10-byte Ethernet Segment
Identifier (ESI), enabling multi-homed CE connectivity.
[RFC 7432]: https://datatracker.ietf.org/doc/html/rfc7432



_Appears in:_
- [EthernetSegment](#ethernetsegment)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this Ethernet Segment. |  | Optional: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is the name of the Interface this Ethernet Segment is associated with.<br />The Interface must be of type Aggregate and belong to the same Device.<br />Immutable. |  | Required: \{\} <br /> |
| `esiType` _[ESIType](#esitype)_ | ESIType selects the ESI derivation method (RFC 7432 Section 5).<br />When Arbitrary (Type 0), ESI must be provided explicitly.<br />When LACP or MST (Types 1, 2), ESI is always auto-derived (ESI field must be omitted).<br />When MAC, RouterID, or AS (Types 3-5), ESI may be explicit or auto-derived. | Arbitrary | Enum: [Arbitrary LACP MST MAC RouterID AS] <br />Required: \{\} <br /> |
| `esi` _string_ | ESI is the 10-byte Ethernet Segment Identifier in colon-separated hex notation<br />(e.g., "00:11:22:33:44:55:66:77:88:01"). Must not be all-zeros or all-ones (reserved per RFC 7432).<br />Required when ESIType is Arbitrary. Must be omitted when ESIType is LACP or MST.<br />Optional for MAC, RouterID, and AS types (omit to auto-derive on the device). |  | Pattern: `^([0-9a-fA-F]\{2\}:)\{9\}[0-9a-fA-F]\{2\}$` <br />Optional: \{\} <br /> |
| `redundancyMode` _[RedundancyMode](#redundancymode)_ | RedundancyMode defines the multi-homing forwarding model for this Ethernet Segment<br />as defined in RFC 7432 Section 14.1. | AllActive | Enum: [AllActive SingleActive] <br />Optional: \{\} <br /> |
| `designatedForwarder` _[DesignatedForwarder](#designatedforwarder)_ | DesignatedForwarder configures the Designated Forwarder election for this<br />Ethernet Segment (RFC 7432 Section 8.5, RFC 8584). |  | Optional: \{\} <br /> |


#### EthernetSegmentStatus



EthernetSegmentStatus defines the observed state of EthernetSegment.



_Appears in:_
- [EthernetSegment](#ethernetsegment)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ |  |  | Optional: \{\} <br /> |
| `esi` _string_ | ESI is the realized 10-byte Ethernet Segment Identifier on the device,<br />in colon-separated hex notation. Populated from spec or read back from<br />device when auto-generated. |  | Optional: \{\} <br /> |
| `esiType` _[ESIType](#esitype)_ | ESIType is the ESI derivation type parsed from the first byte of ESI. |  | Enum: [Arbitrary LACP MST MAC RouterID AS] <br />Optional: \{\} <br /> |


#### FECMode

_Underlying type:_ _string_

FECMode represents the Forward Error Correction mode for Ethernet Interfaces.

_Validation:_
- Enum: [FC RS528 Disabled]

_Appears in:_
- [Ethernet](#ethernet)

| Field | Description |
| --- | --- |
| `FC` | FECModeFC indicates IEEE 802.3 Clause 74 Fire Code FEC for NRZ modulation (<100G).<br /> |
| `RS528` | FECModeRS528 indicates IEEE 802.3 Clause 91 Reed-Solomon FEC (528,514) for NRZ modulation.<br /> |
| `Disabled` | FECModeDisabled indicates FEC is administratively disabled.<br /> |


#### GNMI







_Appears in:_
- [GRPC](#grpc)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `maxConcurrentCall` _integer_ | The maximum number of concurrent gNMI calls that can be made to the gRPC server on the switch for each VRF.<br />Configure a limit from 1 through 16. The default limit is 8. | 8 | ExclusiveMaximum: false <br />Maximum: 16 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `keepAliveTimeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Configure the keepalive timeout for inactive or unauthorized connections.<br />The gRPC agent is expected to periodically send an empty response to the client, on which the client is expected to respond with an empty request.<br />If the client does not respond within the keepalive timeout, the gRPC agent should close the connection.<br />The default interval value is 10 minutes. | 10m | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br />Type: string <br />Optional: \{\} <br /> |


#### GRPC







_Appears in:_
- [ManagementAccessSpec](#managementaccessspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enable or disable the gRPC server on the device.<br />If not specified, the gRPC server is enabled by default. | true | Optional: \{\} <br /> |
| `port` _integer_ | The TCP port on which the gRPC server should listen.<br />The range of port-id is from 1024 to 65535.<br />Port 9339 is the default. | 9339 | ExclusiveMaximum: false <br />Maximum: 65535 <br />Minimum: 1024 <br />Optional: \{\} <br /> |
| `serverName` _string_ | Name of the gRPC server instance on the device.<br />If not specified, defaults to "gnmi" on OpenConfig devices.<br />Not supported on Cisco NX-OS devices.<br />Immutable once set. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `certificateId` _string_ | Name of the certificate that is associated with the gRPC service.<br />The certificate is provisioned through other interfaces on the device,<br />such as e.g. the gNOI certificate management service. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vrfName` _string_ | Enable the gRPC agent to accept incoming (dial-in) RPC requests from a given vrf. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `gnmi` _[GNMI](#gnmi)_ | Additional gNMI configuration for the gRPC server.<br />This may not be supported by all devices. | \{ keepAliveTimeout:10m maxConcurrentCall:8 \} | Optional: \{\} <br /> |


#### HostReachabilityType

_Underlying type:_ _string_

HostReachabilityType defines the method used for host reachability.

_Validation:_
- Enum: [FloodAndLearn BGP]

_Appears in:_
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)

| Field | Description |
| --- | --- |
| `BGP` | HostReachabilityTypeBGP uses BGP EVPN control-plane for MAC/IP advertisement.<br /> |
| `FloodAndLearn` | HostReachabilityTypeFloodAndLearn uses data-plane learning for MAC addresses.<br /> |


#### IPAddr



IPAddr represents a single IP address (IPv4 or IPv6).

_Validation:_
- Format: ip
- Type: string

_Appears in:_
- [IPAddressSpec](#ipaddressspec)
- [PingProbe](#pingprobe)
- [SetNextHopAction](#setnexthopaction)



#### IPPrefix



IPPrefix represents an IP prefix in CIDR notation.
It is used to define a range of IP addresses in a network.

_Validation:_
- Format: cidr
- Type: string

_Appears in:_
- [ACLEntry](#aclentry)
- [AnycastRendezvousPoint](#anycastrendezvouspoint)
- [BGPAggregateAddress](#bgpaggregateaddress)
- [BGPPeerSpec](#bgppeerspec)
- [FabricBUMSpec](#fabricbumspec)
- [IPAddressPoolSpec](#ipaddresspoolspec)
- [IPPrefixPoolSpec](#ipprefixpoolspec)
- [IPPrefixSpec](#ipprefixspec)
- [IPv4](#ipv4)
- [InterconnectInterface](#interconnectinterface)
- [InterfaceIPv4](#interfaceipv4)
- [InterfaceIPv6](#interfaceipv6)
- [MulticastGroups](#multicastgroups)
- [Peering](#peering)
- [PrefixEntry](#prefixentry)
- [RendezvousPoint](#rendezvouspoint)
- [RoutePresenceProbe](#routepresenceprobe)
- [StaticRouteSpec](#staticroutespec)



#### ISIS



ISIS is the Schema for the isis API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ISIS` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ISISSpec](#isisspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ISISStatus](#isisstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ISISLevel

_Underlying type:_ _string_

ISISLevel represents the level of an ISIS instance.

_Validation:_
- Enum: [Level1 Level2 Level1-2]

_Appears in:_
- [ISISSpec](#isisspec)

| Field | Description |
| --- | --- |
| `Level1` |  |
| `Level2` |  |
| `Level1-2` |  |


#### ISISSpec



ISISSpec defines the desired state of ISIS



_Appears in:_
- [ISIS](#isis)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the ISIS to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the ISIS instance is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `instance` _string_ | Instance is the name of the ISIS instance. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `networkEntityTitle` _string_ | NetworkEntityTitle is the NET of the ISIS instance. |  | Pattern: `^[a-fA-F0-9]\{2\}(\.[a-fA-F0-9]\{4\})\{3,9\}\.[a-fA-F0-9]\{2\}$` <br />Required: \{\} <br /> |
| `type` _[ISISLevel](#isislevel)_ | Type indicates the level of the ISIS instance. |  | Enum: [Level1 Level2 Level1-2] <br />Required: \{\} <br /> |
| `overloadBit` _[OverloadBit](#overloadbit)_ | OverloadBit indicates the overload bit of the ISIS instance. | Never | Enum: [Always Never OnStartup] <br />Optional: \{\} <br /> |
| `addressFamilies` _[AddressFamily](#addressfamily) array_ | AddressFamilies is a list of address families for the ISIS instance. |  | Enum: [IPv4Unicast IPv6Unicast] <br />MaxItems: 2 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `interfaceRefs` _[LocalObjectReference](#localobjectreference) array_ | InterfaceRefs is a list of interfaces that are part of the ISIS instance. |  | Optional: \{\} <br /> |


#### ISISStatus



ISISStatus defines the observed state of ISIS.



_Appears in:_
- [ISIS](#isis)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the ISIS. |  | Optional: \{\} <br /> |


#### Image







_Appears in:_
- [Provisioning](#provisioning)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | URL is the location of the image to be used for provisioning. |  | Required: \{\} <br /> |
| `checksum` _string_ | Checksum is the checksum of the image for verification.<br />kubebuilder:validation:MinLength=1 |  | Required: \{\} <br /> |
| `checksumType` _[ChecksumType](#checksumtype)_ | ChecksumType is the type of the checksum (e.g., sha256, md5). | MD5 | Enum: [SHA256 MD5] <br />Required: \{\} <br /> |


#### IndexRange



IndexRange represents an inclusive range of indices.

_Validation:_
- Pattern: `^[0-9]+(\.\.[0-9]+)?$`
- Type: string
- XIntOrString: {}

_Appears in:_
- [IndexPoolSpec](#indexpoolspec)
- [Switchport](#switchport)



#### Interface



Interface is the Schema for the interfaces API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Interface` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[InterfaceSpec](#interfacespec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[InterfaceStatus](#interfacestatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### InterfaceIPv4



InterfaceIPv4 defines the IPv4 configuration for an interface.



_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `addresses` _[IPPrefix](#ipprefix) array_ | Addresses defines the list of IPv4 addresses assigned to the interface.<br />The first address in the list is considered the primary address,<br />and any additional addresses are considered secondary addresses. |  | Format: cidr <br />MinItems: 1 <br />Type: string <br />Optional: \{\} <br /> |
| `unnumbered` _[InterfaceIPv4Unnumbered](#interfaceipv4unnumbered)_ | Unnumbered defines the unnumbered interface configuration.<br />When specified, the interface borrows the IP address from another interface. |  | Optional: \{\} <br /> |
| `anycastGateway` _boolean_ | AnycastGateway enables distributed anycast gateway functionality.<br />When enabled, this interface uses the virtual MAC configured in the<br />device's NVE resource for active-active default gateway redundancy.<br />Only applicable for RoutedVLAN interfaces in EVPN/VXLAN fabrics. | false | Optional: \{\} <br /> |


#### InterfaceIPv4Unnumbered



InterfaceIPv4Unnumbered defines the unnumbered interface configuration.
An unnumbered interface borrows the IP address from another interface,
allowing the interface to function without its own IP address assignment.



_Appears in:_
- [InterfaceIPv4](#interfaceipv4)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to the interface from which to borrow the IP address.<br />The referenced interface must exist and have at least one IPv4 address configured. |  | Required: \{\} <br /> |


#### InterfaceIPv6



InterfaceIPv6 defines the IPv6 configuration for an interface.



_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `addresses` _[IPPrefix](#ipprefix) array_ | Addresses defines the list of global unicast IPv6 addresses assigned to<br />the interface. Unlike IPv4, all addresses are equal, there is no primary<br />or secondary distinction.<br />Link-local addresses cannot be assigned here, they are configured through<br />UseLinkLocalOnly. |  | Format: cidr <br />MinItems: 1 <br />Type: string <br />Optional: \{\} <br /> |
| `useLinkLocalOnly` _boolean_ | UseLinkLocalOnly configures the interface to operate with only its<br />automatically generated IPv6 link-local address, without assigning a<br />global address. This is what unnumbered, interface-based BGP peering<br />requires in order to discover neighbours over their link-local address. |  | Optional: \{\} <br /> |


#### InterfaceSource



InterfaceSource identifies a interface either by literal name or by reference to a managed Interface resource.
Exactly one of Name or InterfaceRef must be specified.



_Appears in:_
- [PingProbe](#pingprobe)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the literal interface name on the device (e.g., "mgmt0", "Loopback0").<br />Use this for interfaces that are not managed as Interface resources. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef references a managed Interface resource in the same namespace.<br />The controller resolves the device interface name from this resource. |  | Optional: \{\} <br /> |


#### InterfaceSpec



InterfaceSpec defines the desired state of Interface.



_Appears in:_
- [Interface](#interface)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the Interface to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the name of the interface. |  | MaxLength: 255 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the interface is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `description` _string_ | Description provides a human-readable description of the interface. |  | MaxLength: 255 <br />Optional: \{\} <br /> |
| `type` _[InterfaceType](#interfacetype)_ | Type indicates the type of the interface. |  | Enum: [Physical Loopback Aggregate RoutedVLAN Subinterface] <br />Required: \{\} <br /> |
| `mtu` _integer_ | MTU (Maximum Transmission Unit) specifies the size of the largest packet that can be sent over the interface. |  | Maximum: 9216 <br />Minimum: 576 <br />Optional: \{\} <br /> |
| `switchport` _[Switchport](#switchport)_ | Switchport defines the switchport configuration for the interface.<br />This is only applicable for Ethernet and Aggregate interfaces. |  | Optional: \{\} <br /> |
| `ipv4` _[InterfaceIPv4](#interfaceipv4)_ | IPv4 defines the IPv4 configuration for the interface. |  | Optional: \{\} <br /> |
| `ipv6` _[InterfaceIPv6](#interfaceipv6)_ | IPv6 defines the IPv6 configuration for the interface. |  | Optional: \{\} <br /> |
| `aggregation` _[Aggregation](#aggregation)_ | Aggregation defines the aggregation (bundle) configuration for the interface.<br />This is only applicable for interfaces of type Aggregate. |  | Optional: \{\} <br /> |
| `vlanRef` _[LocalObjectReference](#localobjectreference)_ | VlanRef is a reference to the VLAN resource that this interface provides routing for.<br />This is only applicable for interfaces of type RoutedVLAN.<br />The referenced VLAN must exist in the same namespace. |  | Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VrfRef is a reference to the VRF resource that this interface belongs to.<br />If not specified, the interface will be part of the default VRF.<br />This is only applicable for Layer 3 interfaces.<br />The referenced VRF must exist in the same namespace. |  | Optional: \{\} <br /> |
| `bfd` _[BFD](#bfd)_ | BFD defines the Bidirectional Forwarding Detection configuration for the interface.<br />BFD is only applicable for Layer 3 interfaces. |  | Optional: \{\} <br /> |
| `ethernet` _[Ethernet](#ethernet)_ | Ethernet defines the ethernet-specific configuration for physical interfaces.<br />This configuration is only applicable to Physical interfaces.<br />When omitted, ethernet parameters use their default values (e.g., FEC mode defaults to auto). |  | Optional: \{\} <br /> |
| `encapsulation` _[Encapsulation](#encapsulation)_ | Encapsulation defines the subinterfaces config for an L3 interface. |  | Optional: \{\} <br /> |
| `parentInterfaceRef` _[LocalObjectReference](#localobjectreference)_ | ParentInterfaceRef is a reference to the parent interface for this subinterface.<br />Required if the interface type is Subinterface. Must not be set for other interface types. |  | Optional: \{\} <br /> |


#### InterfaceStatus



InterfaceStatus defines the observed state of Interface.



_Appears in:_
- [Interface](#interface)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Interface. |  | Optional: \{\} <br /> |
| `memberOf` _[LocalObjectReference](#localobjectreference)_ | MemberOf references the aggregate interface this interface is a member of, if any.<br />This field only applies to physical interfaces that are part of an aggregate interface. |  | Optional: \{\} <br /> |
| `neighbors` _[Neighbor](#neighbor) array_ | Neighbors contains a list of neighbor interfaces connected to this interface and discovered with LLDP.<br />If a single interface has multiple neighbor adjacencies, we validate each adjacency against the same one label/annotation. |  | Optional: \{\} <br /> |


#### InterfaceType

_Underlying type:_ _string_

InterfaceType represents the type of the interface.

_Validation:_
- Enum: [Physical Loopback Aggregate RoutedVLAN Subinterface]

_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description |
| --- | --- |
| `Physical` | InterfaceTypePhysical indicates that the interface is a physical/ethernet interface.<br /> |
| `Loopback` | InterfaceTypeLoopback indicates that the interface is a loopback interface.<br /> |
| `Aggregate` | InterfaceTypeAggregate indicates that the interface is an aggregate (bundle) interface.<br /> |
| `RoutedVLAN` | InterfaceTypeRoutedVLAN indicates that the interface is a routed VLAN interface (SVI/IRB).<br /> |
| `Subinterface` | InterfaceTypeSubinterface indicates that the interface is a subinterface of an interface.<br /> |


#### LACPMode

_Underlying type:_ _string_

LACPMode represents the LACP mode of an interface.

_Validation:_
- Enum: [Active Passive Static]

_Appears in:_
- [ControlProtocol](#controlprotocol)

| Field | Description |
| --- | --- |
| `Active` | LACPModeActive indicates that LACP is in active mode.<br /> |
| `Passive` | LACPModePassive indicates that LACP is in passive mode.<br /> |
| `Static` | LACPModeStatic indicates a static port-channel with no LACP (mode on).<br /> |


#### LLDP



LLDP is the Schema for the lldps API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `LLDP` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[LLDPSpec](#lldpspec)_ |  |  | Required: \{\} <br /> |
| `status` _[LLDPStatus](#lldpstatus)_ |  |  | Optional: \{\} <br /> |


#### LLDPInterface







_Appears in:_
- [LLDPSpec](#lldpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether LLDP is administratively up or down on this interface.<br />This will be ignored if LLDP is configured to be administratively down system-wide. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |


#### LLDPSpec



LLDPSpec defines the desired state of LLDP



_Appears in:_
- [LLDP](#lldp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration for this LLDP.<br />If not specified the provider applies the target platform's default settings. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether LLDP is system-wide administratively up or down. |  | Enum: [Up Down] <br />Required: \{\} <br /> |
| `interfaceRefs` _[LLDPInterface](#lldpinterface) array_ | InterfaceRefs is a list of interfaces and their LLDP configuration.<br />Interfaces not listed here are left at the platform default, which<br />on all supported platforms is LLDP enabled. To disable LLDP on<br />specific interfaces, add them with adminState set to Down. |  | Optional: \{\} <br /> |


#### LLDPStatus



LLDPStatus defines the observed state of LLDP.



_Appears in:_
- [LLDP](#lldp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the LLDP resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />Standard condition types include:<br />- "Available": the resource is fully functional<br />- "Progressing": the resource is being created or updated<br />- "Degraded": the resource failed to reach or maintain its desired state<br />The status of each condition is one of True, False, or Unknown. |  | Optional: \{\} <br /> |


#### LocalAS



LocalAS defines the local AS configuration and how it factors in BGP announcements.



_Appears in:_
- [BGPPeerSpec](#bgppeerspec)
- [Peering](#peering)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber specifies a local AS number to present in BGP sessions with this peer. |  | Required: \{\} <br /> |
| `prependLocalAS` _boolean_ | PrependLocalAS specifies whether to prepend the local AS number to updates received from this peer. | true | Optional: \{\} <br /> |
| `prependGlobalAS` _boolean_ | PrependGlobalAS specifies whether to prepend the global AS number to updates sent to this neighbor. | true | Optional: \{\} <br /> |


#### LocalObjectReference



LocalObjectReference contains enough information to locate a
referenced object inside the same namespace.



_Appears in:_
- [AAASpec](#aaaspec)
- [AccessControlListSpec](#accesscontrollistspec)
- [Aggregation](#aggregation)
- [BGPAggregateAttributeMap](#bgpaggregateattributemap)
- [BGPPeerAddressFamily](#bgppeeraddressfamily)
- [BGPPeerLocalAddress](#bgppeerlocaladdress)
- [BGPPeerReference](#bgppeerreference)
- [BGPPeerSpec](#bgppeerspec)
- [BGPRedistributeDirectRoutes](#bgpredistributedirectroutes)
- [BGPRedistributeStaticRoutes](#bgpredistributestaticroutes)
- [BGPSpec](#bgpspec)
- [BannerSpec](#bannerspec)
- [BorderGatewaySpec](#bordergatewayspec)
- [CertificateSpec](#certificatespec)
- [CommunitySetMatchCondition](#communitysetmatchcondition)
- [CommunitySetSpec](#communitysetspec)
- [ConfigBackupSpec](#configbackupspec)
- [ConsoleConnectionSpec](#consoleconnectionspec)
- [DHCPRelaySpec](#dhcprelayspec)
- [DNSSpec](#dnsspec)
- [DevicePort](#deviceport)
- [EVPNInstanceSpec](#evpninstancespec)
- [EthernetSegmentSpec](#ethernetsegmentspec)
- [ExternalPeeringSpec](#externalpeeringspec)
- [FabricLoopbacksSpec](#fabricloopbacksspec)
- [FabricUnderlayAddressingSpec](#fabricunderlayaddressingspec)
- [ISISSpec](#isisspec)
- [InterconnectInterface](#interconnectinterface)
- [InterconnectInterfaceReference](#interconnectinterfacereference)
- [InterconnectSpec](#interconnectspec)
- [InterfaceIPv4Unnumbered](#interfaceipv4unnumbered)
- [InterfaceSource](#interfacesource)
- [InterfaceSpec](#interfacespec)
- [InterfaceStatus](#interfacestatus)
- [KeepAlive](#keepalive)
- [LLDPInterface](#lldpinterface)
- [LLDPSpec](#lldpspec)
- [MacSecSpec](#macsecspec)
- [ManagementAccessSpec](#managementaccessspec)
- [NTPSpec](#ntpspec)
- [NetworkAttachmentInterfaceStatus](#networkattachmentinterfacestatus)
- [NetworkAttachmentSpec](#networkattachmentspec)
- [NetworkSpec](#networkspec)
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)
- [NextHop](#nexthop)
- [OSPFInterface](#ospfinterface)
- [OSPFNeighbor](#ospfneighbor)
- [OSPFRedistributeDirectRoutes](#ospfredistributedirectroutes)
- [OSPFSpec](#ospfspec)
- [PIMInterface](#piminterface)
- [PIMSpec](#pimspec)
- [Peer](#peer)
- [PreSharedKey](#presharedkey)
- [PrefixSetMatchCondition](#prefixsetmatchcondition)
- [PrefixSetSpec](#prefixsetspec)
- [ProbeSpec](#probespec)
- [RoutingPolicySpec](#routingpolicyspec)
- [SNMPSpec](#snmpspec)
- [SourceAddress](#sourceaddress)
- [StaticRouteSpec](#staticroutespec)
- [SyslogSpec](#syslogspec)
- [SystemSpec](#systemspec)
- [UserSpec](#userspec)
- [VLANSource](#vlansource)
- [VLANSpec](#vlanspec)
- [VLANStatus](#vlanstatus)
- [VPCDomainSpec](#vpcdomainspec)
- [VRFSource](#vrfsource)
- [VRFSpec](#vrfspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### LogFacility







_Appears in:_
- [SyslogSpec](#syslogspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | The name of the log facility. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `severity` _[Severity](#severity)_ | The severity level of the log messages for this facility. |  | Enum: [Debug Info Notice Warning Error Critical Alert Emergency] <br />Required: \{\} <br /> |


#### LogServer







_Appears in:_
- [SyslogSpec](#syslogspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | IP address or hostname of the remote log server |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `severity` _[Severity](#severity)_ | The servity level of the log messages sent to the server. |  | Enum: [Debug Info Notice Warning Error Critical Alert Emergency] <br />Required: \{\} <br /> |
| `vrfName` _string_ | The name of the vrf used to reach the log server. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `port` _integer_ | The destination port number for syslog UDP messages to<br />the server. The default is 514. | 514 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### MACTableEntryProbe



MACTableEntryProbe asserts that a specific MAC address exists in the device's forwarding table.



_Appears in:_
- [ProbeSpec](#probespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `macAddress` _string_ | MACAddress is the MAC address to look for in the device's MAC table. |  | Pattern: `^([0-9a-fA-F]\{2\}:)\{5\}[0-9a-fA-F]\{2\}$` <br />Required: \{\} <br /> |
| `vlan` _[VLANSource](#vlansource)_ | VLAN constrains the lookup to a specific VLAN. |  | Optional: \{\} <br /> |


#### MacSec



MacSec is the Schema for the macsecs API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `MacSec` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[MacSecSpec](#macsecspec)_ |  |  |  |
| `status` _[MacSecStatus](#macsecstatus)_ |  |  |  |


#### MacSecPolicy







_Appears in:_
- [MacSecSpec](#macsecspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `cipherSuite` _string_ | CipherSuite is the MACSec cipher suite to be used. |  | Required: \{\} <br /> |
| `confidentialityOffset` _[ConfidentialityOffset](#confidentialityoffset)_ | ConfidentialityOffset specifies the number of octets in an Ethernet frame that are sent in unencrypted plain-text |  | Required: \{\} <br /> |
| `keyServerPriority` _integer_ | KeyServerPriority specifies the key server priority used by the MACsec Key Agreement (MKA) protocol to select the key server when<br />MACsec is enabled using static connectivity association key (CAK) security mode. |  | Required: \{\} <br /> |
| `relayProtection` _integer_ | RelayProtection specifies the number of out-of-order packets that can be received before the secure channel is considered to be inoperable.<br />A value of 0 means that frames are accepted only in the correct order. |  | Required: \{\} <br /> |


#### MacSecSpec



MacSecSpec defines the desired state of MacSec.



_Appears in:_
- [MacSec](#macsec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration.<br />This reference is used to link the MacSec to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the name of the MacSec configuration.<br />Immutable. |  | MaxLength: 255 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to the interface on which MACsec is enabled. The interface must exist on the Device specified by deviceRef.<br />Immutable. |  | Required: \{\} <br /> |
| `preSharedKeys` _[PreSharedKey](#presharedkey) array_ | PreSharedKeys is a list of pre-shared keys used for MACSec encryption.<br />Specify multiple keys if needed for redundancy rotation.<br />Sort them in the order they should be used for redundancy rotation. |  | MinItems: 1 <br />Required: \{\} <br /> |
| `policy` _[MacSecPolicy](#macsecpolicy)_ | Policy defines the MACSec policy configuration. |  | Required: \{\} <br /> |


#### MacSecStatus



MacSecStatus defines the observed state of MacSec.



_Appears in:_
- [MacSec](#macsec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the MacSec. |  | Optional: \{\} <br /> |


#### ManagementAccess



ManagementAccess is the Schema for the managementaccesses API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `ManagementAccess` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ManagementAccessSpec](#managementaccessspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ManagementAccessStatus](#managementaccessstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ManagementAccessSpec



ManagementAccessSpec defines the desired state of ManagementAccess



_Appears in:_
- [ManagementAccess](#managementaccess)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the ManagementAccess to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `grpc` _[GRPC](#grpc)_ | Configuration for the gRPC server on the device. | \{ enabled:true port:9339 \} | Optional: \{\} <br /> |
| `ssh` _[SSH](#ssh)_ | Configuration for the SSH server on the device. | \{ enabled:true sessionLimit:32 timeout:10m \} | Optional: \{\} <br /> |


#### ManagementAccessStatus



ManagementAccessStatus defines the observed state of ManagementAccess.



_Appears in:_
- [ManagementAccess](#managementaccess)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the ManagementAccess. |  | Optional: \{\} <br /> |


#### MaskLengthRange







_Appears in:_
- [PrefixEntry](#prefixentry)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `min` _integer_ | Minimum mask length. |  | Maximum: 128 <br />Minimum: 0 <br />Required: \{\} <br /> |
| `max` _integer_ | Maximum mask length. |  | Maximum: 128 <br />Minimum: 0 <br />Required: \{\} <br /> |


#### MatchSetOption

_Underlying type:_ _string_

MatchSetOption defines how a route's attributes are compared against a referenced set.

_Validation:_
- Enum: [Any All]

_Appears in:_
- [CommunitySetMatchCondition](#communitysetmatchcondition)
- [CommunitySetMatchCondition](#communitysetmatchcondition)

| Field | Description |
| --- | --- |
| `Any` | MatchSetOptionAny matches a route carrying at least one member of the referenced set.<br /> |
| `All` | MatchSetOptionAll matches only a route carrying every member of the referenced set.<br /> |


#### MultiChassis







_Appears in:_
- [Aggregation](#aggregation)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled indicates whether the aggregate interface is part of a multichassis setup. | true | Required: \{\} <br /> |
| `id` _integer_ | ID is the multichassis identifier. |  | Maximum: 4094 <br />Minimum: 1 <br />Required: \{\} <br /> |


#### MulticastGroups



MulticastGroups defines multicast group addresses for overlay BUM traffic.
Only supports IPv4 multicast addresses.



_Appears in:_
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `l2` _[IPPrefix](#ipprefix)_ | L2 is the multicast group for Layer 2 VNIs (BUM traffic in bridged VLANs). |  | Format: cidr <br />Type: string <br />Optional: \{\} <br /> |
| `l3` _[IPPrefix](#ipprefix)_ | L3 is the multicast group for Layer 3 VNIs (BUM traffic in routed VRFs). |  | Format: cidr <br />Type: string <br />Optional: \{\} <br /> |


#### NTP



NTP is the Schema for the ntp API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `NTP` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NTPSpec](#ntpspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[NTPStatus](#ntpstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### NTPServer







_Appears in:_
- [NTPSpec](#ntpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | Hostname/IP address of the NTP server. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `prefer` _boolean_ | Indicates whether this server should be preferred or not. | false | Optional: \{\} <br /> |
| `vrfName` _string_ | The name of the vrf used to communicate with the NTP server. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### NTPSpec



NTPSpec defines the desired state of NTP



_Appears in:_
- [NTP](#ntp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the NTP to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether NTP is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | Source interface for all NTP traffic. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `servers` _[NTPServer](#ntpserver) array_ | NTP servers. |  | MinItems: 1 <br />Required: \{\} <br /> |


#### NTPStatus



NTPStatus defines the observed state of NTP.



_Appears in:_
- [NTP](#ntp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the NTP. |  | Optional: \{\} <br /> |


#### NameServer







_Appears in:_
- [DNSSpec](#dnsspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | The Hostname or IP address of the DNS server. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `vrfName` _string_ | The name of the vrf used to communicate with the DNS server. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### Neighbor



Neighbor represents an LLDP neighbor discovered on an interface.
It includes the results of the LLDP adjacency validation against the expected neighbor information from the interface's labels or annotations.



_Appears in:_
- [InterfaceStatus](#interfacestatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `chassisId` _string_ | ChassisID contains an octet string indicating the specific chassis ID of the neighbor.<br />Its semantics are defined by the ChassisIDType field. |  | Required: \{\} <br /> |
| `chassisIdType` _[ChassisIDType](#chassisidtype)_ | ChassisIDType represents the chassis ID subtype.<br />Full list of types can be found in IEEE 802.1AB-2016 Table 8-2. |  | Enum: [ChassisComponent InterfaceAlias PortComponent MACAddress NetworkAddress InterfaceName Local] <br />Required: \{\} <br /> |
| `portId` _string_ | PortID contains an octet string indicating the specific port ID of the neighbor.<br />Its semantics are defined by the PortIDType field. |  | Required: \{\} <br /> |
| `portIdType` _[PortIDType](#portidtype)_ | PortIDType represents the port ID subtype.<br />Full list of types can be found in IEEE 802.1AB-2016 Table 8-3. |  | Enum: [InterfaceAlias PortComponent MACAddress NetworkAddress InterfaceName AgentCircuitID Local] <br />Required: \{\} <br /> |
| `systemName` _string_ | SystemName is an alpha-numeric string that indicates the system’s administratively assigned name. |  | Optional: \{\} <br /> |
| `systemDescription` _string_ | SystemDescription is a textual description of the neighbor, should include hardware and software information<br />If the device supports IETF RFC 3418, this is the `sysDescr` |  | Optional: \{\} <br /> |
| `portDescription` _string_ | PortDescription contains the port description of the neighbor port.<br />If the device supports IETF RFC 2863, this is the `ifDescr` |  | Optional: \{\} <br /> |
| `expirationTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | ExpirationTime is the time when the LLDP neighbor information expires.<br />It is calculated based on the TTL. |  | Required: \{\} <br /> |
| `validation` _[NeighborValidation](#neighborvalidation)_ | Validation indicates whether the LLDP neighbor information matches the information in the label or annotations of the interface.<br />Empty when no validation source (label or annotation) is configured on the interface. |  | Enum: [NotFound Verified DeviceMismatch PortMismatch] <br />Optional: \{\} <br /> |


#### NeighborValidation

_Underlying type:_ _string_

NeighborValidation represents the result of the validation of the LLDP neighbor information against the expected values from the interface's labels or annotations.

_Validation:_
- Enum: [NotFound Verified DeviceMismatch PortMismatch]

_Appears in:_
- [Neighbor](#neighbor)

| Field | Description |
| --- | --- |
| `NotFound` | NeighborNotFound indicates that the resource referenced in the PhysicalInterfaceNeighborLabel label could not be found.<br /> |
| `Verified` | NeighborVerified indicates that the LLDP neighbor information has been verified and matches the expected values.<br /> |
| `DeviceMismatch` | NeighborDeviceMismatch indicates that the LLDP neighbor information does not match the expected values, indicating a potential misconfiguration or unexpected neighbor.<br /> |
| `PortMismatch` | NeighborPortMismatch indicates that the LLDP neighbor information does not match the expected port information, indicating a potential misconfiguration or unexpected neighbor.<br /> |


#### NetworkVirtualizationEdge



NetworkVirtualizationEdge is the Schema for the networkvirtualizationedges API
The NVE resource is the equivalent to an Endpoint for a Network Virtualization Overlay Object in OpenConfig (`nvo:Ep`).





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `NetworkVirtualizationEdge` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)_ |  |  | Required: \{\} <br /> |
| `status` _[NetworkVirtualizationEdgeStatus](#networkvirtualizationedgestatus)_ |  |  | Optional: \{\} <br /> |


#### NetworkVirtualizationEdgeSpec



NetworkVirtualizationEdgeSpec defines the desired state of a Network Virtualization Edge (NVE).



_Appears in:_
- [NetworkVirtualizationEdge](#networkvirtualizationedge)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration for this NVE.<br />If not specified the provider applies the target platform's default settings. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the interface is administratively up or down. |  | Enum: [Up Down] <br />Required: \{\} <br /> |
| `sourceInterfaceRef` _[LocalObjectReference](#localobjectreference)_ | SourceInterface is the reference to the loopback interface used for the primary NVE IP address. |  | Required: \{\} <br /> |
| `anycastSourceInterfaceRef` _[LocalObjectReference](#localobjectreference)_ | AnycastSourceInterfaceRef is the reference to the loopback interface used for anycast NVE IP address. |  | Optional: \{\} <br /> |
| `suppressARP` _boolean_ | SuppressARP indicates whether ARP suppression is enabled for this NVE. | false | Optional: \{\} <br /> |
| `hostReachability` _[HostReachabilityType](#hostreachabilitytype)_ | HostReachability specifies the method used for host reachability. |  | Enum: [FloodAndLearn BGP] <br />Required: \{\} <br /> |
| `multicastGroups` _[MulticastGroups](#multicastgroups)_ | MulticastGroups defines multicast group addresses for BUM traffic. |  | Optional: \{\} <br /> |
| `anycastGateway` _[AnycastGateway](#anycastgateway)_ | AnycastGateway defines the distributed anycast gateway configuration.<br />This enables multiple NVEs to share the same gateway IP and MAC<br />for active-active first-hop redundancy. |  | Optional: \{\} <br /> |


#### NetworkVirtualizationEdgeStatus



NetworkVirtualizationEdgeStatus defines the observed state of the NVE.



_Appears in:_
- [NetworkVirtualizationEdge](#networkvirtualizationedge)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | conditions represent the current state of the NVE resource.<br />Each condition has a unique type and reflects the status of a specific aspect of the resource.<br />Standard condition types include:<br />- "Available": the resource is fully functional<br />- "Progressing": the resource is being created or updated<br />- "Degraded": the resource failed to reach or maintain its desired state<br />The conditions are a list of status objects that describe the state of the NVE. |  | Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | SourceInterfaceName is the resolved source interface IP address used for NVE encapsulation. |  |  |
| `anycastSourceInterfaceName` _string_ | AnycastSourceInterfaceName is the resolved anycast source interface IP address used for NVE encapsulation. |  |  |
| `hostReachability` _string_ | HostReachability indicates the actual method used for host reachability. |  |  |


#### NextHop







_Appears in:_
- [StaticRouteSpec](#staticroutespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to the Interface resource that this static route is associated with.<br />The referenced Interface must exist in the same namespace. |  | Optional: \{\} <br /> |
| `address` _string_ | Address is the IP address of the next hop for the static route. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `metric` _integer_ | Metric assigns a priority to the static route. Lower values indicate higher priority. |  | Optional: \{\} <br /> |


#### OSPF



OSPF is the Schema for the ospf API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `OSPF` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[OSPFSpec](#ospfspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[OSPFStatus](#ospfstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### OSPFInterface



OSPFInterface defines the OSPF-specific configuration for an interface
that is participating in an OSPF instance.



_Appears in:_
- [OSPFSpec](#ospfspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `area` _string_ | Area is the OSPF area identifier for this interface.<br />Must be specified in dotted-quad notation (e.g., "0.0.0.0" for the backbone area).<br />This is semantically a 32-bit identifier displayed in IPv4 address format,<br />not an actual IPv4 address. Area 0 (0.0.0.0) is the OSPF backbone area and<br />is required for proper OSPF operation in multi-area configurations. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `passive` _boolean_ | Passive indicates whether this interface should operate in passive mode.<br />In passive mode, OSPF will advertise the interface's network in LSAs but will not<br />send or receive OSPF protocol packets (Hello, LSU, etc.) on this interface.<br />This is typically used for loopback interfaces where OSPF adjacencies<br />should not be formed but the network should still be advertised.<br />Defaults to false (active mode). |  | Optional: \{\} <br /> |


#### OSPFNeighbor



OSPFNeighbor represents an OSPF neighbor with its adjacency information.



_Appears in:_
- [OSPFStatus](#ospfstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routerId` _string_ | RouterID is the router identifier of the remote OSPF neighbor. |  | Required: \{\} <br /> |
| `address` _string_ | Address is the IP address of the remote OSPF neighbor. |  | Required: \{\} <br /> |
| `interfaceRef` _[LocalObjectReference](#localobjectreference)_ | InterfaceRef is a reference to the local interface through which this neighbor is connected. |  | Required: \{\} <br /> |
| `priority` _integer_ | Priority is the remote system's priority to become the designated router.<br />Valid range is 0-255. |  | Optional: \{\} <br /> |
| `lastEstablishedTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastEstablishedTime is the timestamp when the adjacency last transitioned to the FULL state.<br />A frequently changing timestamp indicates adjacency instability (flapping). |  | Optional: \{\} <br /> |
| `adjacencyState` _[OSPFNeighborState](#ospfneighborstate)_ | AdjacencyState is the current state of the adjacency with this neighbor. |  | Enum: [Down Attempt Init TwoWay ExStart Exchange Loading Full] <br />Optional: \{\} <br /> |


#### OSPFNeighborState

_Underlying type:_ _string_

OSPFNeighborState represents the state of an OSPF adjacency as defined in RFC 2328.

_Validation:_
- Enum: [Down Attempt Init TwoWay ExStart Exchange Loading Full]

_Appears in:_
- [OSPFNeighbor](#ospfneighbor)

| Field | Description |
| --- | --- |
| `Unknown` | OSPFNeighborStateUnknown indicates an unknown or undefined state.<br /> |
| `Down` | OSPFNeighborStateDown indicates the initial state of a neighbor.<br />No recent information has been received from the neighbor.<br /> |
| `Attempt` | OSPFNeighborStateAttempt is only valid for neighbors on NBMA networks.<br />It indicates that no recent information has been received but effort should be made to contact the neighbor.<br /> |
| `Init` | OSPFNeighborStateInit indicates a Hello packet has been received from the neighbor<br />but bidirectional communication has not yet been established.<br /> |
| `TwoWay` | OSPFNeighborStateTwoWay indicates bidirectional communication has been established.<br />This is the most advanced state short of forming an adjacency.<br /> |
| `ExStart` | OSPFNeighborStateExStart indicates the first step in creating an adjacency.<br />The routers are determining the relationship and initial DD sequence number.<br /> |
| `Exchange` | OSPFNeighborStateExchange indicates the routers are exchanging Database Description packets.<br /> |
| `Loading` | OSPFNeighborStateLoading indicates Link State Request packets are being sent to the neighbor<br />to obtain more recent LSAs that were discovered during the Exchange state.<br /> |
| `Full` | OSPFNeighborStateFull indicates the neighboring routers are fully adjacent.<br />LSDBs are synchronized and the adjacency will appear in Router and Network LSAs.<br /> |


#### OSPFRedistributeDirectRoutes



OSPFRedistributeDirectRoutes configures redistribution of directly connected
routes into an OSPF instance.



_Appears in:_
- [OSPFSpec](#ospfspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routingPolicyRef` _[LocalObjectReference](#localobjectreference)_ | RoutingPolicyRef references a RoutingPolicy to apply during redistribution. |  | Required: \{\} <br /> |


#### OSPFSpec



OSPFSpec defines the desired state of OSPF



_Appears in:_
- [OSPF](#ospf)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the OSPF to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the OSPF instance is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `instance` _string_ | Instance is the process tag of the OSPF instance. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `routerId` _string_ | RouterID is the OSPF router identifier, used in OSPF messages to identify the originating router.<br />Follows dotted quad notation (IPv4 format). |  | Format: ipv4 <br />Required: \{\} <br /> |
| `logAdjacencyChanges` _boolean_ | LogAdjacencyChanges enables logging when the state of an OSPF neighbor changes.<br />When true, a log message is generated for adjacency state transitions. |  | Optional: \{\} <br /> |
| `interfaceRefs` _[OSPFInterface](#ospfinterface) array_ | InterfaceRefs is a list of interfaces that are part of the OSPF instance. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `redistributeDirectRoutes` _[OSPFRedistributeDirectRoutes](#ospfredistributedirectroutes)_ | RedistributeDirectRoutes controls redistribution of directly connected<br />routes into this OSPF instance. |  | Optional: \{\} <br /> |


#### OSPFStatus



OSPFStatus defines the observed state of OSPF.



_Appears in:_
- [OSPF](#ospf)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `adjacencySummary` _string_ | AdjacencySummary provides a human-readable summary of neighbor adjacencies<br />by state (e.g., "3 Full, 1 ExStart, 1 Down").<br />This field is computed by the controller from the Neighbors field. |  | Optional: \{\} <br /> |
| `observedGeneration` _integer_ | ObservedGeneration reflects the .metadata.generation that was last processed by the controller. |  | Optional: \{\} <br /> |
| `neighbors` _[OSPFNeighbor](#ospfneighbor) array_ | Neighbors is a list of OSPF neighbors and their adjacency states. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the OSPF. |  | Optional: \{\} <br /> |


#### OverloadBit

_Underlying type:_ _string_

OverloadBit represents the overload bit of an ISIS instance.

_Validation:_
- Enum: [Always Never OnStartup]

_Appears in:_
- [ISISSpec](#isisspec)

| Field | Description |
| --- | --- |
| `Always` |  |
| `Never` |  |
| `OnStartup` |  |


#### PIM



PIM is the Schema for the pim API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `PIM` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PIMSpec](#pimspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[PIMStatus](#pimstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### PIMInterface







_Appears in:_
- [PIMSpec](#pimspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the referent.<br />More info: https://kubernetes.io/docs/concepts/overview/working-with-objects/names/#names |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `mode` _[PIMInterfaceMode](#piminterfacemode)_ | Mode is the PIM mode to use when delivering multicast traffic via this interface. | Sparse | Enum: [Sparse Dense] <br />Optional: \{\} <br /> |


#### PIMInterfaceMode

_Underlying type:_ _string_

PIMInterfaceMode represents the mode of a PIM interface.

_Validation:_
- Enum: [Sparse Dense]

_Appears in:_
- [PIMInterface](#piminterface)

| Field | Description |
| --- | --- |
| `Sparse` |  |
| `Dense` |  |


#### PIMSpec



PIMSpec defines the desired state of PIM



_Appears in:_
- [PIM](#pim)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the PIM to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the PIM instance is administratively up or down. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |
| `rendezvousPoints` _[RendezvousPoint](#rendezvouspoint) array_ | RendezvousPoints defines the list of rendezvous points for sparse mode multicast. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `interfaceRefs` _[PIMInterface](#piminterface) array_ | InterfaceRefs is a list of interfaces that are part of the PIM instance. |  | MinItems: 1 <br />Optional: \{\} <br /> |


#### PIMStatus



PIMStatus defines the observed state of PIM.



_Appears in:_
- [PIM](#pim)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the PIM. |  | Optional: \{\} <br /> |


#### PasswordSource



PasswordSource represents a source for the value of a password.



_Appears in:_
- [UserSpec](#userspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretKeyRef` _[SecretKeySelector](#secretkeyselector)_ | Selects a key of a secret. |  | Required: \{\} <br /> |


#### PingProbe



PingProbe configures an ICMP echo probe from the device to a target address.



_Appears in:_
- [ProbeSpec](#probespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _[IPAddr](#ipaddr)_ | Address is the target IPv4 or IPv6 address to ping. |  | Format: ip <br />Type: string <br />Required: \{\} <br /> |
| `sourceInterface` _[InterfaceSource](#interfacesource)_ | SourceInterface selects the source interface for the ping.<br />The provider uses an address on this interface with the same IP family as Address.<br />If omitted, the device selects the source interface automatically. |  | Optional: \{\} <br /> |
| `vrf` _[VRFSource](#vrfsource)_ | VRF selects the VRF context in which to execute the ping.<br />If omitted, the ping is executed in the default/global routing table. |  | Optional: \{\} <br /> |
| `count` _integer_ | Count is the number of ICMP echo requests to send. | 3 | Maximum: 100 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `packetSize` _integer_ | PacketSize is the ICMP payload size in bytes.<br />Useful for detecting MTU issues in VXLAN overlays. |  | Maximum: 65507 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `timeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | Timeout is the maximum time to wait for a reply per echo request. |  | Optional: \{\} <br /> |


#### PingProbeResult



PingProbeResult contains the result of a Ping probe execution.



_Appears in:_
- [ProbeStatus](#probestatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sent` _integer_ | Sent is the number of ICMP echo requests sent. |  | Optional: \{\} <br /> |
| `received` _integer_ | Received is the number of ICMP echo replies received. |  | Optional: \{\} <br /> |
| `minTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | MinTime is the minimum round-trip time. |  | Optional: \{\} <br /> |
| `avgTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | AvgTime is the average round-trip time. |  | Optional: \{\} <br /> |
| `maxTime` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | MaxTime is the maximum round-trip time. |  | Optional: \{\} <br /> |


#### PolicyActions



PolicyActions defines the actions to take when a policy statement matches.



_Appears in:_
- [PolicyStatement](#policystatement)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `routeDisposition` _[RouteDisposition](#routedisposition)_ | RouteDisposition specifies whether to accept or reject the route. |  | Enum: [AcceptRoute RejectRoute] <br />Required: \{\} <br /> |
| `bgpActions` _[BgpActions](#bgpactions)_ | BgpActions specifies BGP-specific actions to apply when the route is accepted.<br />Only applicable when RouteDisposition is AcceptRoute. |  | Optional: \{\} <br /> |


#### PolicyConditions



PolicyConditions defines the match criteria for a policy statement.



_Appears in:_
- [PolicyStatement](#policystatement)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `matchPrefixSet` _[PrefixSetMatchCondition](#prefixsetmatchcondition)_ | MatchPrefixSet matches routes against a PrefixSet resource. |  | Optional: \{\} <br /> |
| `matchCommunitySet` _[CommunitySetMatchCondition](#communitysetmatchcondition)_ | MatchCommunitySet matches routes against a CommunitySet resource. |  | Optional: \{\} <br /> |
| `matchExtendedCommunitySet` _[CommunitySetMatchCondition](#communitysetmatchcondition)_ | MatchExtendedCommunitySet matches routes against a CommunitySet resource of type Extended. |  | Optional: \{\} <br /> |


#### PolicyStatement







_Appears in:_
- [RoutingPolicySpec](#routingpolicyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sequence` _integer_ | The sequence number of the policy statement. |  | Minimum: 1 <br />Required: \{\} <br /> |
| `conditions` _[PolicyConditions](#policyconditions)_ | Conditions define the match criteria for this statement.<br />If no conditions are specified, the statement matches all routes. |  | Optional: \{\} <br /> |
| `actions` _[PolicyActions](#policyactions)_ | Actions define what to do when conditions match. |  | Required: \{\} <br /> |


#### PortIDType

_Underlying type:_ _string_

PortIDType represents the port ID subtype for LLDP neighbor information.
See IEEE 802.1AB-2016 section 8.5.3.2 for details.



_Appears in:_
- [Neighbor](#neighbor)

| Field | Description |
| --- | --- |
| `InterfaceAlias` | PortIDTypeInterfaceAlias is `ifAlias` (IETF RFC 2863)<br /> |
| `PortComponent` | PortIDTypePortComponent is `entPhysicalAlias` when `entPhysicalClass` has a value ‘port(10)’ or ‘backplane(4)’ (IETF RFC 6933)<br /> |
| `MACAddress` | PortIDTypeMACAddress is the MAC address (IEEE Std 802)<br /> |
| `NetworkAddress` | PortIDTypeNetworkAddress is an octet string representation of a particular network family and address.<br /> |
| `InterfaceName` | PortIDTypeInterfaceName is `ifName` (IETF RFC 2863)<br /> |
| `AgentCircuitID` | PortIDTypeAgentCircuitID is the agent circuit ID (IETF RFC 3046)<br /> |
| `Local` | PortIDTypeLocal is an alphanumeric string that and is locally assigned<br /> |


#### PreSharedKey



PreSharedKey defines a single MACsec pre-shared key: a reference to the Secret
holding the raw key material plus the key metadata.



_Appears in:_
- [MacSecSpec](#macsecspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretRef` _[LocalObjectReference](#localobjectreference)_ | SecretRef references the Secret (in the same namespace) holding the raw key material<br />under the data key "key". The Secret must contain only the key material. |  | Required: \{\} <br /> |
| `connectivityKeyName` _string_ | ConnectivityKeyName is the connectivity association key name (CKN). |  | MaxLength: 64 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `algorithm` _[CryptographicAlgorithm](#cryptographicalgorithm)_ | Algorithm is the cryptographic algorithm used for this key. |  | Enum: [AES-128-CMAC AES-256-CMAC] <br />Required: \{\} <br /> |
| `startTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | StartTime is when this key becomes active.<br />The clock and date rendered into the device configuration are taken in UTC,<br />so a value with any timezone offset is normalized to UTC before being realized. |  | Required: \{\} <br /> |
| `endTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | EndTime is when this key expires. Must be after startTime.<br />The clock and date rendered into the device configuration are taken in UTC,<br />so a value with any timezone offset is normalized to UTC before being realized.<br />Validates if the string is a valid datetime in RFC3339 format. |  | Required: \{\} <br /> |


#### PrefixEntry







_Appears in:_
- [PrefixSetSpec](#prefixsetspec)
- [PrefixSetSpec](#prefixsetspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sequence` _integer_ | The sequence number of the Prefix entry. |  | Minimum: 1 <br />Required: \{\} <br /> |
| `prefix` _[IPPrefix](#ipprefix)_ | IP prefix. Can be IPv4 or IPv6.<br />Use 0.0.0.0/0 (::/0) to represent 'any'. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `maskLengthRange` _[MaskLengthRange](#masklengthrange)_ | Optional mask length range for the prefix.<br />If not specified, only the exact prefix length is matched. |  | Optional: \{\} <br /> |


#### PrefixSet



PrefixSet is the Schema for the prefixsets API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `PrefixSet` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PrefixSetSpec](#prefixsetspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[PrefixSetStatus](#prefixsetstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### PrefixSetMatchCondition



PrefixSetMatchCondition defines the condition for matching against a PrefixSet.



_Appears in:_
- [PolicyConditions](#policyconditions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefixSetRef` _[LocalObjectReference](#localobjectreference)_ | PrefixSetRef references a PrefixSet in the same namespace.<br />The PrefixSet must exist and belong to the same device. |  | Required: \{\} <br /> |


#### PrefixSetSpec



PrefixSetSpec defines the desired state of PrefixSet



_Appears in:_
- [PrefixSet](#prefixset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the PrefixSet to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the name of the PrefixSet.<br />Immutable. |  | MaxLength: 32 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `entries` _[PrefixEntry](#prefixentry) array_ | A list of entries to apply.<br />The address families (IPv4, IPv6) of all prefixes in the list must match. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### PrefixSetStatus



PrefixSetStatus defines the observed state of PrefixSet.



_Appears in:_
- [PrefixSet](#prefixset)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `entriesSummary` _string_ | EntriesSummary provides a human-readable summary of the number of prefix entries. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the PrefixSet. |  | Optional: \{\} <br /> |


#### Probe



Probe is the Schema for the probes API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Probe` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[ProbeSpec](#probespec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[ProbeStatus](#probestatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### ProbeSpec



ProbeSpec defines the desired state of Probe.



_Appears in:_
- [Probe](#probe)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceRef is a reference to the Device this probe targets.<br />The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this probe.<br />This reference is used to link the Probe to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `schedule` _string_ | Schedule is an optional cron expression (e.g., "*/5 * * * *").<br />If omitted, the controller performs a one-shot probe execution only once<br />for the Probe resource; it does not re-execute on subsequent reconciliations.<br />If set, the controller executes the probe periodically according to the schedule. |  | Optional: \{\} <br /> |
| `type` _[ProbeType](#probetype)_ | Type selects which probe assertion to execute. |  | Enum: [Ping MACTableEntry RoutePresence VTEPPeerConnectivity] <br />Required: \{\} <br /> |
| `ping` _[PingProbe](#pingprobe)_ | Ping configures an ICMP echo probe.<br />Required when type is Ping, must be omitted otherwise. |  | Optional: \{\} <br /> |
| `macTableEntry` _[MACTableEntryProbe](#mactableentryprobe)_ | MACTableEntry configures a MAC address table lookup probe.<br />Required when type is MACTableEntry, must be omitted otherwise. |  | Optional: \{\} <br /> |
| `routePresence` _[RoutePresenceProbe](#routepresenceprobe)_ | RoutePresence configures a routing table prefix lookup probe.<br />Required when type is RoutePresence, must be omitted otherwise. |  | Optional: \{\} <br /> |
| `vtepPeerConnectivity` _[VTEPPeerConnectivityProbe](#vteppeerconnectivityprobe)_ | VTEPPeerConnectivity configures a VTEP peer connectivity probe.<br />Required when type is VTEPPeerConnectivity, must be omitted otherwise. |  | Optional: \{\} <br /> |


#### ProbeStatus



ProbeStatus defines the observed state of Probe.



_Appears in:_
- [Probe](#probe)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `lastRunTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | LastRunTime is the timestamp of the most recent probe execution,<br />regardless of outcome. |  | Optional: \{\} <br /> |
| `nextRunTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ | NextRunTime is the next time at which the controller intends to<br />execute the probe. Only set when Schedule is configured. |  | Optional: \{\} <br /> |
| `ping` _[PingProbeResult](#pingproberesult)_ | Ping contains the result of the last Ping probe execution.<br />Only set when the probe type is Ping. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | Conditions represent the current state of the Probe resource.<br />The Ready condition indicates whether the probe assertion passed (True) or failed (False). |  | Optional: \{\} <br /> |


#### ProbeType

_Underlying type:_ _string_

ProbeType selects which assertion a Probe executes.

_Validation:_
- Enum: [Ping MACTableEntry RoutePresence VTEPPeerConnectivity]

_Appears in:_
- [ProbeSpec](#probespec)

| Field | Description |
| --- | --- |
| `Ping` | ProbeTypePing sends ICMP echo requests from the device to a target address.<br /> |
| `MACTableEntry` | ProbeTypeMACTableEntry asserts that a specific MAC address exists in the device's MAC table.<br /> |
| `RoutePresence` | ProbeTypeRoutePresence asserts that an IP prefix exists in a routing table.<br /> |
| `VTEPPeerConnectivity` | ProbeTypeVTEPPeerConnectivity asserts that expected remote VTEP peers are present and up.<br /> |


#### Protocol

_Underlying type:_ _string_

Protocol represents the protocol type for an ACL entry.

_Validation:_
- Enum: [ICMP IP OSPF PIM TCP UDP]

_Appears in:_
- [ACLEntry](#aclentry)

| Field | Description |
| --- | --- |
| `ICMP` |  |
| `IP` |  |
| `OSPF` |  |
| `PIM` |  |
| `TCP` |  |
| `UDP` |  |


#### Provisioning



Provisioning defines the configuration for device bootstrap.



_Appears in:_
- [DeviceSpec](#devicespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _[Image](#image)_ | Image defines the image to be used for provisioning the device. |  | Required: \{\} <br /> |
| `bootScript` _[TemplateSource](#templatesource)_ | BootScript defines the script delivered by a TFTP server to the device during bootstrapping. |  | Optional: \{\} <br /> |


#### ProvisioningInfo







_Appears in:_
- [DeviceStatus](#devicestatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `startTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ |  |  |  |
| `token` _string_ |  |  |  |
| `endTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ |  |  | Optional: \{\} <br /> |
| `reboot` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#time-v1-meta)_ |  |  | Optional: \{\} <br /> |
| `error` _string_ |  |  | Optional: \{\} <br /> |




#### RedundancyMode

_Underlying type:_ _string_

RedundancyMode defines the forwarding model for a multi-homed Ethernet Segment.

_Validation:_
- Enum: [AllActive SingleActive]

_Appears in:_
- [EthernetSegmentSpec](#ethernetsegmentspec)

| Field | Description |
| --- | --- |
| `AllActive` | RedundancyModeAllActive enables all PE nodes in the segment to forward unicast<br />traffic simultaneously (RFC 7432 Section 14.1.2).<br /> |
| `SingleActive` | RedundancyModeSingleActive restricts forwarding to the elected Designated Forwarder<br />only (RFC 7432 Section 14.1.1).<br /> |


#### RendezvousPoint







_Appears in:_
- [PIMSpec](#pimspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | Address is the IPv4 address of the rendezvous point. |  | Format: ipv4 <br />Required: \{\} <br /> |
| `multicastGroups` _[IPPrefix](#ipprefix) array_ | MulticastGroups defined the list of multicast IPv4 address ranges associated with the rendezvous point.<br />If not specified, the rendezvous point will be used for all multicast groups. |  | Format: cidr <br />Type: string <br />Optional: \{\} <br /> |
| `anycastAddresses` _string array_ | AnycastAddresses is a list of redundant anycast ipv4 addresses associated with the rendezvous point. |  | items:Format: ipv4 <br />Optional: \{\} <br /> |


#### RouteDisposition

_Underlying type:_ _string_

RouteDisposition defines the final disposition of a route.

_Validation:_
- Enum: [AcceptRoute RejectRoute]

_Appears in:_
- [PolicyActions](#policyactions)
- [PolicyActions](#policyactions)

| Field | Description |
| --- | --- |
| `AcceptRoute` | AcceptRoute permits the route and applies any configured actions.<br /> |
| `RejectRoute` | RejectRoute denies the route immediately.<br /> |


#### RoutePresenceProbe



RoutePresenceProbe asserts that an IP prefix exists in the device's routing table.



_Appears in:_
- [ProbeSpec](#probespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prefix` _[IPPrefix](#ipprefix)_ | Prefix is the IP prefix to check for (e.g., "10.100.0.0/16", "2001:db8::/32"). |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `vrf` _[VRFSource](#vrfsource)_ | VRF selects the VRF routing table to check.<br />If omitted, the default/global routing table is checked. |  | Optional: \{\} <br /> |


#### RouteTarget







_Appears in:_
- [VRFSpec](#vrfspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `value` _string_ | Value is the route target value, must have the format as VRFSpec.RouteDistinguisher. Validation via<br />admission webhook. |  | Required: \{\} <br /> |
| `addressFamilies` _[RouteTargetAF](#routetargetaf) array_ | AddressFamilies is the list of address families for the route target. |  | Enum: [IPv4 IPv6 IPv4EVPN IPv6EVPN] <br />MinItems: 1 <br />Required: \{\} <br /> |
| `action` _[RouteTargetAction](#routetargetaction)_ | Action defines whether the route target is imported, exported, or both |  | Enum: [Import Export Both] <br />Required: \{\} <br /> |


#### RouteTargetAF

_Underlying type:_ _string_

RouteTargetAF represents a supported address family value.

_Validation:_
- Enum: [IPv4 IPv6 IPv4EVPN IPv6EVPN]

_Appears in:_
- [RouteTarget](#routetarget)

| Field | Description |
| --- | --- |
| `IPv4` |  |
| `IPv6` |  |
| `IPv4EVPN` |  |
| `IPv6EVPN` |  |


#### RouteTargetAction

_Underlying type:_ _string_

RouteTargetAction represents the action for a route target.

_Validation:_
- Enum: [Import Export Both]

_Appears in:_
- [EVPNRouteTarget](#evpnroutetarget)
- [RouteTarget](#routetarget)

| Field | Description |
| --- | --- |
| `Import` |  |
| `Export` |  |
| `Both` |  |


#### RoutingPolicy



RoutingPolicy is the Schema for the routingpolicies API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `RoutingPolicy` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[RoutingPolicySpec](#routingpolicyspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[RoutingPolicyStatus](#routingpolicystatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### RoutingPolicySpec



RoutingPolicySpec defines the desired state of RoutingPolicy



_Appears in:_
- [RoutingPolicy](#routingpolicy)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the RoutingPolicy to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the identifier of the RoutingPolicy on the device.<br />Immutable. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `statements` _[PolicyStatement](#policystatement) array_ | A list of policy statements to apply. |  | MaxItems: 100 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### RoutingPolicyStatus



RoutingPolicyStatus defines the observed state of RoutingPolicy.



_Appears in:_
- [RoutingPolicy](#routingpolicy)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `statementsSummary` _string_ | StatementsSummary provides a human-readable summary of the number of policy statements. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the RoutingPolicy. |  | Optional: \{\} <br /> |


#### SNMP



SNMP is the Schema for the snmp API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `SNMP` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[SNMPSpec](#snmpspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[SNMPStatus](#snmpstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### SNMPCommunity







_Appears in:_
- [SNMPSpec](#snmpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the community. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `group` _string_ | Group to which the community belongs. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `aclName` _string_ | ACL name to filter SNMP requests. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SNMPHosts







_Appears in:_
- [SNMPSpec](#snmpspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | The Hostname or IP address of the SNMP host to send notifications to. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `type` _string_ | Type of message to send to host. Default is traps. | Traps | Enum: [Traps Informs] <br />Optional: \{\} <br /> |
| `version` _string_ | SNMP version. Default is v2c. | v2c | Enum: [v1 v2c v3] <br />Optional: \{\} <br /> |
| `community` _string_ | SNMP community or user name. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vrfName` _string_ | The name of the vrf instance to use to source traffic. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SNMPSpec



SNMPSpec defines the desired state of SNMP



_Appears in:_
- [SNMP](#snmp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the SNMP to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `contact` _string_ | The contact information for the SNMP server. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `location` _string_ | The location information for the SNMP server. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `sourceInterfaceName` _string_ | The name of the interface to be used for sending out SNMP Trap/Inform notifications. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `communities` _[SNMPCommunity](#snmpcommunity) array_ | SNMP communities for SNMPv1 or SNMPv2c. |  | MaxItems: 16 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `hosts` _[SNMPHosts](#snmphosts) array_ | SNMP destination hosts for SNMP traps or informs messages. |  | MaxItems: 16 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `traps` _string array_ | The list of trap notifications to enable. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `enforceEncryption` _boolean_ | EnforceEncryption enforces SNMP message encryption for all users. |  | Optional: \{\} <br /> |


#### SNMPStatus



SNMPStatus defines the observed state of SNMP.



_Appears in:_
- [SNMP](#snmp)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the SNMP. |  | Optional: \{\} <br /> |


#### SSH







_Appears in:_
- [ManagementAccessSpec](#managementaccessspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enable or disable the SSH server on the device.<br />If not specified, the SSH server is enabled by default. | true | Optional: \{\} <br /> |
| `timeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#duration-v1-meta)_ | The timeout duration for SSH sessions.<br />If not specified, the default timeout is 10 minutes. | 10m | Type: string <br />Optional: \{\} <br /> |
| `sessionLimit` _integer_ | The maximum number of concurrent SSH sessions allowed.<br />If not specified, the default limit is 32. | 32 | ExclusiveMaximum: false <br />Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### SSHPublicKeySource



SSHPublicKeySource represents a source for the value of an SSH public key.



_Appears in:_
- [UserSpec](#userspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretKeyRef` _[SecretKeySelector](#secretkeyselector)_ | Selects a key of a secret. |  | Required: \{\} <br /> |


#### SecretKeySelector



SecretKeySelector contains enough information to select a key of a Secret.



_Appears in:_
- [AAAServerRADIUS](#aaaserverradius)
- [AAAServerTACACS](#aaaservertacacs)
- [ConfigBackupEncryption](#configbackupencryption)
- [PasswordSource](#passwordsource)
- [SSHPublicKeySource](#sshpublickeysource)
- [TLS](#tls)
- [TemplateSource](#templatesource)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is unique within a namespace to reference a secret resource. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `key` _string_ | Key is the of the entry in the secret resource's `data` or `stringData`<br />field to be used. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### SecretReference



SecretReference represents a Secret Reference. It has enough information to retrieve a Secret
in the referencing object's namespace.



_Appears in:_
- [CertificateSource](#certificatesource)
- [CertificateSpec](#certificatespec)
- [ConfigBackupS3](#configbackups3)
- [ConsoleEndpoint](#consoleendpoint)
- [Endpoint](#endpoint)
- [SecretKeySelector](#secretkeyselector)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is unique within a namespace to reference a secret resource. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### SetASPathAction



SetASPathAction defines actions to modify the BGP AS path attribute.



_Appears in:_
- [BgpActions](#bgpactions)
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `prepend` _[SetASPathPrepend](#setaspathprepend)_ | Prepend configures prepending to the AS path. |  | Optional: \{\} <br /> |
| `replace` _[SetASPathReplace](#setaspathreplace)_ | Replace configures replacement of AS numbers in the AS path. |  | Optional: \{\} <br /> |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber sets the AS path to the specified AS number.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396. |  | Optional: \{\} <br /> |


#### SetASPathPrepend



SetASPathPrepend configures prepending to the BGP AS path.
Either asNumber or useLastAS must be specified, but not both.



_Appears in:_
- [SetASPathAction](#setaspathaction)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber is the autonomous system number to prepend to the AS path.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396. |  | Optional: \{\} <br /> |
| `useLastAS` _integer_ | UseLastAS prepends the last AS number in the existing AS path the specified number of times. |  | Maximum: 10 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### SetASPathReplace



SetASPathReplace configures replacement of AS numbers in the BGP AS path.
Either privateAS or asNumber must be specified, but not both.



_Appears in:_
- [SetASPathAction](#setaspathaction)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `privateAS` _boolean_ | PrivateAS, when set to true, targets all private AS numbers in the path for replacement. |  | Optional: \{\} <br /> |
| `asNumber` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | ASNumber targets a specific AS number in the path for replacement.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396. |  | Optional: \{\} <br /> |
| `replacement` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#intorstring-intstr-util)_ | Replacement is the AS number to substitute in place of matched AS numbers.<br />Supports both plain format (1-4294967295) and dotted notation (0-65535.0-65535) as per RFC 5396. |  | Required: \{\} <br /> |


#### SetCommunityAction



SetCommunityAction defines the action to set BGP standard communities.



_Appears in:_
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communities` _string array_ | Communities is the list of BGP standard communities to set.<br />The communities must be in the format defined by [RFC 1997].<br />[RFC 1997]: https://datatracker.ietf.org/doc/html/rfc1997 |  | MinItems: 1 <br />Required: \{\} <br /> |
| `operation` _[CommunityOperation](#communityoperation)_ | Operation controls whether attributes are added (Add) to the communities or<br />if the communities attributes are replaced (Replace). | Replace | Enum: [Add Replace] <br />Optional: \{\} <br /> |


#### SetExtCommunityAction



SetExtCommunityAction defines the action to set BGP extended communities.



_Appears in:_
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `communities` _string array_ | Communities is the list of BGP extended communities to set.<br />The communities must be in the format defined by [RFC 4360].<br />[RFC 4360]: https://datatracker.ietf.org/doc/html/rfc4360 |  | MinItems: 1 <br />Required: \{\} <br /> |
| `operation` _[CommunityOperation](#communityoperation)_ | Operation controls whether the communities are added to the route's existing<br />communities (Add) or replace them (Replace). | Replace | Enum: [Add Replace] <br />Optional: \{\} <br /> |


#### SetNextHopAction



SetNextHopAction defines how to replace the BGP next-hop for advertised routes.



_Appears in:_
- [BgpActions](#bgpactions)
- [BgpActions](#bgpactions)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _[IPAddr](#ipaddr)_ | Address specifies the next-hop IP address to set for advertised routes. |  | Format: ip <br />Type: string <br />Required: \{\} <br /> |


#### Severity

_Underlying type:_ _string_

Severity represents the severity level of a log message.

_Validation:_
- Enum: [Debug Info Notice Warning Error Critical Alert Emergency]

_Appears in:_
- [LogFacility](#logfacility)
- [LogServer](#logserver)

| Field | Description |
| --- | --- |
| `Debug` |  |
| `Info` |  |
| `Notice` |  |
| `Warning` |  |
| `Error` |  |
| `Critical` |  |
| `Alert` |  |
| `Emergency` |  |


#### StaticRoute



StaticRoute is the Schema for the staticroutes API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `StaticRoute` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[StaticRouteSpec](#staticroutespec)_ | spec defines the desired state of StaticRoute |  | Required: \{\} <br /> |
| `status` _[StaticRouteStatus](#staticroutestatus)_ | status defines the observed state of StaticRoute |  | Optional: \{\} <br /> |


#### StaticRouteSpec



StaticRouteSpec defines the desired state of StaticRoute
Static routes are used to define explicit paths for network traffic. They can be categorized into different types based on their characteristics and use cases:
Directly Connected Routes: Only output interfaces are specified, and the next hop is directly reachable through those interfaces.
Recursive Static Routes: In a recursive static route, only the next hop is specified. The output interface is derived from the next hop.
Fully Specified Static Routes: Specifies both the output interfaces and the next hop, providing a complete path for the traffic.
Floating Static Routes: These routes have a higher administrative distance than dynamic routes, allowing them to serve as backup routes that are only used when the primary route is unavailable.



_Appears in:_
- [StaticRoute](#staticroute)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this StaticRoute.<br />This reference is used to link the StaticRoute to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VrfRef is a reference to the VRF resource that this static route belongs to.<br />If not specified, the static route will be part of the default VRF.<br />The referenced VRF must exist in the same namespace. |  | Optional: \{\} <br /> |
| `prefix` _[IPPrefix](#ipprefix)_ | IPPrefix is the destination IP prefix for the static route.<br />Immutable. |  | Format: cidr <br />Type: string <br />Required: \{\} <br /> |
| `nextHops` _[NextHop](#nexthop) array_ | NextHops is a list of next hop objects for the prefix. |  | MinItems: 1 <br />Required: \{\} <br /> |


#### StaticRouteStatus



StaticRouteStatus defines the observed state of StaticRoute.



_Appears in:_
- [StaticRoute](#staticroute)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the StaticRoute. |  | Optional: \{\} <br /> |


#### Switchport



Switchport defines the switchport configuration for an interface.



_Appears in:_
- [InterfaceSpec](#interfacespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[SwitchportMode](#switchportmode)_ | Mode defines the switchport mode, such as access or trunk. |  | Enum: [Access Trunk] <br />Required: \{\} <br /> |
| `accessVlan` _integer_ | AccessVlan specifies the VLAN ID for access mode switchports.<br />Only applicable when Mode is set to "Access". |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `nativeVlan` _integer_ | NativeVlan specifies the native VLAN ID for trunk mode switchports.<br />Only applicable when Mode is set to "Trunk". |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `allowedVlansMode` _[AllowedVlansMode](#allowedvlansmode)_ | AllowedVlansMode defines how trunk allowed VLANs are managed.<br />When omitted, the mode is Exact.<br />Exact means the operator owns the complete allowed VLAN list.<br />Unmanaged means the operator does not change the allowed VLAN list.<br />Only applicable when Mode is set to "Trunk". | Exact | Enum: [Exact Unmanaged] <br />Optional: \{\} <br /> |
| `allowedVlans` _[IndexRange](#indexrange) array_ | AllowedVlans is the exact list of VLAN ID ranges allowed on the trunk port.<br />Each entry is an inclusive range string like "100..200". For compatibility,<br />a single integer like 100 is also accepted and treated as "100..100".<br />If not specified and AllowedVlansMode is Exact, all VLANs (1-4094) are allowed.<br />Must be omitted when AllowedVlansMode is Unmanaged.<br />Only applicable when Mode is set to "Trunk". |  | MinItems: 1 <br />Pattern: `^[0-9]+(\.\.[0-9]+)?$` <br />Type: string <br />XIntOrString: \{\} <br />Optional: \{\} <br /> |


#### SwitchportMode

_Underlying type:_ _string_

SwitchportMode represents the switchport mode of an interface.

_Validation:_
- Enum: [Access Trunk]

_Appears in:_
- [Switchport](#switchport)

| Field | Description |
| --- | --- |
| `Access` | SwitchportModeAccess indicates that the switchport is in access mode.<br /> |
| `Trunk` | SwitchportModeTrunk indicates that the switchport is in trunk mode.<br /> |


#### Syslog



Syslog is the Schema for the syslogs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `Syslog` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[SyslogSpec](#syslogspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[SyslogStatus](#syslogstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### SyslogSpec



SyslogSpec defines the desired state of Syslog



_Appears in:_
- [Syslog](#syslog)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the Syslog to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `servers` _[LogServer](#logserver) array_ | Servers is a list of remote log servers to which the device will send logs. |  | MaxItems: 16 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `facilities` _[LogFacility](#logfacility) array_ | Facilities is a list of log facilities to configure on the device. |  | MaxItems: 64 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### SyslogStatus



SyslogStatus defines the observed state of Syslog.



_Appears in:_
- [Syslog](#syslog)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `serversSummary` _string_ | ServersSummary provides a human-readable summary of the number of log servers. |  | Optional: \{\} <br /> |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the Banner. |  | Optional: \{\} <br /> |


#### TLS







_Appears in:_
- [Endpoint](#endpoint)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ca` _[SecretKeySelector](#secretkeyselector)_ | The CA certificate to verify the server's identity. |  | Required: \{\} <br /> |
| `certificate` _[CertificateSource](#certificatesource)_ | The client certificate and private key to use for mutual TLS authentication.<br />Leave empty if mTLS is not desired. |  | Optional: \{\} <br /> |


#### TemplateSource



TemplateSource defines a source for template content.
It can be provided inline, or as a reference to a Secret or ConfigMap.



_Appears in:_
- [BannerSpec](#bannerspec)
- [Provisioning](#provisioning)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `inline` _string_ | Inline template content |  | MinLength: 1 <br />Optional: \{\} <br /> |
| `secretRef` _[SecretKeySelector](#secretkeyselector)_ | Reference to a Secret containing the template |  | Optional: \{\} <br /> |
| `configMapRef` _[ConfigMapKeySelector](#configmapkeyselector)_ | Reference to a ConfigMap containing the template |  | Optional: \{\} <br /> |


#### TypedLocalObjectReference



TypedLocalObjectReference contains enough information to locate a
typed referenced object inside the same namespace.



_Appears in:_
- [AAASpec](#aaaspec)
- [AccessControlListSpec](#accesscontrollistspec)
- [BGPPeerSpec](#bgppeerspec)
- [BGPSpec](#bgpspec)
- [BannerSpec](#bannerspec)
- [CertificateSpec](#certificatespec)
- [ClaimSpec](#claimspec)
- [ClaimStatus](#claimstatus)
- [CommunitySetSpec](#communitysetspec)
- [ConfigBackupSpec](#configbackupspec)
- [DHCPRelaySpec](#dhcprelayspec)
- [DNSSpec](#dnsspec)
- [EVPNInstanceSpec](#evpninstancespec)
- [EthernetSegmentSpec](#ethernetsegmentspec)
- [FabricSpec](#fabricspec)
- [IPAddressSpec](#ipaddressspec)
- [IPPrefixSpec](#ipprefixspec)
- [ISISSpec](#isisspec)
- [IndexSpec](#indexspec)
- [InterfaceSpec](#interfacespec)
- [LLDPSpec](#lldpspec)
- [MacSecSpec](#macsecspec)
- [ManagementAccessSpec](#managementaccessspec)
- [NTPSpec](#ntpspec)
- [NetworkAttachmentStatus](#networkattachmentstatus)
- [NetworkVirtualizationEdgeSpec](#networkvirtualizationedgespec)
- [OSPFSpec](#ospfspec)
- [PIMSpec](#pimspec)
- [PrefixSetSpec](#prefixsetspec)
- [ProbeSpec](#probespec)
- [RoutingPolicySpec](#routingpolicyspec)
- [SNMPSpec](#snmpspec)
- [StaticRouteSpec](#staticroutespec)
- [SyslogSpec](#syslogspec)
- [UserSpec](#userspec)
- [VLANSpec](#vlanspec)
- [VRFSpec](#vrfspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _string_ | Kind of the resource being referenced.<br />Kind must consist of alphanumeric characters or '-', start with an alphabetic character, and end with an alphanumeric character. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-zA-Z]([-a-zA-Z0-9]*[a-zA-Z0-9])?$` <br />Required: \{\} <br /> |
| `name` _string_ | Name of the resource being referenced.<br />Name must consist of lower case alphanumeric characters, '-' or '.', and must start and end with an alphanumeric character. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Required: \{\} <br /> |
| `apiVersion` _string_ | APIVersion is the api group version of the resource being referenced. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*\/)?([a-z0-9]([-a-z0-9]*[a-z0-9])?)$` <br />Required: \{\} <br /> |


#### User



User is the Schema for the users API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `User` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[UserSpec](#userspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[UserStatus](#userstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### UserRole



UserRole represents a role that can be assigned to a user.



_Appears in:_
- [UserSpec](#userspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | The name of the role. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### UserSpec



UserSpec defines the desired state of User



_Appears in:_
- [User](#user)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the User to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `username` _string_ | Assigned username for this user.<br />Immutable. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `password` _[PasswordSource](#passwordsource)_ | The user password, supplied in cleartext. |  | Required: \{\} <br /> |
| `roles` _[UserRole](#userrole) array_ | Role which the user is to be assigned to. |  | MaxItems: 64 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `sshPublicKey` _[SSHPublicKeySource](#sshpublickeysource)_ | SSH public key for this user. |  | Optional: \{\} <br /> |


#### UserStatus



UserStatus defines the observed state of User.



_Appears in:_
- [User](#user)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the User. |  | Optional: \{\} <br /> |


#### VLAN



VLAN is the Schema for the vlans API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `VLAN` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[VLANSpec](#vlanspec)_ | Specification of the desired state of the resource.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[VLANStatus](#vlanstatus)_ | Status of the resource. This is set and updated automatically.<br />Read-only.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### VLANSource



VLANSource identifies a VLAN either by literal ID or by reference to a managed VLAN resource.
Exactly one of ID or VLANRef must be specified.



_Appears in:_
- [MACTableEntryProbe](#mactableentryprobe)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _integer_ | ID is the literal VLAN ID on the device (1-4094).<br />Use this for VLANs that are not managed as VLAN resources. |  | Maximum: 4094 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `vlanRef` _[LocalObjectReference](#localobjectreference)_ | VLANRef references a managed VLAN resource in the same namespace.<br />The controller resolves the VLAN ID from this resource. |  | Optional: \{\} <br /> |


#### VLANSpec



VLANSpec defines the desired state of VLAN



_Appears in:_
- [VLAN](#vlan)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this vlan.<br />This reference is used to link the VLAN to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `id` _integer_ | ID is the VLAN ID. Valid values are between 1 and 4095.<br />Immutable. |  | Maximum: 4095 <br />Minimum: 1 <br />Required: \{\} <br /> |
| `name` _string_ | Name is the name of the VLAN. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[^\s]+$` <br />Optional: \{\} <br /> |
| `adminState` _[AdminState](#adminstate)_ | AdminState indicates whether the VLAN is administratively active or inactive/suspended. | Up | Enum: [Up Down] <br />Optional: \{\} <br /> |


#### VLANStatus



VLANStatus defines the observed state of VLAN.



_Appears in:_
- [VLAN](#vlan)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the VLAN. |  | Optional: \{\} <br /> |
| `routedBy` _[LocalObjectReference](#localobjectreference)_ | RoutedBy references the interface that provides Layer 3 routing for this VLAN, if any.<br />This field is set when an Interface of type RoutedVLAN references this VLAN. |  | Optional: \{\} <br /> |
| `bridgedBy` _[LocalObjectReference](#localobjectreference)_ | BridgedBy references the EVPNInstance that provides a L2VNI for this VLAN, if any.<br />This field is set when an EVPNInstance of type Bridged references this VLAN. |  | Optional: \{\} <br /> |


#### VRF



VRF is the Schema for the vrfs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `wireapi.dev/v1alpha1` | | |
| `kind` _string_ | `VRF` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[VRFSpec](#vrfspec)_ | spec defines the desired state of VRF<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Required: \{\} <br /> |
| `status` _[VRFStatus](#vrfstatus)_ | status of the resource. This is set and updated automatically.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#spec-and-status |  | Optional: \{\} <br /> |


#### VRFSource



VRFSource identifies a VRF/NetworkIntance either by literal name or by reference to a managed VRF resource.
Exactly one of Name or VRFRef must be specified.



_Appears in:_
- [PingProbe](#pingprobe)
- [RoutePresenceProbe](#routepresenceprobe)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the literal VRF name on the device (e.g., "management", "default").<br />Use this for VRFs that are not managed as VRF resources. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vrfRef` _[LocalObjectReference](#localobjectreference)_ | VRFRef references a managed VRF resource in the same namespace.<br />The controller resolves the device VRF name from this resource. |  | Optional: \{\} <br /> |


#### VRFSpec



VRFSpec defines the desired state of VRF



_Appears in:_
- [VRF](#vrf)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `deviceRef` _[LocalObjectReference](#localobjectreference)_ | DeviceName is the name of the Device this object belongs to. The Device object must exist in the same namespace.<br />Immutable. |  | Required: \{\} <br /> |
| `providerConfigRef` _[TypedLocalObjectReference](#typedlocalobjectreference)_ | ProviderConfigRef is a reference to a resource holding the provider-specific configuration of this interface.<br />This reference is used to link the VRF to its provider-specific configuration. |  | Optional: \{\} <br /> |
| `name` _string_ | Name is the name of the VRF.<br />Immutable. |  | MaxLength: 32 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `description` _string_ | Description provides a human-readable description of the VRF. |  | MaxLength: 255 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vni` _integer_ | VNI is the VXLAN Network Identifier for the VRF (always an L3).<br />Deprecated: Use the VNI field on the EVPNInstance resource instead. This field will be removed in a future release. |  | Maximum: 1.6777215e+07 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `routeDistinguisher` _string_ | RouteDistinguisher is the route distinguisher for the VRF.<br />Set to "Auto" for automatic derivation (equivalent to "rd auto").<br />Formats supported:<br /> - "Auto" (automatic derivation)<br /> - Type 0: ASN(0-65535):Number(0-4294967295)<br /> - Type 1: IPv4:Number(0-65535)<br /> - Type 2: ASN(65536-4294967295):Number(0-65535)<br />Validation via admission webhook for the VRF type. |  | Optional: \{\} <br /> |
| `routeTargets` _[RouteTarget](#routetarget) array_ | RouteTargets is the list of route targets for the VRF. |  | Optional: \{\} <br /> |


#### VRFStatus



VRFStatus defines the observed state of VRF.



_Appears in:_
- [VRF](#vrf)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.35/#condition-v1-meta) array_ | The conditions are a list of status objects that describe the state of the VRF. |  | Optional: \{\} <br /> |


#### VTEPPeerConnectivityProbe



VTEPPeerConnectivityProbe asserts that expected remote VTEP peers are present and operationally up.



_Appears in:_
- [ProbeSpec](#probespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `expectedPeers` _string array_ | ExpectedPeers lists remote VTEP IP addresses that must be present and up on the device. |  | MaxItems: 256 <br />MinItems: 1 <br />Required: \{\} <br /> |



## xe.cisco.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the xe.cisco.wireapi.dev v1alpha1 API group.




## xr.cisco.wireapi.dev/v1alpha1

Package v1alpha1 contains API Schema definitions for the xr.cisco.wireapi.dev v1alpha1 API group.



