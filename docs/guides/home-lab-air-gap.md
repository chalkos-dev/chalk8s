---
title: "Run the home lab without internet access"
description: "Cut the home lab's fabric off the internet: the control planes serve the container images from the cluster registry, and the router serves the time"
---

# Run the home lab without internet access

This guide switches the [home lab](home-lab.md) to its variant without internet access. The router
drops its NAT64, so the fabric reaches no internet. The control planes serve the container images
from the cluster registry, and the nodes take their time from the router. The images and the
installer stay the same: the variant changes only the config. You can switch a running lab, or
install the lab air-gapped from the start.

[Build an air-gapped cluster](air-gapped.md) covers the same steps for real machines on one
network, and [Serve images from the cluster registry](../k8s/cluster-registry.md) explains the
registry and the `chalkbuild copy` commands.

## Before you begin

- You have a running lab from [Build a home lab](home-lab.md), or you followed it up to
  [Create the VMs](home-lab.md#create-the-vms).
- The workstation keeps its internet access and its WireGuard tunnel to the router. It pulls the
  images from their registries once and pushes them through the tunnel to each control plane.
- You run every command in `homelab`, in the flake's shell, which holds chalkbuild and yq.

## Switch the files

Two lines of `chalkos.yaml`, each marked `AIR GAP`, switch the lab:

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

Without `router/nat64.yaml`, the router runs no NAT64. `cluster/air-gapped.yaml` holds a
`ClusterRegistry`, which serves the container images from the control planes at their node
addresses on port 5000, and a `TimeSync` that makes the router, `fdc8:a1b2:c3d4:1::1`, the nodes'
time server. Which line to switch first depends on whether the lab runs already:
[Switch a running lab](#switch-a-running-lab) or [Install the lab air-gapped](#install-the-lab-air-gapped).
Both copy and push the images the same way.

## Copy the container images

The cluster runs the eight images of the `images` block of the `Cluster` document in
`cluster/cluster.yaml`, each pinned by its digest:

```yaml title="cluster/cluster.yaml"
--8<-- "examples/homelab/cluster/cluster.yaml:images"
```

They are the API server, the controller-manager, the scheduler, kube-proxy, etcd, CoreDNS and the
pod sandbox from `registry.k8s.io`, and flannel from `ghcr.io`. FRR and the cluster registry run
from the nodes' image. List them in `refs.txt`, add the images of your workloads, each with its
digest, and copy them into `images/containers/`, which the example's `.gitignore` keeps out of git:

```sh
yq 'select(.kind == "Cluster") | .spec.images[]' cluster/cluster.yaml >refs.txt
chalkbuild copy --refs refs.txt --to images/containers
```

`chalkbuild copy` prints a line for each image:

```text
copied registry.k8s.io/kube-apiserver:v1.37.3@sha256:1a00343a748fe98faed757d719c4836465dfc63c96a6d3d07f2fc20397971773 to images/containers
…
copied registry.k8s.io/pause:3.10.2@sha256:f548e0e8e3dc1896ca956272154dde3314e8cc4fde0a57577ee9fa1c63f5baf4 to images/containers
copied ghcr.io/flannel-io/flannel:v0.28.9@sha256:708a2c9c1cfbfe529d1dbb249cb7113af117f3ed26b5e3e4c8ee015e10555204 to images/containers
```

[Copy the cluster's images](../k8s/cluster-registry.md#copy-the-clusters-images) explains the
command.

## Push the images to the cluster registry

The registry accepts pushes only from a client certificate of the admin role. Issue an admin client
file for eight hours, then push every image of `refs.txt` to each control plane:

```sh
chalkctl client new -c lab --name push --role admin --ttl 8h --out admin.json
chalkbuild copy --from images/containers --refs refs.txt --client-file admin.json \
  --to '[fdc8:a1b2:c3d4:ff::11]:5000' --to '[fdc8:a1b2:c3d4:ff::12]:5000' --to '[fdc8:a1b2:c3d4:ff::13]:5000'
```

The client file's cluster CA verifies each control plane's node certificate, and the example's
`.gitignore` keeps `admin.json`, which holds an admin key, out of git.
[Push the images](../k8s/cluster-registry.md#push-the-images) explains the command. Check that
every control plane holds every image:

```sh
chalkctl k8s registry-list -c lab
```

Every image shows once for each of node1, node2 and node3. Run the push again for a node whose rows
lack an image; it skips the images the endpoints hold already. When you change an image in
`cluster/cluster.yaml` later, copy and push the new one before you deliver the file.

## Serve the OS images from the cluster registry

The lab's OS images stay image directories below `images/`, which chalkctl sends to each node, so
the air gap needs no registry for them. To have the nodes pull them by reference instead, push them
to the control planes with chalkbuild and add a `Mirror` of `ghcr.io` and a `Registry` per
endpoint, `[fdc8:a1b2:c3d4:ff::11]:5000` to `[fdc8:a1b2:c3d4:ff::13]:5000`, as
[Serve the cluster's OS images](../k8s/cluster-registry.md#serve-the-clusters-os-images) describes.
The router belongs to the cluster `edge`, whose CA the registry refuses until the lab lists it, as
[Let another cluster read the images](../k8s/cluster-registry.md#let-another-cluster-read-the-images)
describes. [Manage the lab from inside it](home-lab-controller.md#edit-the-files)
writes these files for the lab and the router.

## Switch a running lab

Deliver the nodes' config first, while the NAT64 still runs. Uncomment `- cluster/air-gapped.yaml`
in the `Cluster` `lab`, then check the files and deliver them:

```sh
chalkctl validate -c lab
chalkctl config apply -c lab
```

Each control plane starts the cluster registry on port 5000, and containerd on every node looks
there first for the images of `docker.io`, `ghcr.io` and `registry.k8s.io`. Until the registry holds
an image, containerd still pulls it from its host through the NAT64.

[Copy](#copy-the-container-images) and [push](#push-the-images-to-the-cluster-registry) the
images. Then comment out `- router/nat64.yaml` in the `Cluster` `edge` and deliver the router's
config, which removes the NAT64:

```sh
chalkctl config apply router -c edge --try 5m
```

## Install the lab air-gapped

Switch both lines before you install the router, and install the router and the nodes as
[Build a home lab](home-lab.md) describes. The router's section of `chalkctl status router` then
lists no NAT64. Stop before [Bring the cluster up](home-lab.md#bring-the-cluster-up): each control
plane serves the cluster registry from its first boot, but the registry holds no images yet.
[Copy](#copy-the-container-images) and [push](#push-the-images-to-the-cluster-registry) the
images, then bring the cluster up:

```sh
chalkctl config apply -c lab
```

The control planes pull their images from the cluster registry. The NAT64 checks with `dns-query`
and `tcp-connect` in the home lab do not apply: the resolver still answers, but no connection
leaves the fabric.

## Check the air gap

The `time:` line of `chalkctl status node1 -c lab` names `fdc8:a1b2:c3d4:1::1` as the server the
clock follows. A pod whose image is not in the registry fails to pull it. DNS queries still leave
through the router's resolver, so the variant is no strict air gap.

## Connect the lab again

Switch both lines back, and deliver the config to the router and then to the nodes:

```sh
chalkctl config apply router -c edge --try 5m
chalkctl config apply -c lab
```

The nodes stop the cluster registry and take their default time servers again. The registry's
images stay on the control planes' disks.

## What next

- [Manage the lab from inside it](home-lab-controller.md) serves the OS images from the cluster
  registry too, and hands the lab and the router to the chalkos controller.
- [Serve images from the cluster registry](../k8s/cluster-registry.md) covers the registry's
  endpoints, its disk and the `chalkctl k8s registry-*` operations.
- [Serve time with NTP](https://router.chalkos.dev/configure/time-server/) covers the router's
  time server.
