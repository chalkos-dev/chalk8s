---
title: "Build a home lab"
description: "Run a chalkos-router router and up to three chalkos-k8s nodes on an IPv6 fabric as libvirt VMs, then on real machines"
---

# Build a home lab

This tutorial builds the home lab of the
[homelab example](https://github.com/chalkos-dev/chalkos-k8s/tree/main/examples/homelab) as
libvirt VMs on your workstation: a chalkos-router router and up to three Kubernetes control planes
behind it, on an IPv6 fabric of their own. The example's `vm.sh` creates the VMs with the ports
and disks the example's files name, so you install them with the files as they are. You install
the router and the nodes from the installer on a virtual USB stick, bring the cluster up, and test
two failures: a node keeps its address when one of its cables is pulled, and the Kubernetes API
stays up when one control plane goes down. Plan an afternoon; most of it goes into the first image
builds and the installs.

The same files run on real machines; [On real hardware](#on-real-hardware) lists what changes. The
lab builds its own images and installer with Nix. They carry no Bootstrap CA: a machine that waits
for its install accepts any chalkctl, and you check the machine by the certificate fingerprint on
its console.

!!! info "An advanced IPv6 and BGP setup"

    The lab shows chalkos-router and the BGP speaker of chalkos-k8s together; a home network does
    not need a BGP fabric, NAT64 or a tunnel. [Build a cluster on real machines](cluster-on-machines.md)
    builds a cluster on one IPv4 network without a router of its own, and explains the steps the
    two guides share in more depth.

## What you build

The router connects the WAN network to the fabric, which holds the router's second port and both
ports of each node. libvirt NATs the WAN network to your workstation's uplink. The workstation
reaches the router at its address on the WAN network, and the fabric through a WireGuard tunnel to
the router.

```mermaid
flowchart TB
    ws["workstation"]
    wan["WAN network chalkos-homelab-wan: NAT, IPv4 by DHCP"]
    router["router: NAT64, DNS64, router advertisements, NTP, BGP, WireGuard"]
    fabric["fabric network chalkos-homelab-fabric: IPv6"]
    node1["node1"]
    node2["node2"]
    node3["node3"]
    ws --- wan
    wan ---|wan| router
    ws -.->|WireGuard| router
    router ---|fabric| fabric
    fabric ---|fabric-a, fabric-b| node1
    fabric ---|fabric-a, fabric-b| node2
    fabric ---|fabric-a, fabric-b| node3
```

Every address of the fabric comes from one unique local /48, `fdc8:a1b2:c3d4::/48` in the example.
You replace it with a random /48 of your own in [Choose your own prefix](#choose-your-own-prefix).

| Use | Prefix or address |
| --- | --- |
| The fabric, which the router advertises | `fdc8:a1b2:c3d4:1::/64` |
| The router on the fabric: resolver, time server and the BGP neighbour of each node's `fabric-a` | `fdc8:a1b2:c3d4:1::1` |
| The router's second address on the fabric: the BGP neighbour of each node's `fabric-b` | `fdc8:a1b2:c3d4:1::2` |
| node1, node2 and node3, each on its dummy interface `node0` | `fdc8:a1b2:c3d4:ff::11`, `::12` and `::13` |
| The Kubernetes API's VIP | `fdc8:a1b2:c3d4:ff::10` |
| The WireGuard tunnel: the router and the workstation | `fdc8:a1b2:c3d4:f0::1` and `::2`, in `fdc8:a1b2:c3d4:f0::/64` |
| NAT64 prefix | `64:ff9b::/96` |
| AS numbers | 65000 for the router, 65001 for every node |
| The WAN network and the workstation on it | `192.168.246.0/24` and `192.168.246.1` |
| The router on the WAN network | `192.168.246.2`, the network's static lease for the router's `wan` port |

The fabric carries IPv6 alone. The router's advertisements give every port on the fabric an address
by SLAAC, a default gateway, the resolver and the NAT64 prefix. The resolver answers every name
with addresses in `64:ff9b::/96`, and the NAT64 carries connections to them to the IPv4 internet,
out of the router's `wan` port.

A node's own address is a /128 on its dummy interface `node0`. FRR, the BGP speaker of the nodes'
image, announces it to the router over a session on each port, and the control plane that holds
the API's VIP announces the VIP the same way. The router then has two equal paths to each address.
When a cable or port fails, BFD ends that port's session within about a second, and the router
forwards over the other port. The router sends each node a default route over the same
sessions, which FRR installs with the node's own address as its source: a node reaches the other
nodes, the API's VIP and the internet from the address its certificates name, which etcd checks
of its peers. Traffic between the nodes passes through the router, so the cluster depends on the
router. That holds for the ports' fabric addresses too: the router advertises the fabric's prefix
off-link, with a route to it through itself, so a node answers another through the router. The
router's firewall tracks connections, and drops one whose answers bypass it. The advertisements
also route the tunnel's prefix through the router, so the workstation reaches a node's port
before BGP comes up.

## Before you begin

You need:

- an x86-64 Linux workstation with KVM and about 6 GiB of free memory for the router and one node,
  or 14 GiB for the router and three nodes;
- system libvirt (`qemu:///system`) with `virsh`, OVMF, the UEFI firmware for QEMU, and swtpm, the
  TPM emulator, and your user in the `libvirt` group, so that it manages the VMs without sudo; on
  NixOS, `virtualisation.libvirtd.enable` and `virtualisation.libvirtd.qemu.swtpm.enable` provide
  them;
- room in libvirt's storage pool `default`, `/var/lib/libvirt/images`, for disks that grow to
  32 GiB for the router and 64 GiB for each node;
- [Nix](https://nixos.org/download/) with flakes enabled, git, and WireGuard's `wg-quick` from your
  distribution;
- optionally virt-manager, which shows a VM's screen.

## Prepare the files

The example is part of the chalkos-k8s repository. Copy it into a repository of your own, and put
it under git, because Nix reads a flake from the files git tracks. Nix copies those files into the
Nix store, which every user of the workstation reads, so first keep the two files out of git that
will hold the router's WireGuard key and the BGP password:

```sh
git clone https://github.com/chalkos-dev/chalkos-k8s
cp -r chalkos-k8s/examples/homelab homelab
cd homelab
printf '%s\n' router/secrets.yaml bgp/secrets.yaml >> .gitignore
git init && git add .
```

Run every later command in `homelab`. The example's files explain themselves in comments:

| File | Holds |
| --- | --- |
| `flake.nix` | Builds `router-metal` with chalkos-router's `nixosModules.router`, `node-metal` with `chalkos-k8s.nixosModules.k8s`, and the installer. |
| `chalkos.yaml` | The cluster `edge` of the flavor `router` with the router, and the cluster `lab` of the flavor `k8s` with the three nodes, each with its image, files, secrets file and addresses. |
| `router/router.yaml`, `router/nat64.yaml`, `router/secrets.yaml` | The router's ports, disk, firewall, resolver, time server, BGP and WireGuard; its NAT64; its WireGuard key and BGP password. |
| `cluster/cluster.yaml`, `cluster/endpoints.yaml` | The Kubernetes cluster that all three nodes share, with the container images it runs, and the Endpoint of the API server, whose address is the VIP. |
| `bgp/fabric.yaml`, `bgp/secrets.yaml` | The nodes' ports, their BGP sessions with the router, and the password. |
| `nodes/node1.yaml` to `nodes/node3.yaml` | Each node's ports, disk, address and BGP speaker. |
| `cluster/air-gapped.yaml` | The cluster registry and time server of [Run the home lab without internet access](home-lab-air-gap.md). |
| `vm.sh` | Creates and runs the VMs; `./vm.sh help` lists its commands. |

The files hold two clusters, so every chalkctl command of this tutorial names its cluster with
`-c`, short for `--cluster`: `edge` for the router, `lab` for the nodes. chalkctl reaches the
nodes through the router, so bring `edge` up first.

### Get the tools

The flake's shell holds chalkctl and chalkbuild of the chalkos revision that chalkos-k8s pins,
with kubectl, jq, openssl, wg, skopeo and yq. Lock the flake's chalkos-k8s input and enter the
shell:

```sh
nix flake lock
nix develop
```

Run every later command of this tutorial in that shell, so that chalkctl and the images come from
the same chalkos revision. `vm.sh` uses your workstation's libvirt, which the shell leaves on the
path.

The diagnostic `addresses`, which shows a machine's ports, prints JSON, as `ip -json address show`
does. Keep a jq filter in the shell that turns it into a line per port, with the port's name, MAC
address, state and addresses beyond the link:

```sh
ports='.[] | [.ifname, .address, .operstate,
  ([.addr_info[] | select(.scope == "global") | .local] | join(" "))] | @tsv'
```

### Generate the lab's secrets

Each cluster has a secrets file of its own. Generate both and issue yourself a client file with the
operator role for each cluster, as
[Generate the cluster's secrets](cluster-on-machines.md#generate-the-clusters-secrets) and
[Issue your client file](cluster-on-machines.md#issue-your-client-file) describe:

```sh
chalkctl gen secrets -c edge --plaintext
chalkctl gen secrets -c lab --plaintext
chalkctl client new -c edge --name=alice --role=operator
chalkctl client new -c lab --name=alice --role=operator
```

`gen secrets` writes `edge.json` and `lab.json` and their public halves, which the `Cluster`
documents of `chalkos.yaml` name, so the commands of this tutorial do not name them. The example's
`.gitignore` keeps the secrets files out of git. `client new` writes each client into a chalkctl
[context](https://chalkos.dev/operate/contexts/) named after its cluster, `edge` and `lab`. Both
contexts name this directory's `chalkos.yaml`, and a command with `-c edge` or `-c lab` takes the
client of that cluster's context.

!!! info "The secrets files are in plain text"

    This tutorial keeps the secrets files in plain text for simplicity. Each file holds its
    cluster's private keys, so a real deployment encrypts it with age or SOPS, as
    [Manage secrets](https://chalkos.dev/operate/secrets/) describes.

#### Switch between edge and lab

The first context, `edge`, is the current one. `chalkctl context use lab` makes `lab` current, so
the lab's commands run without `-c`, and `--context edge` runs one command on the router. The two
`status` commands reach the router and node1 only once both are installed, at the end of
[Install the nodes](#install-the-nodes):

```sh
chalkctl context use lab
chalkctl status node1
chalkctl status router --context edge
```

To see the current context in your prompt, add this to `~/.bashrc` or `~/.zshrc`; zsh also needs
`setopt PROMPT_SUBST`:

```sh
chalkos_ps1() { local c; c=$(chalkctl context current 2>/dev/null) && [ -n "$c" ] && printf '[%s] ' "$c"; }
PS1='$(chalkos_ps1)'"$PS1"
```

### Choose your own prefix

Generate the first 48 bits of a unique local prefix, and replace the example's in every file:

```sh
set -- $(od -An -N5 -tu1 /dev/urandom)
ula=$(printf 'fd%02x:%x:%x' "$1" $(($2 * 256 + $3)) $(($4 * 256 + $5)))
echo "$ula"
grep -rlF fdc8:a1b2:c3d4 --exclude-dir=.git . | xargs sed -i "s/fdc8:a1b2:c3d4/$ula/g"
```

The command prints a prefix such as `fd3b:99df:9be2`. The rest of this tutorial shows the example's
`fdc8:a1b2:c3d4`; read yours in its place.

### Make the WireGuard keys and the BGP password

Make a key pair for the router and one for the workstation. The example's `.gitignore` keeps the
private keys, `*.key`, out of git:

```sh
(umask 077 && wg genkey | tee router.key | wg pubkey > router.pub)
(umask 077 && wg genkey | tee workstation.key | wg pubkey > workstation.pub)
```

Replace the example's keys: the router's private key goes into `router/secrets.yaml`, and the
workstation's public key into the `WireGuardPeer` of `router/router.yaml`:

```sh
sed -i "s|uBjWXU2Bu/LvLVRo+dtAte3VHt75d9W7DPxsEhZrm24=|$(cat router.key)|" router/secrets.yaml
sed -i "s|cK0R7bvqvEfk07xvf9i71Jj0ATJEGaKZ3gs1zBXr1m0=|$(cat workstation.pub)|" router/router.yaml
```

The router and the nodes share one BGP password, in `router/secrets.yaml` and `bgp/secrets.yaml`.
Replace the example's with a random one in both:

```sh
sed -i "s/example-password/$(openssl rand -hex 16)/" router/secrets.yaml bgp/secrets.yaml
```

The two files now hold real secrets in plain text. `.gitignore` keeps them out of git and the Nix
store; chalkctl reads them from the working tree. Keep a backup of them with the secrets files.

## Build the images and the installer

Build the two images where the cluster files expect them, and the installer beside them:

```sh
git add .
nix build .#router-metal -o images/router-metal
nix build .#node-metal -o images/node-metal
nix build .#installer -o images/installer
```

The first build takes a while. The router's image carries chalkos-router and no Kubernetes; the
nodes' image carries the k8s flavor and FRR. `images/installer/` holds the installer's builds,
among them the raw image `chalkos-installer.raw`, which `vm.sh` plugs into a VM as a USB stick.
The installer holds no config of a node: it takes addresses on every Ethernet port, by DHCP and
from router advertisements.

The nodes' image declares the cluster's Kubernetes CAs and keys.
[`chalkctl secrets sync`](https://chalkos.dev/reference/cli/chalkctl_secrets_sync/) generates them
from the built images, and `chalkctl install` refuses an image whose materials the file lacks:

```sh
chalkctl secrets sync -c edge
chalkctl secrets sync -c lab
```

## Create the VMs

!!! info "Secure Boot"

    The guide installs the lab without Secure Boot. To use it, follow
    [Install with Secure Boot](../k8s/secure-boot.md#in-the-home-lab) from here: it signs the
    builds, creates the VMs with `--secure-boot` and enrols the keys before each install. Turning
    Secure Boot on after the install makes a node ask for its recovery key at every boot.

Create the lab's networks and VMs:

```sh
./vm.sh create --nodes 3
```

`vm.sh` uses system libvirt and checks first that it has OVMF and swtpm. It defines and starts the
two networks, and defines the router and the nodes, switched off, each with UEFI firmware, a TPM
2.0, an empty disk and virtio network ports. The MACs and the disk serials are those the example's
files select:

| VM | Memory, vCPUs, disk | Ports | Disk serial |
| --- | --- | --- | --- |
| router | 2 GiB, 2, 32 GiB | `wan` `02:00:00:00:01:01` on the WAN network, `fabric` `02:00:00:00:01:02` on the fabric | `chalkos-router` |
| node1 | 4 GiB, 4, 64 GiB | `fabric-a` `02:00:00:00:11:01` and `fabric-b` `02:00:00:00:11:02`, both on the fabric | `chalkos-node1` |
| node2, node3 | as node1 | as node1, with `12` and `13` in place of `11` | `chalkos-node2`, `chalkos-node3` |

`--nodes 1` or `--nodes 2` creates fewer nodes; run `create` again with a larger number to add the
others later. With fewer nodes, skip the steps for the missing ones. The test of the VIP in
[Check BGP and failover](#check-bgp-and-failover) needs three. `./vm.sh status` shows the VMs'
states and disks.

## Install the router

The router goes first, because the nodes' installers take their addresses from its advertisements
on the fabric.

### Boot the installer

Plug the installer in as a USB stick, start the router and open its serial console:

```sh
./vm.sh insert router
./vm.sh start router
./vm.sh console router
```

The stick comes second in the boot order, after the empty system disk, so the firmware boots the
installer. Ctrl+] leaves the console. chalkd prints its certificate's fingerprint, 64 hex
characters, and the address the WAN network's DHCP server gave the `wan` port:

```text
chalkd: maintenance mode, accepting any client; certificate fingerprint <fingerprint>
chalkd: addresses 192.168.246.2; certificate fingerprint <fingerprint>
```

The WAN network leases `192.168.246.2` to the router's MAC, the address `chalkos.yaml` names for
the router, so the commands below need no `--address`. The installer's certificate is
self-signed, and the commands below accept it with `--insecure`, which prints the fingerprint it
accepted. Compare it with the console's: a different fingerprint means another machine answered at
the address. To accept only your own chalkctl instead, give the images a Bootstrap CA, as
[The Bootstrap CA in the images](https://chalkos.dev/get-started/decisions/#the-bootstrap-ca-in-the-images)
explains.

### Install

`router/router.yaml` names the ports by their permanent MAC addresses in two `Link` documents,
which rename them to `wan` and `fabric` at the installed router's first boot, and selects the
system disk by its serial, `chalkos-router`. Every other document names the ports `wan` and `fabric`. Check the files
against the images, and install the router:

```sh
chalkctl validate -c edge
chalkctl install router -c edge --insecure
```

`chalkctl validate` prints a line per node, and names the document and field of each mistake.
`chalkctl install` prints the disk and the image it installs, then that the router is installed and
reboots, and how to read its recovery key. The router reboots into its image, renames its ports and
takes `192.168.246.2` on `wan` again. Unplug the stick once the console shows
`chalkd: normal mode`:

```sh
./vm.sh eject router
```

When `eject` says the router has not released the stick yet, run it again. The installer refuses a
disk that holds data; `--wipe-disk` replaces it, as
[Replace what a disk holds](https://chalkos.dev/operate/install/#replace-what-a-disk-holds)
describes. To install a VM again, insert the stick, start the VM and press Esc while the firmware
starts: its boot manager lists the stick.

### Check the router

`chalkctl status` reaches the router at its address in the cluster files, with the client of the
context `edge`:

```sh
chalkctl status router --context edge
```

Its router section lists the NAT64 `nat64` with its sessions and bindings. The `addresses`
diagnostic shows the renamed ports, `wan` with its lease and `fabric` with `fdc8:a1b2:c3d4:1::1`
and `::2`, and `wg0` with `fdc8:a1b2:c3d4:f0::1`:

```sh
chalkctl node diag router --context edge addresses \
  | jq -r "$ports"
```

## Connect the workstation

The workstation reaches the fabric through the router's WireGuard interface `wg0`. Its config for
wg-quick holds the workstation's private key, so create the file readable by root alone first:

```sh
sudo install -m 600 /dev/null /etc/wireguard/homelab.conf
```

Then write the config into it, with the workstation's private key and the router's public key:

```ini title="/etc/wireguard/homelab.conf"
[Interface]
PrivateKey = <contents of workstation.key>
Address = fdc8:a1b2:c3d4:f0::2/64

[Peer]
PublicKey = <contents of router.pub>
Endpoint = 192.168.246.2:51820
AllowedIPs = fdc8:a1b2:c3d4::/48
PersistentKeepalive = 25
```

`AllowedIPs` sends the lab's /48 through the tunnel and nothing else. Keep `PersistentKeepalive`:
after each config delivery the router reaches the workstation again only once the workstation
sends. [Configure the laptop](https://router.chalkos.dev/configure/wireguard/#configure-the-laptop)
explains the config. Bring the tunnel up and ping the router's fabric address:

```sh
sudo wg-quick up homelab
ping -c 3 fdc8:a1b2:c3d4:1::1
```

The diagnostic `wireguard interface=wg0` shows the router's side of the tunnel, with the
workstation's peer and its latest handshake.

## Install the nodes

Install node1, node2 and node3 one after another, with the same steps.

### Boot the installer

Plug the installer in, start the node and open its console, as for the router:

```sh
./vm.sh insert node1
./vm.sh start node1
./vm.sh console node1
```

chalkd prints `addresses none yet` until the router's advertisements arrive. They give each port
two addresses of the fabric's prefix, one made from the port's MAC address and one at random:

```text
chalkd: addresses fdc8:a1b2:c3d4:1:0:ff:fe00:1101 fdc8:a1b2:c3d4:1:0:ff:fe00:1102 <random> <random>; certificate fingerprint <fingerprint>
```

The ones made from the MAC addresses end in `1101` and `1102`; the commands below use them. A
port without an address of the fabric has no link, or the router sends no advertisements:
[Troubleshooting](#troubleshooting) covers both. `chalkos.yaml` names node1's own address, which
the node takes only once installed, so pass the installer's with `--address`.

### Check the node's file

`bgp/fabric.yaml`, which every node gets, configures the ports `fabric-a` and `fabric-b`: a
`Network` document for each, which takes the resolver and the routes to the fabric and the tunnel
from the router's advertisements, and a `BGPPeer` for each, a session to one of the router's two
addresses, which takes the default route.
`nodes/node1.yaml` holds everything that differs between the nodes:

```yaml title="nodes/node1.yaml"
--8<-- "examples/homelab/nodes/node1.yaml"
```

`node0` is a dummy interface that holds the node's address, `fdc8:a1b2:c3d4:ff::11`, which no
cable can take away. The `Node` document makes the node a control plane and names `node0` as the
interface it adds the API's VIP to while it holds it, and the `BGPSpeaker` announces the addresses
of `node0`. node2 and node3 differ in their MACs, disk serial, address and router ID.
[Announce addresses with BGP](../k8s/bgp.md) explains the speaker and the peers.

### Install

Validate the files and install the node at the installer's address:

```sh
chalkctl validate -c lab
chalkctl install node1 -c lab --address=fdc8:a1b2:c3d4:1:0:ff:fe00:1101 --insecure
```

Compare the fingerprint chalkctl prints with the console's. The node reboots into its image,
brings up `node0` and starts FRR, whose sessions announce the node's address to the router. Unplug
the stick once the console shows `chalkd: normal mode`:

```sh
./vm.sh eject node1
```

chalkctl reaches the node at its own address from now on. The node has no Kubernetes materials
until the cluster comes up, so its status reads `kubernetes: control plane, no materials`:

```sh
chalkctl status node1 -c lab
```

Repeat the steps for node2 and node3, with the installer addresses that end in `1201` and `1301`.

## Bring the cluster up

Once the nodes are installed, deliver the cluster's config with
[`chalkctl config apply`](https://chalkos.dev/reference/cli/chalkctl_config_apply/). The secrets
file does not record the cluster `lab` as initialized yet, so the delivery brings it up:

```sh
chalkctl config apply -c lab
```

chalkctl gives node1 its materials and bootstraps the cluster there: node1 starts etcd and the
control plane, wins the election for the VIP, adds `fdc8:a1b2:c3d4:ff::10` to `node0`, and FRR
announces it. node2 and node3 then join one at a time. Pulling the components' images through the
NAT64 takes most of the time. [Bring up a cluster](../k8s/bootstrap.md) explains each step.

Write an admin kubeconfig, valid for 8 hours, and list the nodes through the VIP:

```sh
chalkctl k8s kubeconfig -c lab
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
```

The three nodes show `Ready`; a node may show `NotReady` for the first minute, until flannel runs
on it. `kubectl get nodes -o wide` shows each node's /128 on `node0` as `INTERNAL-IP`.
[Get kubeconfigs](../k8s/kubeconfig.md) covers other kubeconfigs.

The nodes reach the IPv4 internet through the router. `dns-query` asks the router's resolver for
`ipv4only.arpa`, which has IPv4 addresses alone, and DNS64 answers with addresses in the NAT64's
prefix. `tcp-connect` opens a connection to `1.1.1.1` through that prefix:

```sh
chalkctl node diag node1 -c lab dns-query name=ipv4only.arpa type=AAAA
chalkctl node diag node1 -c lab tcp-connect address=64:ff9b::101:101 port=443
```

## Check BGP and failover

### The sessions

Each node runs a session on each port. The node's `bgp:` block in `chalkctl status` lists them as
`router-fabric-a` and `router-fabric-b`, each with its state, the prefixes received and sent, and
BFD:

```sh
chalkctl status node1 -c lab
chalkctl node diag node1 -c lab bgp-summary
```

The router's `bgp:` block lists every node port under its peer `nodes`. The VIP's holder sends
two routes on each session, its own address and the VIP, and the other nodes one. The router's
kernel holds each route with two next hops, one per port:

```sh
chalkctl router routes --context edge --node router \
  --prefix fdc8:a1b2:c3d4:ff::/64 --protocol bgp
```

[Deliver and check the sessions](../k8s/bgp.md#deliver-and-check-the-sessions) reads the
diagnostics' output.

### Pull a cable

Start a ping of node1's address from the workstation in a second terminal, and pull the cable of
node1's port `fabric-a`:

```sh
ping fdc8:a1b2:c3d4:ff::11
./vm.sh link node1 a down
```

Within about a second, BFD ends the session on that port, and the route to node1 keeps one next
hop. The ping goes on, losing a packet or two at most. Plug the cable back in, and the session
comes back within seconds:

```sh
./vm.sh link node1 a up
```

### Take the VIP's holder down

This test needs three nodes: a cluster of one or two control planes loses etcd's quorum while one
reboots. `chalkctl status` shows `vip: holder` on the control plane that holds the VIP. Reboot it,
here node1:

```sh
chalkctl node reboot node1 -c lab
```

chalkctl checks that etcd keeps its quorum without node1, drains it, reboots it and uncordons it.
Another control plane wins the election once node1's lease runs out, adds the VIP to its `node0`,
and its FRR announces it. `kubectl get nodes` answers again once the router has the new route. For
a harder test, cut the holder's power with `./vm.sh poweroff node1` instead, and start it again
with `./vm.sh start node1`.

## Change things later

To change the cluster, change its files, validate them, and deliver them:

```sh
chalkctl validate -c lab
chalkctl config apply -c lab
```

Deliver a change of the router's ports or firewall on trial, so that the router rolls it back when
chalkctl loses it. A delivery renames a router port at once when its `Link` document gives it a new
name, so change every document that names the port in the same delivery:

```sh
chalkctl config apply router -c edge --try 5m
```

New images reach the lab as on any cluster: update the flake's lock, enter the shell again, build
the images again, [sign them](../k8s/secure-boot.md#upgrade-with-secure-boot) when the lab uses
Secure Boot, and roll them out with
[`chalkctl upgrade`](https://chalkos.dev/reference/cli/chalkctl_upgrade/). While the router
reboots, the nodes lose each other, the Kubernetes API and the internet, so upgrade the router in a
step of its own:

```sh
nix flake update chalkos-k8s
nix develop
nix build .#router-metal -o images/router-metal
nix build .#node-metal -o images/node-metal
chalkctl upgrade -c lab
chalkctl upgrade router --context edge
```

`./vm.sh shutdown <vm>` shuts a VM down, and `./vm.sh start <vm>` starts it again; start the router
first. `./vm.sh cleanup` deletes the VMs with their disks, firmware variables and TPMs, and both
networks. The files and the secrets stay. To build the lab again, start at
[Create the VMs](#create-the-vms).

## On real hardware

The same files run on four amd64 machines with UEFI firmware, a TPM 2.0 and two Ethernet ports
each, as chalkos's [requirements](https://chalkos.dev/get-started/requirements/) list them. The
router needs a disk of at least 16 GiB and each node a larger one, for the containers' images and
etcd. You also need an unmanaged switch with at least seven ports, a USB stick of at least 1 GiB,
and a home router that hands out IPv4 addresses by DHCP and reserves an address for a MAC address.
Your home network takes the place of the WAN network, the switch that of the fabric, and the
workstation sits on the home network.

These steps change:

- Write `images/installer/chalkos-installer.iso` to the USB stick, as
  [Write the installer to a USB stick](cluster-on-machines.md#write-the-installer-to-a-usb-stick)
  describes, and boot each machine from it.
- Cable one of the router's ports to the home network and the other to the switch. Put the ports'
  MAC addresses and the disk's serial into `router/router.yaml`, as chalkos-router's
  [Adapt the files to the machine](https://router.chalkos.dev/guides/home-lab/#adapt-the-files-to-the-machine)
  describes: the port that takes an address from the home network is `wan`.
- Reserve an IPv4 address for the `wan` port's MAC on the home router. Put it in place of
  `192.168.246.2` in `chalkos.yaml` and in the WireGuard `Endpoint`.
- Cable both ports of each node to the switch. Put the ports' MAC addresses into the node's `Link`
  documents and its disk's serial into its `SystemDisk`; which port is `fabric-a` does not matter.
  A node without a screen shows no address: the router's neighbour table lists the installer's
  ports, each with the fabric address it takes. Boot one node at a time, so the new lines are its
  own:

    ```sh
    chalkctl node diag router --context edge neighbours \
      | jq -r '.[] | select(.dev == "fabric" and (.dst | startswith("fe80::")))
          | [.lladdr, (.dst | ltrimstr("fe80::") | split(":") | [range(4 - length) | "0"] + .
            | "fdc8:a1b2:c3d4:1:" + join(":"))] | @tsv'
    ```

- In the failover tests, pull a cable from the switch in place of `./vm.sh link`, and cut a node's
  power in place of `./vm.sh poweroff`.

## Troubleshooting

### A VM does not boot the installer

The firmware boots the system disk first and the stick only when the disk boots nothing. To boot
the installer on a VM that has a system, press Esc while the firmware starts and pick the stick in
the boot manager. After `./vm.sh insert`, `./vm.sh status <vm>` lists the stick as `sdc`.

### The router is not at 192.168.246.2

The WAN network leases `192.168.246.2` to the MAC `02:00:00:00:01:01` alone; `./vm.sh status`
shows the router's lease. When the router has none, check with the `addresses` diagnostic, at the
address its console shows, that the `wan` port has that MAC. A port that keeps its kernel name has
a wrong MAC in its `Link` document.

### A node's port gets no address of the fabric

Check that the router's `fabric` port holds `fdc8:a1b2:c3d4:1::1`, as in
[Check the router](#check-the-router). When `fabric` is missing and a port of the kernel's name
shows instead, correct the MAC address of the router's `Link` document and deliver it with
`chalkctl config apply router -c edge --try 5m`. A node port that shows `DOWN` has no link:
`./vm.sh link <node> a up` or `b up` plugs its cable back in. An installed node configures only the
ports named `fabric-a` and `fabric-b`, so a port that keeps its kernel name has a wrong MAC in its
`Link` document.

### A BGP session does not come up

The router's `bgp:` block shows no line for a port that never connected, and chalkctl does not
reach the node at its own address. Reach it at a port's address of the fabric, such as
`fdc8:a1b2:c3d4:1:0:ff:fe00:1101` for node1, and check the ports' names and the BGP password, as
[A session does not come up](../k8s/bgp.md#a-session-does-not-come-up) describes.

### A name does not resolve, or the tunnel has no handshake

The router's home lab guide covers both:
[a name that does not resolve](https://router.chalkos.dev/guides/home-lab/#a-name-does-not-resolve-or-a-connection-to-the-internet-fails)
and [a tunnel without a handshake](https://router.chalkos.dev/guides/home-lab/#the-tunnel-has-no-handshake).
Run its diagnostics with `--context edge`.

### The bring-up waits for a node

Read the node's `kubernetes:` section in `chalkctl status`, and its agent's journal with
`chalkctl logs <node> --unit k8s-agent.service`. [Troubleshoot Kubernetes](../k8s/troubleshooting.md)
lists the common causes.

## What next

- [Run the home lab without internet access](home-lab-air-gap.md) cuts the fabric off the
  internet and serves the container images from the cluster registry.
- [Manage the lab from inside it](home-lab-controller.md) hands the lab and the router to the
  chalkos controller, which runs in the lab's own Kubernetes cluster.
- [Run a highly available control plane](../k8s/ha-control-plane.md) explains the VIP's election,
  and how to replace a control plane.
- [Announce addresses with BGP](../k8s/bgp.md) covers the nodes' BGP speaker.
- [chalkos-router](https://router.chalkos.dev/) covers the router's firewall, BGP, NAT64, time
  server and WireGuard.
- [Write a BGP extension](../extend/bgp-extension.md) writes a BGP speaker of your own for the lab's nodes.
