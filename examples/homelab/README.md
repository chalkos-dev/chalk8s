# A chalkos-k8s home lab

This example builds a home lab of a chalkos-router router and up to three Kubernetes control planes
behind it, on an IPv6 fabric. It runs first as libvirt VMs on a Linux workstation, which `vm.sh`
creates, and then on amd64 machines with two Ethernet ports each and an unmanaged switch: on
machines, the files change only in the ports' MAC addresses, the disks' serials and the router's
address on the home network. The router gives the fabric its addresses, a resolver with DNS64, a
time server and a NAT64 to the IPv4 internet, and a WireGuard tunnel for the workstation. Each node
announces its address over BGP on both of its ports, so it stays reachable when one cable fails.

The guide [Build a home lab](https://k8s.chalkos.dev/guides/home-lab/) takes you from the empty
VMs, or the bare machines, to the running cluster: it shows how to create the VMs, find each
machine's ports and disks, adapt these files, install the nodes and test a failover. Its source is
[`docs/guides/home-lab.md`](../../docs/guides/home-lab.md).

| File | Holds |
| --- | --- |
| `flake.nix` | Builds `router-metal` with chalkos-router's router module, `node-metal` with the k8s flavor, and the installer, each into `images/`. The images carry no Bootstrap CA. |
| `chalkos.yaml` | The cluster files: the cluster `edge` of the router and the cluster `lab` of the three nodes, each with its image, files and secrets file, and the address chalkctl reaches each node at. Two lines marked `AIR GAP` switch the lab between connected and air-gapped. |
| `router/router.yaml` | The router's ports, disk, firewall, resolver, time server, BGP and WireGuard. |
| `router/nat64.yaml` | The router's NAT64, the fabric's way to the IPv4 internet. |
| `router/secrets.yaml` | The router's WireGuard key and BGP password, as example values. |
| `cluster/cluster.yaml` | The Kubernetes cluster that all three nodes share, with the container images it runs. |
| `cluster/endpoints.yaml` | The Endpoint of the API server, whose address is the VIP. |
| `bgp/fabric.yaml`, `bgp/secrets.yaml` | The nodes' ports, their BGP sessions with the router, and the password. |
| `nodes/node1.yaml` to `nodes/node3.yaml` | Each node's ports, disk, address and BGP speaker. |
| `cluster/air-gapped.yaml` | The nodes' cluster registry and time server in the optional variant without internet access, which `chalkos.yaml` lists in place of `router/nat64.yaml`. |
| `vm.sh` | Creates the lab as libvirt VMs with the files' MACs and disk serials, plugs the installer in as a USB stick, pulls cables and deletes the lab. |

The secrets in `router/secrets.yaml` and `bgp/secrets.yaml` are public example values. Replace them
before you use the files, as the guide describes.

The [BGP extension example](../bgp-extension/) accompanies the separate guide
[Write a BGP extension](https://k8s.chalkos.dev/guides/bgp-extension/), which builds on this lab.
