---
title: "Build an air-gapped cluster"
description: "Run a chalkos-k8s cluster without internet access: what to bring in, in which order, and how to upgrade it later"
---

# Build an air-gapped cluster

This guide runs a chalkos-k8s cluster on a network without internet access. Everything the nodes
would fetch from the internet comes in from a connected machine instead: the OS image, the
installer, chalkctl, the container images and the time. At the end the cluster runs, every node
pulls its container images from the cluster registry on the control planes, and its clocks follow
a time server inside the air gap. The last sections cover upgrades, new images and the limits.

The guide uses the cluster of [Build a cluster on real machines](cluster-on-machines.md): the
`cluster-metal` template's three control planes `cp1`, `cp2` and `cp3` at `192.168.1.11` to
`192.168.1.13`, with the network's router at `192.168.1.1`. Read that guide first; this one lists
what changes. The guide builds the cluster's own image, so that the image and the installer carry
the cluster CA as their Bootstrap CA. A published chalkos-k8s image works too, and
[Bring a published image across](#bring-a-published-image-across) carries it.

## What comes in from outside

A chalkos-k8s cluster takes four things from the internet by default. In an air gap, each comes
from somewhere else:

| What | Default source | In the air gap |
| --- | --- | --- |
| The OS image and the installer | built with Nix, which downloads the sources, or pulled from a release | built or pulled on a connected machine, and carried in as image directories or OCI layouts |
| chalkctl | the chalkos flake or a chalkos release | its static program, copied from a connected machine |
| Container images | the registries the `Cluster` document's images name | the cluster registry on the control planes, filled with skopeo |
| Time | `ptbtime1.ptb.de` to `ptbtime3.ptb.de` over NTS | a time server inside the air gap, named in a `TimeSync` document |

chalkctl needs no internet. It reaches the nodes at the addresses of the cluster files, reads the
image directories the cluster files name, and holds the cluster's secrets on the workstation. An
image directory carries the flavor's descriptor, so the bring-up and the `chalkctl k8s` operations
work from it too. The installer holds no config and fetches nothing outside the air gap:
`chalkctl install` sends it an image directory, or it pulls the image from a registry inside the
air gap.

The nodes need no DNS names either, as long as every address chalkos-k8s uses is an IP address:
the cluster files', the `Endpoint` documents', the `ClusterRegistry`'s endpoints and the
`TimeSync`'s servers. Names outside the cluster do not resolve, in pods or on the nodes. CoreDNS
forwards every name outside the cluster to the resolvers of the node's `/etc/resolv.conf`, so keep
a resolver inside the air gap that the nodes' `Network` documents name, such as the network's
router.

## Before you begin

- You followed [Build a cluster on real machines](cluster-on-machines.md) up to its install, or
  know its steps.
- A connected machine with Nix builds the images, as the
  [build host](https://chalkos.dev/get-started/requirements/#build-host) describes, and has
  [skopeo](https://github.com/containers/skopeo) and [yq](https://github.com/mikefarah/yq).
- The workstation inside the air gap has chalkctl, kubectl, skopeo, jq and yq. Copy chalkctl's
  static program as [Get chalkctl](https://chalkos.dev/operate/workstation/#get-chalkctl)
  describes.
- The workstation inside the air gap holds the age identity or SSH key that `cluster.age` is
  encrypted to, and reaches every control plane on chalkd's port and on the cluster registry's
  port, TCP 5000.
- A time server answers NTP inside the air gap, such as a clock with a GPS receiver or a
  chalkos-router router with a `TimeServer`, as
  [Serve time with NTP](https://router.chalkos.dev/configure/time-server/) shows. A server without
  a reference clock answers as unsynchronised, at stratum 16, and its clients refuse it, unless it
  serves its own clock, as a `TimeServer` with `localStratum: 10` does. A chalkos-k8s node runs no
  NTP server for other machines.
- A way to carry files into the air gap, such as a USB disk.

## Prepare on a connected machine

In the repository of the cluster, build the image and the installer as the tab "Your own image" of
[Get the image and the installer](cluster-on-machines.md#get-the-image-and-the-installer)
describes, with the cluster CA in `bootstrap-ca.pem`:

```sh
nix build .#node-metal -o images/node-metal
nix build .#installer -o installer
```

Then copy the container images. The `Cluster` document's `images` block names every image the
control plane, CoreDNS, the pod sandbox and flannel run, each pinned by digest. Copy each into a
directory of its own with skopeo's `dir:` transport, which keeps the image's manifest list as the
registry serves it, so its digest stays the one the `Cluster` document pins. skopeo checks every
image against a trust policy and stops without one, as on a workstation without
`/etc/containers/policy.json`; the digests pin the images already, so a policy that accepts any
image will do:

```sh
printf '%s\n' '{"default": [{"type": "insecureAcceptAnything"}]}' >policy.json
```

Then copy each image:

```sh
for ref in $(yq 'select(.kind == "Cluster") | .spec.images[]' cluster/cluster.yaml); do
  name="${ref%%@*}"    # registry/repository:tag
  dir="images/containers/$name"
  rm -rf "$dir" && mkdir -p "$dir"
  skopeo copy --policy policy.json --all --preserve-digests "docker://${name%:*}@${ref#*@}" "dir:$dir"
done
```

`${ref%%@*}` is the reference without its digest, such as
`registry.k8s.io/kube-apiserver:v1.37.3`. `--all` copies every platform of the list, which the
list's digest covers. An OCI layout does not serve here: skopeo writes no Docker manifest list into
one, so `--preserve-digests` stops on the images that registry.k8s.io serves as such lists.

Copy the images of your workloads, and those that the objects of your `Addon` documents name, the
same way, each into a directory of its own.

Copy the repository to the disk you carry in, `<carry>`, with the builds as directories rather
than the links `nix build` makes, and chalkctl's program beside it. Leave out `keys/`, which holds
the Secure Boot keys of
[Sign the image and the installer](cluster-on-machines.md#sign-the-image-and-the-installer-optional):
whoever holds the db key decides what the machines boot, and the air gap needs only the signed
builds, so the keys stay offline with the connected machine:

```sh
rsync -aL --exclude keys/ ./ <carry>/cluster/
cp "$(nix build --no-link --print-out-paths github:chalkos-dev/chalkos/<rev>#chalkctl)/bin/chalkctl" \
  <carry>/chalkctl
```

`<rev>` is the chalkos revision that the cluster's `flake.lock` pins, so chalkctl and the image
match. The copy holds the cluster files, the config files, `cluster.age`, `cluster.pub.json`, the
image, the installer and the container images.

## Bring a published image across

Your own build is an image directory already, and the copy above carries it. A chalkos-k8s release
publishes one image per Kubernetes minor and platform below `ghcr.io/chalkos-dev/chalkos-k8s`,
such as `k8s-1-37-metal`, and lists each with its digest in the release notes. Check its signature
on the connected machine with the `cosign verify` command of the release notes. Inside the air
gap, the digest that the cluster files name is what you trust: every pull checks the image's
parts against it.

A published image carries no Bootstrap CA. chalkos-k8s publishes no installer: take the installer
of the chalkos release that the chalkos-k8s release builds on, as
[Download chalkctl and the installer](https://chalkos.dev/get-started/releases/#download-chalkctl-and-the-installer)
shows, or build your own.

### As an image directory

[`chalkctl image pull`](https://chalkos.dev/reference/cli/chalkctl_image_pull/) writes the image
into an image directory, as `nix build` makes one, and checks every part as a node does. Pull it
into the repository before the copy, with the reference and digest of the release notes:

```sh
chalkctl image pull ghcr.io/chalkos-dev/chalkos-k8s/k8s-1-37-metal:<tag>@sha256:<digest> images/node-metal
```

`images/node-metal` must not exist yet, so pull before you build there or after you remove the
build's link. Name the directory as the image's source in `chalkos.yaml`,
`node-metal: {source: {directory: images/node-metal}}`. chalkctl then reads the image without a
network and sends it to the installer and, on an upgrade, to each node.

### As an OCI layout for a registry inside the air gap

With a registry of its own inside the air gap, the site can serve the image to the nodes as the
registry outside did. `--layout` writes the OCI layout that the registry serves, whose manifest
keeps its digest:

```sh
chalkctl image pull --layout ghcr.io/chalkos-dev/chalkos-k8s/k8s-1-37-metal:<tag>@sha256:<digest> oci/node-metal
```

Carry `oci/node-metal` across, and push it to the site's registry with
[`chalkbuild push`](https://chalkos.dev/reference/cli/chalkbuild_push/), or another tool that
copies an OCI layout. The image keeps its digest:

```sh
chalkbuild push oci/node-metal registry.site.example/chalkos-k8s/k8s-1-37-metal:<tag>
```

`chalkbuild push` prints the pushed reference by digest. Name it in `chalkos.yaml`,
`node-metal: {source: {oci: "registry.site.example/chalkos-k8s/k8s-1-37-metal@sha256:<digest>"}}`.
The workstation inside the air gap reads the image's contract and descriptor from the site's
registry, and each node pulls the image from it, so both need a route to it. A registry that asks
for credentials needs them on each node, in a `Registry` document, as
[Registries and mirrors](https://chalkos.dev/operate/registries/) describes.

The cluster registry of the next sections serves container images alone. chalkd does not pull OS
images from it.

The layout holds no cosign signatures. To keep them with the image, copy it with
`cosign copy <source> <destination>` from a machine that reaches both registries, such as one in a
network between the air gap and the internet. `cosign verify` then checks the image in the site's
registry.

## Give the nodes a time server

A node checks every certificate against its clock, and the default time servers are on the
internet. Name the time server inside the air gap in a `TimeSync` document that every node gets:

```yaml title="cluster/time.yaml"
apiVersion: time.chalkos.dev/v1alpha1
kind: TimeSync
metadata: {name: default}
spec:
  servers:
    - {host: 192.168.1.1, nts: false}
```

Replace `192.168.1.1` with your time server's address. `nts: false` takes plain NTP, which most
local time servers serve; leave it out for a server with NTS. A node without a reachable server
keeps its clock running from where it stands, and its clock drifts.

## Turn the cluster registry on

The cluster registry runs on the control planes and serves the container images to every node.
Add a `ClusterRegistry` that every node gets, with the static address of every control plane and
every host the cluster's images come from:

```yaml title="cluster/cluster-registry.yaml"
apiVersion: k8s.chalkos.dev/v1alpha1
kind: ClusterRegistry
metadata: {name: cluster}
spec:
  mirrors: [docker.io, ghcr.io, registry.k8s.io]
  endpoints: [192.168.1.11, 192.168.1.12, 192.168.1.13]
```

[Write the ClusterRegistry](../k8s/cluster-registry.md#write-the-clusterregistry) explains the
fields. Check the files against the image, which chalkctl reads from its directory without a
network:

```sh
chalkctl validate
```

## Install the nodes

Install the three nodes as
[Build a cluster on real machines](cluster-on-machines.md#install-the-nodes) describes. The cluster
files' image is a directory, `images/node-metal`, which chalkctl reads without a network, or a
reference in the site's registry. Each control plane starts `k8s-registry.service` at its first
boot, and every node follows the time server of the `TimeSync`. Do not bring the cluster up yet:
the control plane's images are not in the registry.

## Push the images

The cluster registry accepts pushes from a client certificate of the admin role. Issue one, and
split it into the three files skopeo reads from a directory, as
[Push images with skopeo](../k8s/cluster-registry.md#push-images-with-skopeo) explains:

```sh
chalkctl client new --name push --role admin --ttl 8h --out admin.json --secrets cluster.age
mkdir -p registry-certs
jq -r .certificate admin.json >registry-certs/client.cert
jq -r .key admin.json >registry-certs/client.key
jq -r .clusterCA admin.json >registry-certs/ca.crt
```

Push every image of the `Cluster` document to every endpoint, below its host's name, from the
directories you carried in:

```sh
for ref in $(yq 'select(.kind == "Cluster") | .spec.images[]' cluster/cluster.yaml); do
  for endpoint in 192.168.1.11 192.168.1.12 192.168.1.13; do
    skopeo copy --policy policy.json --all --preserve-digests --dest-cert-dir registry-certs \
      "dir:images/containers/${ref%%@*}" "docker://$endpoint:5000/${ref%%@*}"
  done
done
```

`--preserve-digests` makes skopeo stop rather than push an image whose digest would change on the
way, so the endpoints hold the digests the `Cluster` document pins. Nothing copies images between
the endpoints, so each image goes to each endpoint. Check that every endpoint holds every image:

```sh
chalkctl k8s registry-list --cluster cluster
```

`registry-list` prints a row per node, repository and tag, with the digest the node holds. Every
image shows once for each of `cp1`, `cp2` and `cp3`; push again to an endpoint whose rows lack an
image.

## Bring the cluster up

Bring the cluster up and write a kubeconfig, as
[Bring the cluster up](cluster-on-machines.md#bring-the-cluster-up) describes:

```sh
chalkctl config apply --cluster cluster --secrets cluster.age
chalkctl k8s kubeconfig --cluster cluster --secrets cluster.age
```

The control planes pull their images from the cluster registry, each from its own endpoint first.

## Cut the connection

A cluster prepared on a connected network may have reached the internet while you set it up.
containerd tries the cluster registry first, then the host's `Mirror` and the host itself, so an
image missing from the registry goes unnoticed while the network reaches the host.
`chalkctl k8s registry-list` showing every image on every endpoint before the bring-up shows that
the cluster does not depend on the registries outside. Cut that path now, on the network's router
or firewall, and leave the workstation's path to the nodes. The cluster needs nothing from outside
afterwards: its images are in the registry, and its time and names come from inside the air gap.

## Check that it worked

The nodes are `Ready` and the cluster's pods run:

```sh
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
kubectl get pods -A
```

`chalkctl k8s registry-list` shows every image on every endpoint. The `time:` line of
`chalkctl status cp1` names the air gap's time server as the one the clock follows, such as
`time: synchronised to 192.168.1.1` followed by the offset. A pod whose image is not in the
registry fails to pull it, because containerd finds it neither in the cluster registry nor at its
host.

## Upgrade and change the cluster later

Every change that brings something new starts on the connected machine.

### Upgrade the OS image

Build or pull the new image on the connected machine, bring it across as
[Bring a published image across](#bring-a-published-image-across) describes, and point the cluster
files' image at its directory or its reference in the site's registry. Then roll it out with
`chalkctl upgrade`, as [Upgrade nodes](https://chalkos.dev/operate/upgrade/) describes. chalkctl
sends an image directory to each node; from the site's registry, each node pulls the image itself.

### Move to a new Kubernetes release

Copy the new release's images with skopeo, carry them in, and push them to every endpoint before
you deliver the `Cluster` document that names them. A control plane cannot start an image the
registry lacks, so its trial ends in a rollback.
[Upgrade Kubernetes](../k8s/upgrade-kubernetes.md) describes both steps of a release: the control
plane's images through config, then the kubelets through the OS image of the new minor.

### Add and remove images

Copy a workload's image, carry it in and push it to every endpoint before you deploy the pods that
run it. Delete images you no longer run with `chalkctl k8s registry-delete --image`, and free their
space with `chalkctl k8s registry-gc`, as
[Delete images and free space](../k8s/cluster-registry.md#delete-images-and-free-space)
describes. Keep the images of the previous release until the new one has proven itself: a rollback
of the `Cluster` document names them again, and a node that lacks them pulls them.

### Add a control plane

Add its address to the `ClusterRegistry`'s endpoints, apply the config to every installed node,
install the new node and push every image to it, as
[Add or remove a serving node](../k8s/cluster-registry.md#add-or-remove-a-serving-node)
describes.

## Limits

- Nothing outside the cluster registry's `mirrors` reaches the nodes. A pod that names an image of
  another host fails to pull it.
- chalkd does not pull OS images from the cluster registry. A Cluster's image with an `oci`
  source needs a registry that the workstation and the nodes reach, such as a site registry inside
  the air gap; without one, the air gap takes image directories.
- The copies take more space than the nodes use, because `--all` copies every platform of each
  image's list.
- A time server without a reference clock serves only its own clock, as a router's `TimeServer`
  does with `localStratum`, or chrony's `local stratum 10 orphan` on another machine. It keeps the
  nodes' clocks together, but they drift from real time with its clock. Certificates that other
  systems issue, and those chalkos issues for them, are checked against these clocks, so a
  production air gap takes its time from a reference clock.
- Names outside the cluster do not resolve. Anything that needs one, such as a webhook of an
  external service, needs that service and its name inside the air gap.

## What next

- [Run an air-gapped cluster with the cluster registry](../k8s/cluster-registry.md) covers the
  registry's endpoints, its disk, its failures and the `chalkctl k8s registry-*` operations.
- [Registries and mirrors](https://chalkos.dev/operate/registries/) covers a mirror of your own
  inside the air gap, which the nodes try after the cluster registry.
- [chrony keeps the clock with authenticated servers](https://chalkos.dev/how-it-works/node/networking/#chrony-keeps-the-clock-with-authenticated-servers)
  explains how a node keeps its clock.
