---
title: "Build a cluster on real machines"
description: "Install three machines from the cluster-metal template as a chalkos-k8s cluster of three control planes behind a VIP"
---

# Build a cluster on real machines

This tutorial builds a Kubernetes cluster of three control planes on three real machines, from
the `cluster-metal` template of chalkos-k8s. Each machine has one Ethernet port on your network and
a static IPv4 address. The Kubernetes API answers at a VIP, a fourth address that one control plane
holds at a time. You generate the cluster's secrets, take a published chalkos-k8s image or build
your own, find each machine's disk and port, install the three machines and bring the cluster up
with one `chalkctl config apply`. Plan an afternoon; the installs take most of it, and the first
build of your own image adds an hour or so.

## What you build

The three nodes sit on your network beside the workstation. The network's router gives the
installer an address by DHCP. Each installed node then takes the static address its file names:

```mermaid
flowchart TB
    gw["your network's router, 192.168.1.1"]
    ws["workstation"]
    cp1["cp1, 192.168.1.11"]
    cp2["cp2, 192.168.1.12"]
    cp3["cp3, 192.168.1.13"]
    vip["Kubernetes API's VIP, 192.168.1.10"]
    gw --- ws
    gw --- cp1
    gw --- cp2
    gw --- cp3
    vip -.->|held by one control plane| cp1
```

| Use | Address in the template |
| --- | --- |
| The network and its router, the nodes' gateway and DNS server | `192.168.1.0/24` and `192.168.1.1` |
| cp1, cp2 and cp3 | `192.168.1.11`, `192.168.1.12` and `192.168.1.13` |
| The Kubernetes API's VIP | `192.168.1.10` |

You replace these with free addresses of your own network in
[Choose the addresses](#choose-the-addresses). The three nodes are control planes, and they run
workloads too. etcd keeps its quorum while one of them is down, so the Kubernetes API stays up
during an upgrade.

## Before you begin

You need:

- three amd64 machines with UEFI firmware, a TPM 2.0 and an Ethernet port each, and a disk each
  that holds the system region and room for etcd and the containers' images; chalkos's
  [requirements](https://chalkos.dev/get-started/requirements/) list the rest;
- a network with a DHCP server, and four IPv4 addresses on it that the DHCP server does not hand
  out;
- a USB stick of at least 1 GiB;
- a workstation on that network, an x86-64 Linux machine with
  [Nix](https://nixos.org/download/) and flakes enabled, and git;
- an age key or an SSH key of type ed25519 or RSA to encrypt the cluster's secrets to.

### The published image or your own

The steps that differ between the two paths show a tab for each. Pick one before you start:

- The published image is the chalkos-k8s image for physical machines of the newest Kubernetes
  minor, `ghcr.io/chalkos-dev/chalkos-k8s/k8s-1-37-metal`, with the installer of chalkos's
  release. You build nothing, and each machine pulls the image from the registry while it
  installs, so it needs a route and DNS to `ghcr.io`. The image and the installer carry no
  Bootstrap CA and no Secure Boot signature, so until a machine is installed, it accepts any client.
- Your own image is the template's `node-metal`, which you build with Nix, with your own
  installer. Both carry the cluster CA as their Bootstrap CA, and you can sign both for Secure
  Boot. Build your own when the cluster needs Secure Boot, an extension, a package or an option
  of its own.

[The Bootstrap CA in the images](https://chalkos.dev/get-started/decisions/#the-bootstrap-ca-in-the-images)
explains the choice.

### Secure Boot is optional

The tutorial installs the machines without Secure Boot, with the unsigned image and installer.
Turn Secure Boot off in each machine's firmware setup. With your own image, the steps marked
optional add Secure Boot with keys of your own:
[Sign the image and the installer](#sign-the-image-and-the-installer-optional)
and [Enrol the Secure Boot keys](#enrol-the-secure-boot-keys-optional). A machine whose firmware is
in Setup Mode gets the keys from chalkctl. For any other machine, enrol the db certificate in its
firmware as
[Enrol the certificate without Setup Mode](https://chalkos.dev/operate/secure-boot/#enrol-the-certificate-without-setup-mode)
describes before you install it. The published image always runs without Secure Boot.

Without Secure Boot, the TPM still unlocks the disks at every boot. It seals their keys to PCR 7,
which then measures Secure Boot as off, so a machine that boots another system from a USB stick
unlocks them too. The encryption then protects a disk taken out of its machine, and no longer the
machine itself.

Decide before you install a machine. Turning Secure Boot on later changes PCR 7: the machine then
asks for its recovery key at every boot until you install it again.
[Secure Boot or not](https://chalkos.dev/get-started/decisions/#secure-boot-or-not) lists this
choice with the others the template makes for you.

## Prepare the files

Create a directory for the cluster and initialise it from the template:

```sh
mkdir cluster && cd cluster
nix flake init -t github:chalkos-dev/chalkos-k8s#cluster-metal
```

Nix reads a flake from the files git tracks, so put them under git:

```sh
git init && git add .
```

Run every later command in `cluster`. The files explain themselves in comments:

| File | Holds |
| --- | --- |
| `flake.nix` | Your own image `node-metal` with the k8s flavor, `chalkos-k8s.nixosModules.k8s`, the installer, and the development shell. |
| `chalkos.yaml` | The cluster files: the cluster `cluster` of the flavor `k8s` with its image and secrets file, its three nodes, the address chalkctl reaches each at and their files. |
| `cluster/cluster.yaml` | The `Cluster` all three nodes share, with its VIP and its pinned images, and the `Flannel` document that names the network flannel takes its VXLAN from. |
| `cluster/endpoints.yaml` | The `Endpoint` of the API server: the VIP's address and the API server's port. |
| `nodes/cp1.yaml` to `nodes/cp3.yaml` | Each node's `Node`, disk, MAC address and static address. |

### Get the tools

The flake's development shell holds chalkctl and chalkbuild of the chalkos revision that
`flake.lock` pins, with kubectl and jq. Enter it; the first run writes `flake.lock`:

```sh
nix develop
```

Run every later command of this tutorial in that shell, so that chalkctl and the image come from
the same chalkos revision.

The diagnostic `addresses`, which shows a machine's ports, prints JSON, as `ip -json address show`
does. Keep a jq filter in the shell that turns it into a line per port, with the port's name, MAC
address, state and addresses beyond the link:

```sh
ports='.[] | [.ifname, .address, .operstate,
  ([.addr_info[] | select(.scope == "global") | .local] | join(" "))] | @tsv'
```

### Generate the cluster's secrets

The secrets file holds the cluster's CAs and keys. Generate it with
[`chalkctl gen secrets`](https://chalkos.dev/reference/cli/chalkctl_gen_secrets/), encrypted to
your key and to a backup key that you keep offline:

```sh
chalkctl gen secrets --cluster cluster \
  --recipient "$(cat ~/.ssh/id_ed25519.pub)" --recipient <backup-key>
```

`<backup-key>` is your offline backup key's age public key, `age1...`. The command writes
`cluster.age`, which the Cluster of `chalkos.yaml` names, and `cluster.pub.json`, the public half.
It generates the cluster CA, the cluster's node issuer and the secret that recovery keys derive
from, and the Kubernetes CAs and keys once it can read the image that declares them. The template
names your own image, which is not built yet, so
[Get the image and the installer](#get-the-image-and-the-installer) generates them with
`chalkctl secrets sync` once you select the published image or build your own.

=== "Published image"

    The published image and chalkos's installer carry no Bootstrap CA, so a machine that waits in
    the installer accepts any client. Each node gets the cluster CA at its install, and accepts only
    the cluster's clients from then on.

=== "Your own image"

    `flake.nix` names `bootstrap-ca.pem` in the `bootstrapCA` of `mkImages` already. Extract the
    cluster CA from the public half into it:

    ```sh
    jq -r '.ca[0]' cluster.pub.json > bootstrap-ca.pem
    ```

    The image and the installer therefore carry the cluster CA as their Bootstrap CA, and a machine
    that waits in the installer accepts only a chalkctl that holds this cluster's secrets file or
    one of its client files. A rotation of the cluster CA then needs both built again; a Bootstrap
    CA of the images' own, from `chalkbuild bootstrap-ca new`, survives it.

### Issue your client file

The secrets file holds the cluster CA's key, so keep it for the commands that need it. Issue
yourself a client file with the operator role for the others, such as `chalkctl status` and
`chalkctl node diag`:

```sh
chalkctl client new --name=alice --role=operator --secrets=cluster.age
```

chalkctl writes the client file to `~/.config/chalkos/config` and names the date its certificate
expires. A command that takes a client file reads it from there when you pass no `--secrets`. The
commands that install a node, deliver its config, bring the cluster up, write a kubeconfig or
upgrade take `--secrets=cluster.age`.

### Choose the addresses

The template's addresses fit a network of `192.168.1.0/24` whose router is `192.168.1.1`. Pick
four free addresses of your network outside its DHCP server's range: one for each node and one for
the VIP. When your network has another prefix, such as `192.168.10.0/24`, replace the template's
throughout:

```sh
grep -rlF 192.168.1. --exclude-dir=.git . | xargs sed -i 's/192\.168\.1\./192.168.10./g'
```

Check the result in three places, and change what differs on your network:

- `chalkos.yaml` names the address chalkctl reaches each node at.
- `cluster/endpoints.yaml` gives the VIP's address in `addresses`, and `cluster/cluster.yaml`
  names the nodes' network in the `Flannel` document's `vxlanSourceSubnets`.
- Each node's `Network` document in `nodes/` gives its static address, the prefix length, the
  gateway and the DNS server. The address must be the one `chalkos.yaml` names for the node.

### Commit the files

Commit the files, `flake.lock`, `cluster.age`, `cluster.pub.json` and, with your own image,
`bootstrap-ca.pem` included, so the cluster keeps the same revisions and secrets:

```sh
git add . && git commit -m "A chalkos-k8s cluster"
```

The template's `.gitignore` keeps the builds, the Secure Boot keys and the kubeconfig out of git.

## Get the image and the installer

=== "Published image"

    Copy the reference of `k8s-1-37-metal` with its digest from the notes of a chalkos-k8s
    release, and name it as the source of `node-metal` in the `Cluster` document of `chalkos.yaml`.
    The digest pins the image, so the cluster files keep naming the same image even when a tag
    moves:

    ```yaml title="chalkos.yaml"
    apiVersion: fleet.chalkos.dev/v1alpha1
    kind: Cluster
    metadata: {name: cluster}
    spec:
      flavor: k8s
      images:
        node-metal: {source: {oci: "ghcr.io/chalkos-dev/chalkos-k8s/k8s-1-37-metal:<tag>@sha256:<digest>"}}
      secrets: {file: {path: cluster.age}}
      files: [cluster/*.yaml]
    ```

    `<tag>` is the release's tag, and `<digest>` the image's digest from the release notes. The
    release notes' `cosign verify` command checks the image's signature.

    The secrets file holds no Kubernetes CAs yet: `gen secrets` ran while `chalkos.yaml` named
    your own image, which was not built. Generate the CAs and keys the published image declares.
    [`chalkctl secrets sync`](https://chalkos.dev/reference/cli/chalkctl_secrets_sync/) reads the
    declarations from the image's contract in the registry:

    ```sh
    chalkctl secrets sync
    ```

    It prints a line for each material it generates, `ca`, `encryptionKey`, `etcdCA`,
    `frontProxyCA`, `kubeletServingCA` and `serviceAccountKey`, and the store version it writes.
    Commit both changes:

    ```sh
    git commit -am "Run the published image"
    ```

    chalkos-k8s publishes no installer. Download chalkos's installer, `chalkos-installer.iso`,
    from the chalkos release that the chalkos-k8s release builds on, and check it against the
    release's `SHA256SUMS` and signature, as
    [Download chalkctl and the installer](https://chalkos.dev/get-started/releases/#download-chalkctl-and-the-installer)
    shows. The installer carries no config of any node.

=== "Your own image"

    Build the image where the cluster files expect it, and the installer:

    ```sh
    nix build .#node-metal -o images/node-metal
    nix build .#installer -o installer
    ```

    `installer/` holds `chalkos-installer.iso` among the installer's builds. The first build
    takes a while. The image carries the k8s flavor; the installer carries no config of any node.

    The secrets file holds no Kubernetes CAs yet: `gen secrets` ran before the image was built,
    and the image declares them. Generate them now:

    ```sh
    chalkctl secrets sync
    ```

    It prints a line for each material it generates, `ca`, `encryptionKey`, `etcdCA`,
    `frontProxyCA`, `kubeletServingCA` and `serviceAccountKey`, and the store version it writes.
    Commit the secrets file, which now holds them:

    ```sh
    git add cluster.age && git commit -m "Generate the Kubernetes secrets"
    ```

### Sign the image and the installer (optional)

Skip this step with the published image, or without Secure Boot. With your own image and Secure
Boot, create your Secure Boot keys in `keys/`, and sign copies of both builds with the db key:

```sh
chalkctl secureboot new keys --name cluster
chalkbuild sign --key keys/db.key --cert keys/db.crt images/node-metal images/node-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt installer installer-signed
```

The template's `.gitignore` keeps the `.key` files out of git. Keep a backup of `keys/` offline:
whoever holds its keys decides what the machines boot. Point the cluster files' image at the
signed copy in `chalkos.yaml`:

```yaml title="chalkos.yaml"
apiVersion: fleet.chalkos.dev/v1alpha1
kind: Cluster
metadata: {name: cluster}
spec:
  flavor: k8s
  images:
    # chalkbuild sign writes the signed copy of the build here.
    node-metal: {source: {directory: images/node-metal-signed}}
  secrets: {file: {path: cluster.age}}
  files: [cluster/*.yaml]
---
apiVersion: fleet.chalkos.dev/v1alpha1
kind: MachinePool
metadata: {name: control-plane}
spec:
  clusterRef: {name: cluster}
  imageName: node-metal
  machines:
    cp1: {address: 192.168.1.11, files: [nodes/cp1.yaml]}
    cp2: {address: 192.168.1.12, files: [nodes/cp2.yaml]}
    cp3: {address: 192.168.1.13, files: [nodes/cp3.yaml]}
```

[Sign images for Secure Boot](https://chalkos.dev/build/sign-images/) covers the keys and the
signed copies.

### Write the installer to a USB stick

Write the installer's ISO to the USB stick:

=== "Published image"

    ```sh
    sudo dd if=chalkos-installer.iso of=/dev/<usb-disk> \
      bs=4M conv=fsync status=progress
    ```

=== "Your own image"

    ```sh
    sudo dd if=installer/chalkos-installer.iso of=/dev/<usb-disk> \
      bs=4M conv=fsync status=progress
    ```

    With Secure Boot, write the signed copy, `installer-signed/chalkos-installer.iso`, instead.

`<usb-disk>` is the stick's device, such as `sdb`; `lsblk` lists the candidates. The command
overwrites everything on the stick. The installer takes an address by DHCP on every Ethernet port
and keeps the kernel's names for the ports.

## Install the nodes

Install cp1, cp2 and cp3 one after another, with the same steps. The steps show cp1.

### Boot the installer

Cable the machine's port to the network and boot it from the USB stick through the firmware's
boot menu. Once chalkd runs, the screen shows the console. Its header keeps the SHA-256
fingerprint of chalkd's certificate on screen, 64 hex characters, and the addresses the DHCP
server gave the ports, as
[The header names the node and its health](https://chalkos.dev/operate/console/#the-header-names-the-node-and-its-health)
shows.

Note the address and the fingerprint. chalkctl reaches a node at its address in `chalkos.yaml`,
so put the installer's address there as cp1's for now, such as `192.168.1.57`, and the commands
below need no `--address`:

```yaml title="chalkos.yaml"
    cp1: {address: 192.168.1.57, files: [nodes/cp1.yaml]}
```

The commands check the machine's certificate with `--fingerprint`. When reading the console is
impractical, pass `--insecure` in place of `--fingerprint`. chalkctl then accepts any certificate
and prints the fingerprint it saw, as
`chalkctl: the node's certificate fingerprint is <fingerprint>`. Compare it with the console when
you can.

### Enrol the Secure Boot keys (optional)

Skip this step with the published image, without Secure Boot, or when the machine's firmware
holds your db certificate already. When its firmware is in Setup Mode, as after you clear its keys
in the firmware setup, it boots the installer without checking it. Enrol your keys with
[`chalkctl secureboot enroll`](https://chalkos.dev/reference/cli/chalkctl_secureboot_enroll/),
which names no node, so it takes the address with `--address`:

```sh
chalkctl secureboot enroll --keys keys --address=192.168.1.57 --fingerprint=<fingerprint> \
  --secrets=cluster.age
```

The machine reboots into the installer, now with Secure Boot on; pick the USB stick in the boot
menu if it boots something else. chalkd makes a new certificate at that boot, and chalkctl prints
its new fingerprint: use it from here on. When the machine's network card carries an option ROM,
the node refuses the keys and names it: add `--option-roms` to enrol its digest, as
[Allow the cards' option ROMs](https://chalkos.dev/operate/secure-boot/#allow-the-cards-option-roms)
describes.

### Find the disk and the port

List the machine's disks with [`chalkctl disks`](https://chalkos.dev/reference/cli/chalkctl_disks/):

```sh
chalkctl disks cp1 --fingerprint=<fingerprint>
```

It prints a line per disk with its device, size, type, model, serial number, WWN and use. The
installer's own stick shows the use `boot`. Pick the disk for the system, and find its path below
`/dev/disk/by-id`, which stays the same across boots. For an NVMe disk it is
`nvme-<model>_<serial>`, and for a SATA disk `ata-<model>_<serial>`, with each space of the model
as an underscore. When the path is in doubt, select the disk by its serial number instead, with
`disk: {serial: <serial>}` in place of `path`. The installer refuses a disk that holds data.

The diagnostic `addresses`, which
[`chalkctl node diag`](https://chalkos.dev/reference/cli/chalkctl_node_diag/) runs, lists the
ports, and the jq filter of [Get the tools](#get-the-tools) puts each on a line:

```sh
chalkctl node diag cp1 --fingerprint=<fingerprint> addresses \
  | jq -r "$ports"
```

The port that shows the installer's address is the one on your network. Note its MAC address, the
second column. A port that shows `DOWN` has no carrier: check its cable.

### Adapt the node's file

`nodes/cp1.yaml` holds everything that differs between the nodes:

```yaml title="nodes/cp1.yaml"
apiVersion: k8s.chalkos.dev/v1alpha1
kind: Node
metadata: {name: default}
spec:
  type: controlplane
---
apiVersion: storage.chalkos.dev/v1alpha1
kind: SystemDisk
metadata: {name: system}
spec:
  disk: {path: /dev/disk/by-id/nvme-EXAMPLE_SSD_cp1}
---
apiVersion: networkd.chalkos.dev/v1alpha1
kind: Network
metadata: {name: 10-lan}
spec:
  match: {macAddress: "02:00:00:00:00:11"}
  network: {address: [192.168.1.11/24], gateway: 192.168.1.1, dns: [192.168.1.1]}
```

Put your disk's path into the `SystemDisk`, and the port's MAC address into the `match` of the
`Network` document. The `Network` gives that port the node's static address, so the port keeps it
whatever name the kernel gives it. The `Node` document makes the node a control plane. It names no
`vip.interface`, so the node adds the VIP to the port that holds its address while it is the VIP's
holder.

Check the files against the image with
[`chalkctl validate`](https://chalkos.dev/reference/cli/chalkctl_validate/):

```sh
chalkctl validate
```

It prints a line per node, and names the document and field of each mistake.

### Install

Install the node with [`chalkctl install`](https://chalkos.dev/reference/cli/chalkctl_install/),
at the installer's address, which `chalkos.yaml` names for now:

```sh
chalkctl install cp1 --secrets=cluster.age --fingerprint=<fingerprint>
```

chalkctl prints the disk and the image it installs, with the image directory it sends or, for the
published image, the reference the installer pulls the image from. The installer then needs its
route and DNS to `ghcr.io`. Then chalkctl prints that the node is installed and reboots, and how
to read its recovery key. When the installer refuses the disk because it holds data, check in
`chalkctl disks` that the disk is the one you mean, and install again with `--wipe-disk`. The
installer then clears the disk, and nothing on it can be recovered.

The node reboots into its image and takes its static address. Remove the USB stick once the
console's header shows `normal`, and put the node's own address back into `chalkos.yaml`, where
chalkctl reaches it from now on:

```yaml title="chalkos.yaml"
    cp1: {address: 192.168.1.11, files: [nodes/cp1.yaml]}
```

The install gives the node its config and certificates, but no Kubernetes materials: the node gets
them when the cluster comes up. Until then, the `kubernetes:` line of
[`chalkctl status`](https://chalkos.dev/reference/cli/chalkctl_status/) reads
`kubernetes: control plane, no materials`:

```sh
chalkctl status cp1
```

Repeat the steps for cp2 and cp3, each with its own file and the address its installer shows.

## Bring the cluster up

Once the three nodes are installed, deliver the cluster's config with
[`chalkctl config apply`](https://chalkos.dev/reference/cli/chalkctl_config_apply/). The secrets
file does not record the cluster as initialized yet, so the delivery brings it up:

```sh
chalkctl config apply --cluster cluster --secrets=cluster.age
```

chalkctl gives the first control plane by name, cp1, its materials and bootstraps the cluster
there: cp1 starts etcd and the control plane, and wins the election for the VIP. chalkctl records
the etcd cluster's ID in the secrets file. Then cp2 and cp3 get their materials one at a time, and
each joins etcd once the one before became a voter with its Node `Ready`. Pulling the components'
images takes most of the time. [Bootstrap and get a kubeconfig](../k8s/bootstrap.md) explains each
step.

Write an admin kubeconfig with the operation `chalkctl k8s kubeconfig`:

```sh
chalkctl k8s kubeconfig --cluster cluster --secrets=cluster.age
```

It issues a client certificate from the cluster's Kubernetes CA, valid for 8 hours unless
`--validity` says otherwise, and writes `kubeconfig` with mode 0600.

## Check that it worked

List the nodes through the VIP:

```sh
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
```

The three nodes show `Ready`. A node may show `NotReady` for the first minute, until flannel runs
on it. `kubectl get nodes -o wide` shows each node's static address as `INTERNAL-IP`.

`chalkctl status` shows which control plane holds the VIP. Its `kubernetes:` section reads
`kubernetes: control plane, bootstrapped` on every node, with `vip: holder` on the holder and
`vip: standby` on the other two:

```sh
chalkctl status cp1
```

To see the VIP move, reboot its holder with `chalkctl node reboot cp1`. chalkctl checks that etcd
keeps its quorum without cp1, hands etcd's leadership away from cp1 when it leads, drains it,
reboots it and uncordons it. Another control plane wins the election and adds the VIP to its port
once the old holder's lease of 10 seconds runs out. `kubectl get nodes` then answers again.

## Change things later

To change the cluster, change its files, validate them, and deliver them to the cluster's nodes:

```sh
chalkctl validate
chalkctl config apply --cluster cluster --secrets=cluster.age
```

A new chalkos-k8s release takes a new image. When the change names another API server, the
control planes get it first, one at a time, each on trial, as
[Upgrade Kubernetes](../k8s/upgrade-kubernetes.md) describes. chalkctl upgrades the control planes
one at a time, so the Kubernetes API stays up:

=== "Published image"

    Name the new release's image by its digest in `chalkos.yaml`, as in
    [Get the image and the installer](#get-the-image-and-the-installer), and roll it out with
    [`chalkctl upgrade`](https://chalkos.dev/reference/cli/chalkctl_upgrade/). Each node pulls the
    image from the registry:

    ```sh
    chalkctl validate
    chalkctl upgrade --secrets=cluster.age
    ```

=== "Your own image"

    Update the flake's lock to the new chalkos-k8s release, enter the shell again so that chalkctl
    matches the image, build the image again, sign it again with Secure Boot, and roll it out with
    `chalkctl upgrade`. A change to `flake.nix` takes the same steps:

    ```sh
    nix flake update chalkos-k8s
    nix develop
    nix build .#node-metal -o images/node-metal
    chalkctl upgrade --secrets=cluster.age
    ```

To move from the published image to your own, build it as the tab "Your own image" of
[Get the image and the installer](#get-the-image-and-the-installer) shows, with the
`bootstrap-ca.pem` of [Generate the cluster's secrets](#generate-the-clusters-secrets), point
`node-metal` in `chalkos.yaml` at the build, and upgrade. The nodes keep their config and their
cluster CA.

## Troubleshooting

### The installer shows no address

The port has no cable or no carrier, or the network's DHCP server gives the port no address.
Check the cable and the switch port, and that the DHCP server serves the machine's network.

### chalkctl does not reach the installed node

The node took another address than the one `chalkos.yaml` names. Check the address in the
console's header. When the MAC address of the node's `Network` document is not the port's, the
image runs DHCP on the port instead, and the header shows the address DHCP gave it. Correct the
MAC address in the node's file, and deliver the file to that address:

```sh
chalkctl config apply cp1 --secrets=cluster.age --address=<address>
```

Keep the address in `chalkos.yaml` and in the node's `Network` the same, because chalkctl never
reads it from the node's config.

### The Kubernetes API does not answer at the VIP

The VIP's holder announces it with gratuitous ARP on its port. Check that no other machine of the
network uses the VIP's address, and that the address lies outside the DHCP server's range. The
`vip:` line of `chalkctl status` on each node shows which one holds it.

### The bring-up waits for a node

`chalkctl config apply` waits for each node to come up as the cluster's health expects. Read the
node's `kubernetes:` section in `chalkctl status`, and its agent's journal with
`chalkctl logs <node> --unit k8s-agent.service`. [Troubleshoot Kubernetes](../k8s/troubleshooting.md)
lists the common causes.

## What next

- [Status, logs and the console](https://chalkos.dev/operate/status-and-logs/) reads the rest of
  `chalkctl status`.
- [Run a highly available control plane](../k8s/ha-control-plane.md) explains the VIP's election,
  and how to replace a control plane.
- [Upgrade nodes](https://chalkos.dev/operate/upgrade/) and
  [Change a node's config](https://chalkos.dev/operate/change-config/) cover the cluster's next
  changes.
- [Recurring tasks](https://chalkos.dev/operate/recurring-tasks/) lists what to back up and renew
  over the cluster's life.
- [Build an air-gapped cluster](air-gapped.md) runs the same cluster without internet access.

These pages explain the steps of this tutorial in more depth:

- [Set up your workstation](https://chalkos.dev/operate/workstation/) explains the secrets file,
  its backup and the client files.
- [Sign images for Secure Boot](https://chalkos.dev/build/sign-images/) and
  [Enrol Secure Boot keys](https://chalkos.dev/operate/secure-boot/) cover the keys, a failed
  enrolment and the cards' option ROMs.
- [The console on the machine's screen](https://chalkos.dev/operate/console/) describes what the
  installer shows.
- [Install a node](https://chalkos.dev/operate/install/) covers a disk that holds data and an
  install that stopped.
