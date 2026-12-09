---
title: "Run an air-gapped cluster with the cluster registry"
description: "Serve container images from the cluster's own nodes to a cluster that cannot reach their registries"
---

# Run an air-gapped cluster with the cluster registry

The cluster registry serves container images from the cluster's own nodes, so a Kubernetes cluster
without a connection to the images' registries still pulls them. `chalkos-k8s-registry` runs on
each node whose address the `ClusterRegistry` document lists, and containerd on every node looks
there first for the images of the hosts the document mirrors. This page writes the document, pushes
images with skopeo and an admin client file, and lists, deletes and collects them with the
operations `chalkctl k8s registry-list`, `registry-delete` and `registry-gc`.

A cluster that reaches the registries, or a mirror on its network that holds every image, needs no
cluster registry; the `Mirror` and `Registry` documents cover those.

The examples come from a lab cluster whose control plane `cp1` at `192.168.100.11` serves the
registry and whose worker `w1` pulls from it.

## Before you begin

- The nodes run a chalkos-k8s image that carries the cluster registry. Every image does unless
  its author set `chalkos.k8s.registry.enable` to false, which leaves out the kind
  `ClusterRegistry`, the registry and its operations.
- The workstation has the cluster's secrets file, which issues an admin client file for pushing.
- The workstation reaches every endpoint on the registry's port, TCP 5000 by default.
- skopeo and jq are on the workstation, and the images to push are in OCI image layouts or in a
  registry the workstation reaches.

## Write the ClusterRegistry

One `ClusterRegistry` document turns the cluster registry on. Every Kubernetes node of the cluster
gets the same one:

```yaml title="cluster/cluster-registry.yaml"
apiVersion: k8s.chalkos.dev/v1alpha1
kind: ClusterRegistry
metadata: {name: cluster}
spec:
  mirrors: [docker.io, ghcr.io, registry.k8s.io]
  endpoints: [192.168.1.11, 192.168.1.12, 192.168.1.13]
  port: 5000
```

`mirrors` lists the registry hosts whose images come from the cluster registry first, as image
references name them and without a port; `docker.io` is Docker Hub. The registry holds each image
below its host's name: `docker.io/library/nginx:1.27` is
`<endpoint>:5000/docker.io/library/nginx:1.27`. containerd mirrors whole hosts, so it looks for
every image of a mirrored host in the cluster registry first. In an air-gapped cluster, `mirrors`
holds every host the `Cluster` document's images come from: `registry.k8s.io` for the control
plane, CoreDNS and the pod sandbox, and `ghcr.io` for flannel.

`endpoints` lists IP addresses, without names or ports, in the order nodes pull from them. A node
serves the cluster registry when one of its static addresses, the `Address=` values of its
`Network` documents, is an endpoint, and every control plane must serve it. The image refuses a
control plane whose addresses are missing:

```text
the control plane <node> serves the cluster registry, but the ClusterRegistry's endpoints name none of its static addresses (<addresses>); add one of them to the endpoints and apply the config to every node
```

`port` is 5000 by default and must be 1024 or above, because the registry runs without privileges.

A serving node runs `k8s-registry.service` as the user `k8s-registry`, keeps its images in
`/var/lib/k8s-registry` and opens the port with the firewall table `inet k8s-registry`. containerd
pulls from the node's own endpoint first, then from the other endpoints in the order of
`endpoints`, then from the host's `Mirror` and the host itself. It presents the node's certificate
and verifies the endpoint's node certificate by the cluster CAs.

## Apply the config to every node

A cluster that is not installed yet gets the document with its install, and each serving node
starts the registry at its first boot. A running cluster gets it with `chalkctl config apply` to
every Kubernetes node:

```sh
chalkctl config apply --cluster lab --secrets lab.age
```

The delivery restarts `k8s-registry-mirrors.service` on every node, which rewrites containerd's
hosts, and starts `k8s-registry.service` on the serving nodes. containerd reads its hosts at every
pull, so the kubelet keeps running.

## Push images with skopeo

The registry accepts pushes from a client certificate of the admin role, as `chalkctl client new`
issues one. skopeo reads a client certificate, its key and the CA that verifies the server from a
directory, so split an admin client file into those three files:

```sh
chalkctl client new --name ci --role admin --ttl 8h --out admin.json --secrets lab.age
mkdir -p registry-certs
jq -r .certificate admin.json >registry-certs/client.cert
jq -r .key admin.json >registry-certs/client.key
jq -r .clusterCA admin.json >registry-certs/ca.crt
```

`ca.crt` holds the cluster CAs, which issue the node certificates the endpoints serve. Push each
image to every endpoint below its host's name, with its digest kept. skopeo stops without a trust
policy; `policy.json` here holds `{"default": [{"type": "insecureAcceptAnything"}]}`:

```sh
for endpoint in 192.168.1.11 192.168.1.12 192.168.1.13; do
  skopeo copy --policy policy.json --all --preserve-digests --dest-cert-dir registry-certs \
    oci:images/busybox docker://$endpoint:5000/docker.io/library/busybox:1.37.0
done
```

A pod that runs `busybox:1.37.0` or `docker.io/library/busybox:1.37.0` then pulls it from the
cluster registry. Nothing copies images between the endpoints, so an endpoint that was down during
a push lacks the image until it is pushed there again; containerd pulls it from the next endpoint
meanwhile.

crane takes no client certificate, so it cannot push to the cluster registry. skopeo keeps no
Docker manifest list in an OCI layout, so `--preserve-digests` stops on an image that
registry.k8s.io serves as one. Copy such an image straight from its registry to each endpoint, as
`skopeo copy --policy policy.json --all --preserve-digests docker://registry.k8s.io/pause:3.10.2 docker://<endpoint>:5000/registry.k8s.io/pause:3.10.2`
does, which keeps the list's digest.

The registry refuses a push of another role with `writing to the registry needs a client
certificate of the admin role`, and any request without a certificate of the cluster CA with
`reading the registry needs a certificate of the cluster CA, a node's or a client file's`. It reads
the node's trust at every request, so a revoked client file or a rotated cluster CA takes effect at once.

## List the images on every node

`chalkctl k8s registry-list` asks every node of the cluster for the tags its registry holds and
lists each with its digest and node:

```console
$ chalkctl k8s registry-list --cluster lab
registry-catalog registry-catalog on cp1                             OK  images: 1
registry-catalog registry-catalog on w1                              OK  serves no cluster registry
render  images                                              OK
NODE             REPOSITORY                                       TAG                  DIGEST
cp1              cluster-registry.chalkos.test/e2e/busybox        1.37.0               sha256:66a6306db78bf2dbf3487f293aa8d6990d8e506fdffab9cc43fe422becf886e4
```

Each serving node lists what it holds, so an endpoint that lacks a tag, or holds it with another
digest, shows by its rows; push the image again to make the endpoints alike. A node that serves no
registry lists nothing, and manifests without a tag are not listed. The diagnostic `k8s-registry`
lists one node's repositories:

```console
$ chalkctl node diag cp1 k8s-registry
{"repositories":["cluster-registry.chalkos.test/e2e/busybox"]}
```

## Delete images and free space

Nothing deletes images on its own, so the registry's directory grows until images are deleted and
their blobs collected. `chalkctl k8s registry-delete` deletes an image on every serving node, named
by tag or digest below the registry's root. It deletes the manifest the reference names, with every
tag of it; a node that does not hold it counts as done:

```console
$ chalkctl k8s registry-delete --cluster lab --image cluster-registry.chalkos.test/e2e/busybox:1.37.0
registry-delete registry-delete on cp1                              OK  deleted cluster-registry.chalkos.test/e2e/busybox@sha256:66a6306db78bf2dbf3487f293aa8d6990d8e506fdffab9cc43fe422becf886e4 and its tags
registry-delete registry-delete on w1                               OK  serves no cluster registry
cp1: deleted cluster-registry.chalkos.test/e2e/busybox@sha256:66a6306db78bf2dbf3487f293aa8d6990d8e506fdffab9cc43fe422becf886e4 and its tags
w1: serves no cluster registry
```

The layers stay on disk until `chalkctl k8s registry-gc` collects the blobs no manifest references
on every serving node:

```console
$ chalkctl k8s registry-gc --cluster lab
registry-gc registry-gc on cp1                                  OK  freed 2212725 bytes
registry-gc registry-gc on w1                                   OK  serves no cluster registry
cp1: freed 2212725 bytes
w1: serves no cluster registry
```

While a node collects, it serves pulls and refuses pushes and deletions with `the registry is
collecting garbage; write again once it finished`. A push whose layers went up before the
collection may fail at its manifest, because the collection removed them; run the collection when
no push is in progress, and push again what failed.

Both operations need the admin role; `registry-list` needs a reader. The hooks behind them reach
the registry's Unix socket on each node as members of the group `k8s-registry`.

## Give the registry a disk of its own

The registry keeps its images on VAR by default. A `Volume` mounted at `/var/lib/k8s-registry`
gives it a disk of its own, in the file of each serving node:

```yaml title="nodes/cp1.yaml"
apiVersion: storage.chalkos.dev/v1alpha1
kind: Volume
metadata: {name: registry}
spec:
  disk: {model: "Samsung SSD 870*", type: ssd}
  format: xfs
  mountPoint: /var/lib/k8s-registry
```

The registry starts after the mount, and systemd gives the mounted file system to the registry's
user. A volume added later restarts the registry, which then stores on the volume; images pushed
before stay hidden on VAR below the mount, so push them again. When the volume's disk is missing,
the registry does not start on that node, and containerd moves on to the next endpoint.

## Add or remove a serving node

A change of the control planes changes `endpoints`, and every node needs the new document. To add a
control plane, add its address to `endpoints`, apply the config to every installed node, install
the new node and push every image again, so the new endpoint holds them. To remove one, take it out
of the cluster, then take its address out of `endpoints` and apply the config to the remaining
nodes; until then containerd passes over the missing endpoint.

To turn the cluster registry off, delete the `ClusterRegistry` document and apply the config to
every node. Each node stops the registry, closes its port and drops the endpoints from containerd's
hosts. The images stay in `/var/lib/k8s-registry`.

## Limits

- Nothing copies images between the endpoints; each push and deletion goes to every endpoint.
- containerd mirrors per host, so every image of a mirrored host is looked for in the cluster
  registry first.
- An endpoint is a node's static address, which its node certificate names, so a VIP cannot be one.
- chalkd does not pull OS images from the cluster registry.

## If something goes wrong

- The registry does not run on a node that should serve it. `chalkctl logs <node> --unit
  k8s-registry.service` shows its journal. A unit skipped on
  `ConditionPathExists=/run/chalkos/outputs/k8s-registry/registry.env` means none of the node's
  static addresses is in `endpoints`.
- The workstation cannot reach the port. `chalkctl node diag <node> nft-ruleset` shows the table
  `inet k8s-registry`, which opens it; a network firewall in front of the nodes must let TCP to the
  port through.
- Pods stay in `ErrImagePull`. `chalkctl k8s registry-list` shows whether the endpoints hold the
  image under the reference the pod names, and `chalkctl logs <node> --unit containerd.service` the
  URLs containerd tried.
