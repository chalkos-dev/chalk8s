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

The same files run on real machines. Notes titled "On real hardware" say what changes at each step:
the ports' MAC addresses, the disks' serials and the router's address on your home network.

The lab builds its own images and installer with Nix, so you can sign them for Secure Boot. The
images carry no Bootstrap CA: a machine that waits for its install accepts any chalkctl, and you
check the machine by the certificate fingerprint on its console.

!!! info "An advanced IPv6 and BGP setup"

    The lab's BGP fabric, IPv6-only nodes, NAT64 and WireGuard tunnel show chalkos-router and the
    BGP speaker of chalkos-k8s together; a home network does not need them. This guide covers what
    differs from [Build a cluster on real machines](cluster-on-machines.md), which has one network,
    IPv4 and no router of its own. That guide explains the steps this one shares with it in more
    depth.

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
with addresses in `64:ff9b::/96`, made from its IPv4 addresses, and the NAT64 carries connections
to them to the IPv4 internet, out of the router's `wan` port.

A node's own address is a /128 on its dummy interface `node0`. FRR, the BGP speaker of the nodes'
image, announces it to the router over a session on each port, each to one of the router's two
addresses on the fabric, and the control plane that holds the API's VIP announces the VIP the same
way. The router then has two equal paths to each address. When a cable or port fails, BFD ends that
port's session within about a second, and the router forwards over the other port. In the other
direction, the node takes its default gateway from the advertisements of either port, so the
installer and the installed nodes reach the workstation and the IPv4 internet before BGP comes up.
Traffic between the nodes' routed addresses passes through the router, so the cluster depends on
the router.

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
- an age key or an SSH key of type ed25519 or RSA to encrypt the lab's secrets to;
- optionally virt-manager, which shows a VM's screen.

!!! note "On real hardware"

    You need four amd64 machines with UEFI firmware, a TPM 2.0 and two Ethernet ports each, a disk
    of at least 16 GiB for the router and a larger one for each node, which holds the containers'
    images and etcd; chalkos's [requirements](https://chalkos.dev/get-started/requirements/) list
    the rest. You also need an unmanaged switch with at least seven ports, a USB stick of at least
    1 GiB, and a home router that hands out IPv4 addresses by DHCP and reserves an address for a
    MAC address. Your home network takes the place of the WAN network, the switch that of the
    fabric, and the workstation sits on the home network.

### Secure Boot is optional

The guide installs the lab without Secure Boot, with the unsigned images and installer. Decide
before you create the VMs: `./vm.sh create --secure-boot` gives them UEFI firmware with Secure Boot
in Setup Mode, which accepts your keys from `chalkctl secureboot enroll`. Turning Secure Boot on
after the install changes PCR 7, and the node then asks for its recovery key at every boot until
you install it again. The steps marked "with Secure Boot" add it.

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
| `chalkos.yaml` | The cluster files: the cluster `edge` of the flavor `router` with the router, the cluster `lab` of the flavor `k8s` with the three nodes, each with its image, files and secrets file, and the address chalkctl reaches each node at. Two lines marked `AIR GAP` switch the lab to the variant without internet access. |
| `router/router.yaml` | The router's ports, disk, firewall, resolver, time server, BGP and WireGuard. |
| `router/nat64.yaml` | The router's NAT64, the fabric's way to the IPv4 internet. |
| `router/secrets.yaml` | The router's WireGuard key and BGP password. |
| `cluster/cluster.yaml` | The Kubernetes cluster that all three nodes share, with the container images it runs. |
| `cluster/endpoints.yaml` | The Endpoint of the API server, whose address is the VIP. |
| `cluster/air-gapped.yaml` | The nodes' cluster registry and time server in the lab without internet access, an optional variant near the end of this tutorial. |
| `bgp/fabric.yaml`, `bgp/secrets.yaml` | The nodes' ports, their BGP sessions with the router, and the password. |
| `nodes/node1.yaml` to `nodes/node3.yaml` | Each node's ports, disk, address and BGP speaker. |
| `vm.sh` | Creates and runs the VMs; `./vm.sh help` lists its commands. |

The files hold two clusters, so every chalkctl command of this tutorial names its cluster with
`-c`, short for `--cluster`: `edge` for the router, `lab` for the nodes. `export
CHALKOSCLUSTER=lab` makes `lab` the default of the commands that name none. chalkctl reaches the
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

Each cluster has a secrets file of its own, which its `Cluster` document names. Generate both and
issue yourself a client file with the operator role for each cluster, as
[Generate the cluster's secrets](cluster-on-machines.md#generate-the-clusters-secrets) and
[Issue your client file](cluster-on-machines.md#issue-your-client-file) describe:

```sh
chalkctl gen secrets -c edge \
  --recipient "$(cat ~/.ssh/id_ed25519.pub)" --recipient <backup-key>
chalkctl gen secrets -c lab \
  --recipient "$(cat ~/.ssh/id_ed25519.pub)" --recipient <backup-key>
chalkctl client new -c edge --name=alice --role=operator --out ~/.config/chalkos/edge.json
chalkctl client new -c lab --name=alice --role=operator
```

`gen secrets` writes `edge.age` and `lab.age` and their public halves, `edge.pub.json` and
`lab.pub.json`. Each `Cluster` document of `chalkos.yaml` names its secrets file in
`spec.secrets.file`, and chalkctl reads it from there, so the commands of this tutorial do not
name it. A client file belongs to one cluster: the lab's goes to `~/.config/chalkos/config`, where
chalkctl reads it by default, and the router's commands that take a client file name the edge's
with `--config`. A command that takes a client file uses it in place of the secrets file. The
Kubernetes CAs come once the nodes' image is built, in
[Build the images and the installer](#build-the-images-and-the-installer).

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
private keys, `*.key`, out of git, as it keeps the images, the installer and the kubeconfig:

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

The two files now hold real secrets in plain text. The lines you added to `.gitignore` keep them
out of git, and so out of the Nix store, which every user of the workstation reads; chalkctl reads
them from the working tree. Keep a backup of them beside the key the secrets files are encrypted
to.

## Build the images and the installer

Build the two images where the cluster files expect them, and the installer beside them:

```sh
git add .
nix build .#router-metal -o images/router-metal
nix build .#node-metal -o images/node-metal
nix build .#installer -o images/installer
```

The first build takes a while. The router's image carries chalkos-router and no Kubernetes; the
nodes' image carries the k8s flavor and its BGP speaker, FRR. `images/installer/` holds the
installer's builds, among them `chalkos-installer.iso` and the raw image `chalkos-installer.raw`,
which `vm.sh` plugs into a VM as a USB stick. The installer holds no config of a node: it takes
addresses on every Ethernet port, by DHCP and from router advertisements, and keeps the kernel's
names for the ports.

The nodes' image declares the cluster's Kubernetes CAs and keys, which the secrets file lacks until
[`chalkctl secrets sync`](https://chalkos.dev/reference/cli/chalkctl_secrets_sync/) generates them
from the built images. `chalkctl install` refuses an image whose materials the file lacks:

```sh
chalkctl secrets sync -c edge
chalkctl secrets sync -c lab
git add edge.age lab.age
```

With Secure Boot, create your keys in `keys/` and sign copies of the three builds with the db key:

```sh
chalkctl secureboot new keys --name homelab
chalkbuild sign --key keys/db.key --cert keys/db.crt images/router-metal images/router-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt images/node-metal images/node-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt images/installer images/installer-signed
```

Then point the images of `chalkos.yaml` at the signed copies,
`images/router-metal-signed` and `images/node-metal-signed`. Keep a backup of `keys/` offline:
whoever holds its keys decides what the machines boot.
[Sign images for Secure Boot](https://chalkos.dev/build/sign-images/) covers the keys.

!!! note "On real hardware"

    Write the installer's ISO, `images/installer/chalkos-installer.iso` or its signed copy, to the
    USB stick, as
    [Write the installer to a USB stick](cluster-on-machines.md#write-the-installer-to-a-usb-stick)
    describes.

## Create the VMs

Create the lab's networks and VMs:

```sh
./vm.sh create --nodes 3
```

`vm.sh` uses system libvirt, `qemu:///system`, and checks first that it has OVMF and swtpm. It
defines the two networks, starts them and marks them to start with libvirt. It defines the router
and the nodes, switched off, each with UEFI firmware, a TPM 2.0, an empty disk and virtio network
ports. The MACs and the disk serials are those the example's files select:

| VM | Memory, vCPUs, disk | Ports | Disk serial |
| --- | --- | --- | --- |
| router | 2 GiB, 2, 32 GiB | `wan` `02:00:00:00:01:01` on the WAN network, `fabric` `02:00:00:00:01:02` on the fabric | `chalkos-router` |
| node1 | 4 GiB, 4, 64 GiB | `fabric-a` `02:00:00:00:11:01` and `fabric-b` `02:00:00:00:11:02`, both on the fabric | `chalkos-node1` |
| node2, node3 | as node1 | as node1, with `12` and `13` in place of `11` | `chalkos-node2`, `chalkos-node3` |

`--nodes 1` or `--nodes 2` creates fewer nodes; run `create` again with a larger number to add the
others later, which leaves the existing VMs as they are. The cluster files list node1 to node3 all
the same. With fewer nodes, skip the steps for the missing ones. The test of the VIP in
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
installer. With Secure Boot, insert the signed copy with
`./vm.sh insert router images/installer-signed/chalkos-installer.raw` instead. Ctrl+] leaves the
console. chalkd prints its certificate's fingerprint, 64 hex characters, and the address the WAN
network's DHCP server gave the `wan` port:

```text
chalkd: maintenance mode, accepting any client; certificate fingerprint <fingerprint>
chalkd: addresses 192.168.246.2; certificate fingerprint <fingerprint>
```

The VM's screen, which `./vm.sh screen router` opens, shows the same in the header of the
installer's console.

The WAN network leases `192.168.246.2` to the router's MAC, the address `chalkos.yaml` names for
the router, so the commands below need no `--address`. The installer's certificate is
self-signed, and the commands below accept it with `--insecure`, which prints the fingerprint it
accepted:

```text
chalkctl: the node's certificate fingerprint is <fingerprint>
```

Compare it with the console's. A different fingerprint means another machine answered at the
address.

!!! info "Accept only your own chalkctl with a Bootstrap CA"

    An image can carry a Bootstrap CA, the `bootstrapCA` argument of `mkImages` in `flake.nix`.
    A machine in maintenance mode then accepts only clients with a certificate of that CA, and
    nobody else can install it.
    [Give the images a Bootstrap CA](https://chalkos.dev/operate/workstation/#give-the-images-a-bootstrap-ca)
    shows how. This guide keeps it simple and uses `--insecure`.

### Enrol the Secure Boot keys (optional)

Skip this step without Secure Boot. The VM's firmware is in Setup Mode, so it boots the signed
installer without checking it. Enrol your keys with
[`chalkctl secureboot enroll`](https://chalkos.dev/reference/cli/chalkctl_secureboot_enroll/):

```sh
chalkctl secureboot enroll --keys keys --address=192.168.246.2 --insecure --option-roms -c edge
```

`--option-roms` adds the digests of the option ROMs the firmware loaded to db, here those of the
virtio network ports. The router reboots into the installer with Secure Boot on, and chalkd makes a
new certificate, whose fingerprint chalkctl and the console print.

!!! note "On real hardware"

    Clear the machine's Secure Boot keys in its firmware setup, which puts it into Setup Mode,
    and boot the signed installer from the USB stick. Then run the same command, with the
    installer's address.
    [Allow the cards' option ROMs](https://chalkos.dev/operate/secure-boot/#allow-the-cards-option-roms)
    describes the choices for the option ROMs.

### Install

`router/router.yaml` names the ports by their permanent MAC addresses in two `Link` documents,
which rename them to `wan` and `fabric` at the installed router's first boot, and selects the
system disk by its serial:

```yaml title="router/router.yaml"
apiVersion: networkd.chalkos.dev/v1alpha1
kind: Link
metadata: {name: 10-wan}
spec:
  match: {permanentMACAddress: "02:00:00:00:01:01"}
  link: {name: wan}
---
apiVersion: networkd.chalkos.dev/v1alpha1
kind: Link
metadata: {name: 10-fabric}
spec:
  match: {permanentMACAddress: "02:00:00:00:01:02"}
  link: {name: fabric}
---
apiVersion: storage.chalkos.dev/v1alpha1
kind: SystemDisk
metadata: {name: system}
spec:
  disk: {serial: chalkos-router}
```

Every other document names the ports `wan` and `fabric`.
[`chalkctl disks`](https://chalkos.dev/reference/cli/chalkctl_disks/) lists the machine's disks,
each with its serial, and shows the VM's disk as `chalkos-router`:

```sh
chalkctl disks router -c edge --config ~/.config/chalkos/edge.json --insecure
```

Check the files against the images, and install the router:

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
starts: its boot manager lists the stick, which comes after the installed disk in the boot order.

!!! note "On real hardware"

    Cable one of the router's ports to the home network and the other to the switch, and boot the
    router from the USB stick. The console shows the address the home router's DHCP server gave
    the installer; pass it to each command with `--address=<address>` until the install. The
    `addresses` diagnostic lists the ports: the one with that address is `wan`, the other one
    `fabric`. Put their MAC addresses into the two `Link` documents, and the serial of the system
    disk, which `chalkctl disks` shows, into the `SystemDisk`:

    ```sh
    chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json \
      --address=<address> --insecure addresses \
      | jq -r "$ports"
    ```

    On a plain port, without a bond or a VLAN, the current MAC address the diagnostic shows is
    the permanent one. Reserve an IPv4 address for the `wan` port's MAC on the home router; the
    installed router takes it.

### Check the router

`chalkctl status` reaches the router at its address in the cluster files, with the edge's client
file:

```sh
chalkctl status router -c edge --config ~/.config/chalkos/edge.json
```

Its router section lists the NAT64 `nat64` with its sessions and bindings. No node runs BGP yet,
so it shows no `bgp` block. The `addresses` diagnostic shows the renamed ports, `wan` with its
lease and `fabric` with its two addresses, `fdc8:a1b2:c3d4:1::1` and `::2`, and `wg0` with
`fdc8:a1b2:c3d4:f0::1`:

```sh
chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json addresses \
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

`AllowedIPs` sends the whole /48 through the tunnel, and nothing else: the workstation reaches the
internet as before. Keep `PersistentKeepalive`: every config delivery to the router sets its
WireGuard peers anew, and the router reaches the workstation again only once the workstation sends
a packet. Bring the tunnel up and ping the router's fabric address:

```sh
sudo wg-quick up homelab
ping -c 3 fdc8:a1b2:c3d4:1::1
```

The diagnostic `wireguard` shows the router's side of the tunnel, with the workstation's peer and
its latest handshake. It prints the private key as `(hidden)`:

```sh
chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json \
  wireguard interface=wg0
```

!!! note "On real hardware"

    The router's address is the reservation on your home router. Put it in place of
    `192.168.246.2` in `chalkos.yaml` and the `Endpoint` above.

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
two addresses of the fabric's prefix, one made from the port's MAC address and one at random, and
chalkd then prints all four:

```text
chalkd: maintenance mode, accepting any client; certificate fingerprint <fingerprint>
chalkd: addresses none yet; certificate fingerprint <fingerprint>
chalkd: addresses fdc8:a1b2:c3d4:1:0:ff:fe00:1101 fdc8:a1b2:c3d4:1:0:ff:fe00:1102 <random> <random>; certificate fingerprint <fingerprint>
```

The ones made from the MAC addresses end in `1101` and `1102`; the commands below use them. A
port without an address of the fabric has no link, or the router sends no advertisements:
[Troubleshooting](#troubleshooting) covers both. The workstation reaches the installer over the
tunnel. `chalkos.yaml` names node1's own address, which the node takes only once installed, so pass
the installer's with `--address`. With Secure Boot, enrol your keys at that address as for the
router.

### Check the node's file

`bgp/fabric.yaml`, which every node gets, configures the ports `fabric-a` and `fabric-b`: a
`Network` document for each, which takes the default gateway and the resolver from the router's
advertisements, and a `BGPPeer` for each, a session to one of the router's two addresses on that
port. `nodes/node1.yaml` holds everything that differs between the nodes:

```yaml title="nodes/node1.yaml"
--8<-- "examples/homelab/nodes/node1.yaml"
```

The two `Link` documents give the ports the names `bgp/fabric.yaml` uses, by the MAC addresses of
node1's VM, and the `SystemDisk` selects the disk by its serial. `node0` is a dummy interface that
holds the node's address, `fdc8:a1b2:c3d4:ff::11`, which no cable can take away. The `Node`
document makes the node a control plane, gives Kubernetes that address as the node's address, and
names `node0` as the interface the node adds the API's VIP to while it holds it. The `BGPSpeaker`
gives FRR the node's AS number and router ID and announces the addresses of `node0`. node2 and
node3 differ in their MACs, disk serial, address, `::12` and `::13`, and router ID, `0.0.0.12` and
`0.0.0.13`. Each node needs an address and a router ID of its own, and the address in its `Network`
and `Node` documents is the one `chalkos.yaml` names for it.
[Announce addresses with BGP](../k8s/bgp.md) explains the speaker and the peers.

!!! note "On real hardware"

    Cable both of the node's ports to the switch and boot it from the USB stick. Put the ports'
    MAC addresses, which the `addresses` diagnostic shows, into the node's `Link` documents, and
    its disk's serial from `chalkctl disks` into its `SystemDisk`. Which port is `fabric-a` does
    not matter. A node without a screen shows no address and fingerprint: the router's neighbour
    table lists the installer's ports, each with the fabric address it takes from its link-local
    one. Boot one node at a time, so the new lines are its own:

    ```sh
    chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json neighbours \
      | jq -r '.[] | select(.dev == "fabric" and (.dst | startswith("fe80::")))
          | [.lladdr, (.dst | ltrimstr("fe80::") | split(":") | [range(4 - length) | "0"] + .
            | "fdc8:a1b2:c3d4:1:" + join(":"))] | @tsv'
    ```

### Install

Validate the files and install the node at the installer's address:

```sh
chalkctl validate -c lab
chalkctl install node1 -c lab --address=fdc8:a1b2:c3d4:1:0:ff:fe00:1101 --insecure
```

chalkctl prints the fingerprint and the lines that the router's install printed; compare the
fingerprint with the console's. The node reboots into its image,
brings up `node0` and starts FRR, whose sessions announce the node's address to the router. Unplug
the stick once the console shows `chalkd: normal mode`:

```sh
./vm.sh eject node1
```

chalkctl reaches the node at its own address from now on. The install gives the node its config,
but no Kubernetes materials: the node gets them when the cluster comes up. Until then its status
reads `kubernetes: control plane, no materials`:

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

chalkctl gives the first control plane by name, node1, its materials and bootstraps the cluster
there: node1 starts etcd and the control plane, wins the election for the VIP, adds
`fdc8:a1b2:c3d4:ff::10` to `node0`, and FRR announces it. node2 and node3 then get their materials
one at a time and join etcd. Pulling the components' images through the NAT64 takes most of the
time. [Bring up a cluster and get a kubeconfig](../k8s/bootstrap.md) explains each step.

Write an admin kubeconfig with the operation `chalkctl k8s kubeconfig`, and list the nodes through
the VIP:

```sh
chalkctl k8s kubeconfig -c lab
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
```

The kubeconfig's certificate is valid for 8 hours unless `--validity` says otherwise. The three
nodes show `Ready`; a node may show `NotReady` for the first minute, until flannel runs on it.
`kubectl get nodes -o wide` shows each node's address, its /128 on `node0`, as `INTERNAL-IP`. The
three nodes are control planes and run workloads too.

The nodes reach the IPv4 internet through the router. The diagnostic `dns-query` asks the node's
resolver, the router's, for the name `ipv4only.arpa`, which has IPv4 addresses alone; DNS64 answers
with addresses in the NAT64's prefix. `tcp-connect` then opens a connection to `64:ff9b::101:101`,
the IPv4 address `1.1.1.1` in the NAT64's prefix:

```sh
chalkctl node diag node1 -c lab dns-query name=ipv4only.arpa type=AAAA
chalkctl node diag node1 -c lab tcp-connect address=64:ff9b::101:101 port=443
```

Pods resolve names through CoreDNS, which asks the same resolver, so they reach IPv4-only hosts by
their names too.

## Check BGP and failover

### The sessions

Each node runs a session on each port, to the router's address that the port's `BGPPeer` names.
The node's `bgp:` block in `chalkctl status` lists them by the peers' names, `router-fabric-a` and
`router-fabric-b`, with each session's state, uptime, the prefixes received and sent, and BFD.
The diagnostics `bgp-summary` and `bfd-peers` show FRR's own view of the sessions and of the BFD
sessions that watch them:

```sh
chalkctl status node1 -c lab
chalkctl node diag node1 -c lab bgp-summary
chalkctl node diag node1 -c lab bfd-peers
```

The router accepts a session from every address of the fabric, and its `bgp:` block in
`chalkctl status router` lists them under its peer `nodes`, each with the address of a node's port
as the neighbour, such as `fdc8:a1b2:c3d4:1:0:ff:fe00:1101`. Each node sends the addresses of
`node0` on each session: its own address, and the VIP while it holds it. So the holder's sessions
show two routes received and the others one. The router sends no routes. The operation
`chalkctl router routes` lists the kernel's routes from BGP, each with two next hops, one per port,
and the BGP paths behind them:

```sh
chalkctl router routes -c edge --config ~/.config/chalkos/edge.json --node router \
  --prefix fdc8:a1b2:c3d4:ff::/64 --protocol bgp
```

### Pull a cable

Start a ping of node1's address from the workstation in a second terminal, and pull the cable of
node1's port `fabric-a`:

```sh
ping fdc8:a1b2:c3d4:ff::11
./vm.sh link node1 a down
```

Within about a second, BFD ends the session on that port: node1's `bgp:` block shows the session
`router-fabric-a` in a state other than `Established`, the router's `bgp:` block loses the port's
session, and the route to node1 keeps one next hop. The ping goes on, losing a packet or two at
most. Plug the cable back in, and the session comes back within seconds:

```sh
./vm.sh link node1 a up
```

### Take the VIP's holder down

This test needs three nodes: a cluster of one or two control planes loses etcd's quorum while one
reboots. `chalkctl status` shows which control plane holds the VIP: its `kubernetes:` section
carries `vip: holder`, and the other two `vip: standby`. Reboot the holder, here node1:

```sh
chalkctl node reboot node1 -c lab
```

chalkctl checks that etcd keeps its quorum without node1, drains it, reboots it and uncordons it.
Another control plane wins the election once node1's lease runs out, adds the VIP to its `node0`,
and its FRR announces it. `kubectl get nodes` answers again once the router has the new route. For
a harder test, cut the holder's power with `./vm.sh poweroff node1` instead: its sessions end
within BFD's second, and the VIP moves when its lease runs out. Start it again with
`./vm.sh start node1`; the VIP stays with its new holder.

!!! note "On real hardware"

    Pull one of node1's cables from the switch in place of `./vm.sh link`, and cut a node's
    power in place of `./vm.sh poweroff`.

## Change things later

To change the cluster, change its files, validate them, and deliver them to the cluster's nodes:

```sh
chalkctl validate -c lab
chalkctl config apply -c lab
```

Deliver a change of the router's ports, `management` interfaces or firewall on trial, so that the
router rolls it back when chalkctl loses it:

```sh
chalkctl config apply router -c edge --try 5m
```

A delivery renames a router port at once when its `Link` document gives it a new name, so change
every document that names the port in the same delivery.

New images reach the lab as on any cluster: update the flake's lock, enter the shell again, build
the images again, sign copies of them when the lab uses Secure Boot, and roll them out with
[`chalkctl upgrade`](https://chalkos.dev/reference/cli/chalkctl_upgrade/), as
[Change things later](cluster-on-machines.md#change-things-later) in the cluster guide describes.
While the router reboots, traffic between the nodes' routed addresses, to the Kubernetes API and to
the internet stops, so upgrade the router in a step of its own:

```sh
nix flake update chalkos-k8s
nix develop
nix build .#router-metal -o images/router-metal
nix build .#node-metal -o images/node-metal
chalkctl upgrade -c lab --secrets=lab.age
chalkctl upgrade router -c edge --secrets=edge.age
```

The upgrades name the secrets file with `--secrets`, because `chalkctl upgrade` takes a client file
too and prefers `~/.config/chalkos/config`. That is the lab's operator client file, which upgrades
without delivering the nodes' config, and which the edge refuses.

The VMs keep running until you stop them. `./vm.sh shutdown <vm>` shuts one down, and
`./vm.sh start <vm>` starts it again; start the router first. `./vm.sh cleanup` deletes the whole
lab: the VMs with their disks, firmware variables and TPMs, and both networks. The files and the
secrets stay. To build the lab again, start at [Create the VMs](#create-the-vms).

## Run the lab without internet access (optional)

The example holds a variant that cuts the fabric off the internet. Two lines of `chalkos.yaml`,
each marked `AIR GAP`, switch to it:

```yaml title="chalkos.yaml"
  files:
    - router/router.yaml
    - router/secrets.yaml
    # AIR GAP: the NAT64 to the IPv4 internet; in when connected, commented out when air-gapped.
    - router/nat64.yaml
---
  files:
    # The cluster's files by name: a glob would take cluster/air-gapped.yaml in too.
    - cluster/cluster.yaml
    - cluster/endpoints.yaml
    - bgp/fabric.yaml
    - bgp/secrets.yaml
    # AIR GAP: the cluster registry and the router's time; commented out when connected, in when
    # air-gapped.
    # - cluster/air-gapped.yaml
```

Without `router/nat64.yaml`, the router drops its NAT64. `cluster/air-gapped.yaml` holds a
`ClusterRegistry`, which serves the container images from the control planes at their node
addresses on port 5000, and a `TimeSync` that makes the router's time server,
`fdc8:a1b2:c3d4:1::1`, the nodes' time server. The images and the installer stay the same: the
variant changes only the config. [Build an air-gapped cluster](air-gapped.md) explains the steps
on a cluster of its own.

The nodes then pull every container image from the cluster registry, so the registry must hold
each image before a node needs it. The workstation keeps its own internet access: it pulls the
images from their registries once, and pushes them through the tunnel to each control plane. You
can switch a running lab, or install the lab air-gapped from the start; both pull and push the
images the same way.

### Pull the container images

The cluster runs the eight images of the `images` block of the `Cluster` document in
`cluster/cluster.yaml`, each pinned by its digest:

```yaml title="cluster/cluster.yaml"
--8<-- "examples/homelab/cluster/cluster.yaml:images"
```

They are the API server, the controller-manager, the scheduler, kube-proxy, etcd, CoreDNS and the
pod sandbox from `registry.k8s.io`, and flannel from `ghcr.io`. The k8s flavor runs no other
container image: FRR and the cluster registry run from the nodes' image. Pull each image into a
directory of its own below `images/containers/`, which the example's `.gitignore` keeps out of git.
skopeo checks every image against a trust policy and stops without one; the example's
`policy.json` accepts any image, as the digests in `cluster/cluster.yaml` pin them already:

```sh
for ref in $(yq 'select(.kind == "Cluster") | .spec.images[]' cluster/cluster.yaml); do
  name="${ref%%@*}"    # registry/repository:tag
  dir="images/containers/$name"
  rm -rf "$dir" && mkdir -p "$dir"
  skopeo copy --policy policy.json --all --preserve-digests "docker://${name%:*}@${ref#*@}" "dir:$dir"
done
```

`${ref%%@*}` is the reference without its digest, such as
`registry.k8s.io/kube-apiserver:v1.37.3`. skopeo's `dir:` transport keeps the manifest list as the
registry serves it, with every platform, so the digest stays the one `cluster/cluster.yaml` pins.
An OCI layout does not serve here, as
[Prepare on a connected machine](air-gapped.md#prepare-on-a-connected-machine) explains. Pull the
images of your workloads the same way.

### Push the images to the cluster registry

Each control plane serves the registry from its first boot with `cluster/air-gapped.yaml`, before
the cluster comes up. The registry accepts pushes only from a client certificate of the admin role;
your operator client file reads it but does not push. skopeo takes no IPv6 address in an image
reference, so first give the workstation the nodes' names. Each node's certificate names the node,
so skopeo verifies the registry at `node1:5000` as it would at the address:

```sh
sudo tee -a /etc/hosts <<'EOF'
fdc8:a1b2:c3d4:ff::11 node1
fdc8:a1b2:c3d4:ff::12 node2
fdc8:a1b2:c3d4:ff::13 node3
EOF
```

Issue an admin client file for eight hours and split it into the three files skopeo reads from a
directory, as [Push images with skopeo](../k8s/cluster-registry.md#push-images-with-skopeo)
explains. Then push every image to each control plane, below its host's name:

```sh
chalkctl client new -c lab --name push --role admin --ttl 8h --out admin.json
mkdir -p registry-certs
jq -r .certificate admin.json >registry-certs/client.cert
jq -r .key admin.json >registry-certs/client.key
jq -r .clusterCA admin.json >registry-certs/ca.crt
for ref in $(yq 'select(.kind == "Cluster") | .spec.images[]' cluster/cluster.yaml); do
  for node in node1 node2 node3; do
    skopeo copy --policy policy.json --all --preserve-digests --dest-cert-dir registry-certs \
      "dir:images/containers/${ref%%@*}" "docker://$node:5000/${ref%%@*}"
  done
done
```

The example's `.gitignore` keeps `admin.json` and `registry-certs/` out of git. Nothing copies
images between the control planes, so each image goes to each of them. Check that every control
plane holds every image:

```sh
chalkctl k8s registry-list -c lab
```

Every image shows once for each of node1, node2 and node3; push again to a node whose rows lack an
image. When you change an image in `cluster/cluster.yaml` later, pull and push the new one before
you deliver the file.

### Switch a running lab

Deliver the nodes' config first, while the NAT64 still runs: uncomment
`- cluster/air-gapped.yaml` in the `Cluster` `lab`, then check the files and deliver them:

```sh
chalkctl validate -c lab
chalkctl config apply -c lab
```

Each control plane starts the cluster registry on port 5000, and containerd on every node looks
there first for the images of `docker.io`, `ghcr.io` and `registry.k8s.io`. Until the registry holds
an image, containerd still pulls it from its host through the NAT64.
[Pull](#pull-the-container-images) and [push](#push-the-images-to-the-cluster-registry) the
images, then comment out `- router/nat64.yaml` in the `Cluster` `edge` and deliver the router's
config, which removes the NAT64:

```sh
chalkctl config apply router -c edge --try 5m
```

### Install the lab air-gapped

Switch both lines before you install the router, and install the router and the nodes as the guide
describes. The router's section of `chalkctl status router` then lists no NAT64. Stop before
[Bring the cluster up](#bring-the-cluster-up): each control plane serves the cluster registry from
its first boot, but the registry holds no images yet. [Pull](#pull-the-container-images) and
[push](#push-the-images-to-the-cluster-registry) the images, check them with
`chalkctl k8s registry-list -c lab`, then bring the cluster up:

```sh
chalkctl config apply -c lab
```

The control planes pull their images from the cluster registry. The checks of the NAT64 with
`dns-query` and `tcp-connect` in [Bring the cluster up](#bring-the-cluster-up) do not apply: the
resolver still answers, but no connection leaves the fabric.

### Check the air gap

The fabric reaches no internet from now on. The `time:` line of `chalkctl status node1 -c lab`
names `fdc8:a1b2:c3d4:1::1` as the server the clock follows. A pod whose image is not in the
registry fails to pull it. DNS queries still leave through the router's resolver, so the variant
is no strict air gap.

To connect the lab again, switch both lines back and deliver the config to the router and then to
the nodes:

```sh
chalkctl config apply router -c edge --try 5m
chalkctl config apply -c lab
```

The nodes stop the cluster registry and take their default time servers again; the registry's
images stay on the control planes' disks.

## Troubleshooting

### A VM does not boot the installer

The firmware boots the system disk first and the stick only when the disk boots nothing. To boot
the installer on a VM that has a system, press Esc while the firmware starts, which the VM's
console shows, and pick the stick in the boot manager. After `./vm.sh insert`,
`./vm.sh status <vm>` lists the stick among the VM's disks as `sdc`.

### The router is not at 192.168.246.2

The WAN network leases `192.168.246.2` to the MAC `02:00:00:00:01:01` alone. `./vm.sh status`
shows the router's lease. When the router has none, check with the `addresses` diagnostic, at the
address its console shows, that the `wan` port has that MAC. A port that keeps its kernel name
means the MAC of its `Link` document is not the port's. On real hardware the home router's
reservation has to match the `wan` port's MAC; the router sends that MAC as its DHCP client
identifier.

### A node's port gets no address of the fabric

The router's advertisements give the ports their addresses. Check that the router's `fabric` port
holds `fdc8:a1b2:c3d4:1::1` with the `addresses` diagnostic, as in
[Check the router](#check-the-router). When `fabric` is missing and a port of the kernel's name
shows instead, the MAC address of the router's `Link` document is not the port's: correct it, and
deliver it with `chalkctl config apply router -c edge --try 5m`, which
renames the port at once. A node port that shows `DOWN` has no link: `./vm.sh link <node> a up`
or `b up` plugs its cable back in. An installed node configures only the ports named `fabric-a`
and `fabric-b`: a port that keeps its kernel name takes no address, because the MAC of the node's
`Link` document is not its own.

### A BGP session does not come up

The router's `bgp:` block shows no line for a port that never connected. Without a session the
router has no route to the node's address, so chalkctl does not reach the node there. The node
still answers at its ports' addresses of the fabric, through its advertised default gateway. Each
is the fabric's prefix with the port's MAC, `fdc8:a1b2:c3d4:1:0:ff:fe00:1101` and `...:1102` for
node1; pass one with `--address`:

```sh
chalkctl node diag node1 -c lab \
  --address=fdc8:a1b2:c3d4:1:0:ff:fe00:1101 bgp-summary
```

Check, on the node:

- the ports' names: the `addresses` diagnostic shows `fabric-a` and `fabric-b`, the names that the
  `BGPPeer` documents of `bgp/fabric.yaml` list. FRR runs no session on a port of another name;
- the password: the kernel drops TCP segments whose MD5 signature does not match, so neither side
  logs a refused session. The router has no `bgp:` line for the node, and on the node
  `bgp-summary` shows the sessions in `Connect` or `Active` instead of a count of received
  prefixes. Compare the passwords of `router/secrets.yaml` and `bgp/secrets.yaml`, which must be
  the same.

The router's firewall accepts BGP and BFD from the fabric's prefix by itself, and each node opens
BFD's port to its `BGPPeer`s with `bfd`. [Fix a refused delivery](../k8s/bgp.md#fix-a-refused-delivery)
lists the node's refusals of a BGP config.

### A name does not resolve, or a connection to the internet fails

The diagnostics `dns-query` and `nat64-sessions` of the router show the resolver's answers and the
NAT64's connections, as
[Translate to IPv4 and resolve names](https://router.chalkos.dev/configure/nat64-and-dns/#deliver-and-check)
describes:

```sh
chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json \
  dns-query name=ipv4only.arpa type=AAAA server=fdc8:a1b2:c3d4:1::1
chalkctl node diag router -c edge --config ~/.config/chalkos/edge.json \
  nat64-sessions instance=nat64
```

A NAT64 connection needs the router's `wan` address and default route from the WAN network's DHCP
server. In the air-gapped variant the router runs no NAT64, so the fabric reaches no internet.

### The tunnel has no handshake

The `wireguard` diagnostic shows no `latest handshake` for the workstation's peer. Check that the
`WireGuardPeer` holds the contents of `workstation.pub`, that the workstation's config holds the
router's public key from `router.pub`, and that its `Endpoint` is the router's address on the WAN
network. After a delivery to the router, the tunnel works again once the workstation sends;
`PersistentKeepalive` makes it send within 25 seconds.

### The bring-up waits for a node

`chalkctl config apply` waits for each node to come up as the cluster's health expects. Read the
node's `kubernetes:` section in `chalkctl status`, and its agent's journal with
`chalkctl logs <node> --unit k8s-agent.service`. [Troubleshoot Kubernetes](../k8s/troubleshooting.md)
lists the common causes.

## What next

- [Status, logs and the console](https://chalkos.dev/operate/status-and-logs/) reads the rest of
  `chalkctl status`.
- [chalkos-router](https://router.chalkos.dev/) covers the router's firewall, BGP, NAT64, time
  server and WireGuard.
- [Run a highly available control plane](../k8s/ha-control-plane.md) explains the VIP's election,
  and how to replace a control plane.
- [Announce addresses with BGP](../k8s/bgp.md) covers the nodes' BGP speaker: its peers, the
  default route, its diagnostics and the deliveries it refuses.
- [Run an air-gapped cluster with the cluster registry](../k8s/cluster-registry.md) covers the
  registry's endpoints, its disk and the `chalkctl k8s registry-*` operations.
- [Write a BGP extension](bgp-extension.md) writes a BGP speaker of your own for the lab's nodes.
