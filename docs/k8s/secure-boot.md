---
title: "Install with Secure Boot"
description: "Sign a chalkos-k8s image and its installer with your own Secure Boot keys, enrol the keys on each machine, and keep signing at every upgrade"
---

# Install with Secure Boot

This page adds Secure Boot to the install of a chalkos-k8s cluster with your own keys. You sign the
image you build and the installer, point the cluster files at the signed copies, and enrol the keys
on each machine before you install it. The guides
[Build a cluster on real machines](../guides/cluster-on-machines.md) and
[Build a home lab](../guides/home-lab.md) install without Secure Boot and link here for the extra
steps.

chalkos covers the keys and the mechanism:
[Sign images for Secure Boot](https://chalkos.dev/build/sign-images/) and
[Enrol Secure Boot keys](https://chalkos.dev/operate/secure-boot/). This page covers what a
chalkos-k8s cluster signs and when.

## Decide before you install

Without Secure Boot, the TPM still unlocks the disks at every boot. It seals their keys to PCR 7,
which then measures Secure Boot as off, so a machine that boots another system from a USB stick
unlocks them too. The encryption then protects a disk taken out of its machine, but not the
machine itself.

Turning Secure Boot on after the install changes PCR 7. The machine then asks for its recovery key
at every boot until you install it again. Decide before you install the first machine.
[Secure Boot or not](https://chalkos.dev/get-started/decisions/#secure-boot-or-not) lists this
choice with the others a cluster makes.

## Before you begin

- The cluster runs an image you build with Nix, such as the `node-metal` of the `cluster-metal`
  template or the home lab. The published chalkos-k8s images and chalkos's installer carry no
  signature of yours, so they run without Secure Boot.
- Each machine's firmware is in Setup Mode, as after you clear its Secure Boot keys in the
  firmware setup, so that chalkctl can enrol your keys. For a machine you cannot put into Setup
  Mode, enrol the db certificate in its firmware as
  [Enrol the certificate without Setup Mode](https://chalkos.dev/operate/secure-boot/#enrol-the-certificate-without-setup-mode)
  describes, and skip [Enrol the keys](#enrol-the-keys).

## Sign the image and the installer

Create your Secure Boot keys in `keys/`, and sign copies of the image and the installer with the db
key:

```sh
chalkctl secureboot new keys --name cluster
chalkbuild sign --key keys/db.key --cert keys/db.crt images/node-metal images/node-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt installer installer-signed
```

The templates' `.gitignore` keeps the `.key` files out of git. Keep a backup of `keys/` offline:
whoever holds its keys decides what the machines boot.

Point the cluster files' image at the signed copy in `chalkos.yaml`:

```yaml title="chalkos.yaml"
apiVersion: fleet.chalkos.dev/v1alpha1
kind: Cluster
metadata: {name: cluster}
spec:
  flavor: k8s
  images:
    # chalkbuild sign writes the signed copy of the build here.
    node-metal: {source: {directory: images/node-metal-signed}}
  secrets: {file: {path: cluster.json}}
  files: [cluster/*.yaml]
```

Write the signed installer, `installer-signed/chalkos-installer.iso`, to the USB stick in place
of the unsigned one.

## Enrol the keys

Boot each machine from the signed installer. A firmware in Setup Mode boots it without checking
it. Note the address and the certificate fingerprint on the console, and enrol your keys with
[`chalkctl secureboot enroll`](https://chalkos.dev/reference/cli/chalkctl_secureboot_enroll/),
which names no node, so it takes the address with `--address`:

```sh
chalkctl secureboot enroll --keys keys --address=192.168.1.57 --fingerprint=<fingerprint> \
  --secrets=cluster.json
```

The machine reboots into the installer, now with Secure Boot on; pick the USB stick in the boot
menu if it boots something else. chalkd makes a new certificate at that boot, and chalkctl prints
its new fingerprint. Use it from here on, and install the machine as the guide describes.

When the machine's network card carries an option ROM, the node refuses the keys and names it. Add
`--option-roms` to enrol its digest, as
[Allow the cards' option ROMs](https://chalkos.dev/operate/secure-boot/#allow-the-cards-option-roms)
describes.

## In the home lab

The home lab signs three builds: the router's image, the nodes' image and the installer. Create the
keys and sign them after [Build the images and the installer](../guides/home-lab.md#build-the-images-and-the-installer):

```sh
chalkctl secureboot new keys --name homelab
chalkbuild sign --key keys/db.key --cert keys/db.crt images/router-metal images/router-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt images/node-metal images/node-metal-signed
chalkbuild sign --key keys/db.key --cert keys/db.crt images/installer images/installer-signed
```

Point the two images of `chalkos.yaml` at `images/router-metal-signed` and
`images/node-metal-signed`. Create the VMs with Secure Boot, which gives them UEFI firmware with
Secure Boot in Setup Mode:

```sh
./vm.sh create --nodes 3 --secure-boot
```

Insert the signed installer in each VM in place of the unsigned one:

```sh
./vm.sh insert router images/installer-signed/chalkos-installer.raw
```

Enrol the keys on each VM once its installer runs, before you install it. The VMs' virtio network
ports carry option ROMs, so pass `--option-roms`. The router answers at its address on the WAN
network, and a node at its installer's address on the fabric:

```sh
chalkctl secureboot enroll --keys keys --address=192.168.246.2 --insecure --option-roms -c edge
chalkctl secureboot enroll --keys keys --address=fdc8:a1b2:c3d4:1:0:ff:fe00:1101 --insecure \
  --option-roms -c lab
```

Each VM reboots into the installer with Secure Boot on, and chalkd makes a new certificate, whose
fingerprint chalkctl and the console print.

## Upgrade with Secure Boot

Sign every new build again before you roll it out. After `nix build`, run the same
`chalkbuild sign` commands, then `chalkctl upgrade`, which sends the signed copy that `chalkos.yaml`
names. A machine with Secure Boot on boots only images signed with your db key.

## What next

- [Sign images for Secure Boot](https://chalkos.dev/build/sign-images/) covers the keys and the
  signed copies.
- [Enrol Secure Boot keys](https://chalkos.dev/operate/secure-boot/) covers a failed enrolment and
  the cards' option ROMs.
