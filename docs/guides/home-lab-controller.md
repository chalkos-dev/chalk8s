---
title: "Manage the lab from inside it"
description: "Run the chalkos controller in the home lab's own Kubernetes cluster, hand it the lab and the router, change and upgrade them through Kubernetes objects, keep a way in for when the lab is down, and bring them back to chalkctl"
---

# Manage the lab from inside it

This guide moves the management of the [home lab](home-lab.md) into the lab itself. Until now,
chalkctl on your workstation runs both clusters from the files in `homelab`: `edge`, the router,
and `lab`, the three Kubernetes nodes. Here you install the
[chalkos controller](https://controller.chalkos.dev/) in the lab's Kubernetes cluster and hand it
both clusters with `chalkctl cluster import`. From then on you change them by editing Kubernetes
objects, and the controller delivers the config and rolls out new images. You turn the router's
NAT64 back on that way, upgrade the nodes and the router, reach the router with chalkctl while the
lab is down, and finally bring both clusters back to chalkctl with `chalkctl cluster export`.

Plan two hours, most of it for the image builds and the node upgrades.

## What changes

The controller runs as one pod in the lab. It reaches every node's chalkd at the node's own
address on port 50000, as chalkctl does, and the router's chalkd at the router's first fabric
address. It reads the OS images from the lab's cluster registry, which serves the router too.

```mermaid
flowchart TB
    ws["workstation: kubectl, chalkctl"]
    router["router: chalkd on fdc8:a1b2:c3d4:1::1"]
    subgraph lab["Kubernetes cluster lab"]
        ctrl["chalkos-controller pod"]
        reg["cluster registry on each control plane, port 5000"]
        node1["node1, node2, node3: chalkd on fdc8:a1b2:c3d4:ff::1x"]
    end
    ws -.->|WireGuard, kubectl to the API's VIP| lab
    ctrl -->|chalkd, port 50000| node1
    ctrl -->|chalkd, port 50000, on the fabric| router
    node1 -->|OS images| reg
    router -->|OS images, with edge's CA| reg
```

Three things in the files change before the import, and you make each edit yourself: chalkctl
changes no address or image reference on its own.

- The controller cannot read an image directory on your workstation, so both clusters name their
  OS image by its digest in the cluster registry.
- The router's address in `chalkos.yaml`, `192.168.246.2`, is on the WAN network, which pods do
  not reach. It becomes the router's fabric address, `fdc8:a1b2:c3d4:1::1`.
- The router's firewall accepts chalkd's port on the fabric too.

## Before you begin

- You have a running lab from [Build a home lab](home-lab.md), with three nodes, in its variant
  without internet access: [Run the home lab without internet access](home-lab-air-gap.md). The
  router runs no NAT64, and the control planes serve the cluster registry with the cluster's
  container images.
- The workstation has the names `node1` to `node3` in `/etc/hosts`, from
  [Push the images to the cluster registry](home-lab-air-gap.md#push-the-images-to-the-cluster-registry),
  and its WireGuard tunnel to the router is up.
- You run every command in `homelab`, in the flake's shell, with the contexts `edge` and `lab` of
  [Generate the lab's secrets](home-lab.md#generate-the-labs-secrets).
- You have an admin kubeconfig, as [Bring the cluster up](home-lab.md#bring-the-cluster-up)
  writes it. It is valid for 8 hours; write a new one with
  `chalkctl k8s kubeconfig -c lab --overwrite`.

Both clusters run from the files, and the lab reaches no internet:

```console
$ chalkctl status -c edge
CLUSTER  FLAVOR  NODE    IMAGE                              BOOT     CONFIG          FENCE   PROBLEMS
edge     router  router  2faab9d7e929 (892dd382e1c3-dirty)  healthy  cluster files'  -       0
$ chalkctl status -c lab
CLUSTER  FLAVOR  NODE   IMAGE                              BOOT     CONFIG          FENCE  PROBLEMS
lab      k8s     node1  15c230ba420e (892dd382e1c3-dirty)  healthy  cluster files'  lab/2  0
lab      k8s     node2  15c230ba420e (892dd382e1c3-dirty)  healthy  cluster files'  lab/2  0
lab      k8s     node3  15c230ba420e (892dd382e1c3-dirty)  healthy  cluster files'  lab/2  0
$ chalkctl node diag node1 -c lab tcp-connect address=64:ff9b::101:101 port=443
no connection to 64:ff9b::101:101 port 443: network is unreachable
chalkctl: tcp-connect exited with status 1
```

## Push the OS images to the cluster registry

chalkd and the controller read an OS image from a registry by its reference. Write each image as
an OCI layout below `images/`, which `.gitignore` keeps out of git:

```console
$ chalkbuild oci images/router-metal images/oci/router-metal
wrote images/oci/router-metal, manifest sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2
$ chalkbuild oci images/node-metal images/oci/node-metal
wrote images/oci/node-metal, manifest sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6
```

Push both layouts to every control plane with an admin client file, under a canonical name in
`ghcr.io`. The lab never pulls that name from ghcr.io: a `Mirror`, below, sends every pull of
`ghcr.io` to the cluster registry. Replace `alice` with a name of your own. chalkbuild takes the
endpoints' addresses in brackets:

```console
$ chalkctl client new -c lab --name push --role admin --ttl 8h --out admin.json
wrote admin.json for push with the admin role; its certificate expires on 2026-12-11
$ for image in router-metal node-metal; do
    for endpoint in fdc8:a1b2:c3d4:ff::11 fdc8:a1b2:c3d4:ff::12 fdc8:a1b2:c3d4:ff::13; do
      chalkbuild push --client-file admin.json images/oci/$image "[$endpoint]:5000/ghcr.io/alice/$image:1"
    done
  done
[fdc8:a1b2:c3d4:ff::11]:5000/ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2
[fdc8:a1b2:c3d4:ff::12]:5000/ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2
[fdc8:a1b2:c3d4:ff::13]:5000/ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2
[fdc8:a1b2:c3d4:ff::11]:5000/ghcr.io/alice/node-metal@sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6
[fdc8:a1b2:c3d4:ff::12]:5000/ghcr.io/alice/node-metal@sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6
[fdc8:a1b2:c3d4:ff::13]:5000/ghcr.io/alice/node-metal@sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6
```

`admin.json` holds an admin key, and the example's `.gitignore` keeps it out of git.
[Serve the cluster's OS images](../k8s/cluster-registry.md#serve-the-clusters-os-images) explains
the commands.

## Edit the files

### Pull the OS images from the cluster registry

Write `cluster/os-images.yaml` for the nodes. Its `Mirror` sends `ghcr.io` to the three
endpoints, and a `Registry` per endpoint verifies it by the cluster CA and presents the node's own
certificate:

```yaml title="cluster/os-images.yaml"
# The nodes pull their OS images from the cluster registry: ghcr.io goes to the control planes,
# which they verify by the cluster CA and present their node certificates to.
apiVersion: oci.chalkos.dev/v1alpha1
kind: Mirror
metadata: {name: ghcr}
spec:
  registry: ghcr.io
  endpoints:
    - https://[fdc8:a1b2:c3d4:ff::11]:5000/v2/ghcr.io
    - https://[fdc8:a1b2:c3d4:ff::12]:5000/v2/ghcr.io
    - https://[fdc8:a1b2:c3d4:ff::13]:5000/v2/ghcr.io
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: node1}
spec: {host: "[fdc8:a1b2:c3d4:ff::11]:5000", ca: cluster, clientCertificate: cluster}
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: node2}
spec: {host: "[fdc8:a1b2:c3d4:ff::12]:5000", ca: cluster, clientCertificate: cluster}
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: node3}
spec: {host: "[fdc8:a1b2:c3d4:ff::13]:5000", ca: cluster, clientCertificate: cluster}
```

The router belongs to the cluster `edge`, whose node certificates come from edge's CA. It verifies
the lab's registry by the lab's CA, and the registry lets it read once the lab lists edge's CA in
`readerCAs`. Write `router/os-images.yaml` with the same `Mirror` and an empty `ca` in each
`Registry`:

```yaml title="router/os-images.yaml"
# The router pulls its OS image from the lab's cluster registry: ghcr.io goes to the lab's
# control planes. The router verifies them by the lab's CA, which each Registry holds, and presents
# its own node certificate, which the lab's registry accepts once readerCAs lists edge's CA.
apiVersion: oci.chalkos.dev/v1alpha1
kind: Mirror
metadata: {name: ghcr}
spec:
  registry: ghcr.io
  endpoints:
    - https://[fdc8:a1b2:c3d4:ff::11]:5000/v2/ghcr.io
    - https://[fdc8:a1b2:c3d4:ff::12]:5000/v2/ghcr.io
    - https://[fdc8:a1b2:c3d4:ff::13]:5000/v2/ghcr.io
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: lab-node1}
spec:
  host: "[fdc8:a1b2:c3d4:ff::11]:5000"
  ca: ""
  clientCertificate: cluster
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: lab-node2}
spec:
  host: "[fdc8:a1b2:c3d4:ff::12]:5000"
  ca: ""
  clientCertificate: cluster
---
apiVersion: oci.chalkos.dev/v1alpha1
kind: Registry
metadata: {name: lab-node3}
spec:
  host: "[fdc8:a1b2:c3d4:ff::13]:5000"
  ca: ""
  clientCertificate: cluster
```

`chalkctl context show --ca` prints the cluster CA of a context's client. Fill in the lab's CA in
the router's file, and add edge's CA to the `ClusterRegistry` of `cluster/air-gapped.yaml`:

```sh
chalkctl context show lab --ca > lab-ca.pem
chalkctl context show edge --ca > edge-ca.pem
yq -i 'with(select(.kind == "Registry").spec.ca; . = load_str("lab-ca.pem") | . style="literal")' router/os-images.yaml
yq -i 'with(select(.kind == "ClusterRegistry").spec; .readerCAs = [load_str("edge-ca.pem")])' cluster/air-gapped.yaml
```

A CA copied this way follows no rotation:
[Let another cluster read the images](../k8s/cluster-registry.md#let-another-cluster-read-the-images)
says what to do when either CA rotates.

### Give the router an address the pods reach

chalkctl reaches the router at `192.168.246.2`, its address on the WAN network. The lab's pods
reach only the fabric, so the controller needs the router's fabric address, `fdc8:a1b2:c3d4:1::1`.
The workstation reaches that address through the tunnel too. The router's firewall accepts
chalkd's port only on the interfaces of `spec.management.interfaces`; add `fabric` to them in
`router/router.yaml`. Keep `wan`: it is a way in when the tunnel is down.

### Name the images and the new files

In `chalkos.yaml`, name each image by the digest that `chalkbuild push` printed, add the two new
files, and give the router its fabric address:

```diff title="chalkos.yaml"
   images:
     # nix build .#router-metal -o images/router-metal puts the image here.
-    router-metal: {source: {directory: images/router-metal}}
+    router-metal: {source: {oci: "ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2"}}
 …
   files:
     - router/router.yaml
     - router/secrets.yaml
+    - router/os-images.yaml
 …
   machines:
-    router: {address: 192.168.246.2}
+    router: {address: "fdc8:a1b2:c3d4:1::1"}
 …
   images:
     # nix build .#node-metal -o images/node-metal puts the image here.
-    node-metal: {source: {directory: images/node-metal}}
+    node-metal: {source: {oci: "ghcr.io/alice/node-metal@sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6"}}
 …
     - bgp/secrets.yaml
+    - cluster/os-images.yaml
```

```diff title="router/router.yaml"
 kind: Router
 metadata: {name: router}
 spec:
-  management: {interfaces: [wan, wg0]}
+  management: {interfaces: [wan, wg0, fabric]}
```

### Deliver the edits

Deliver the lab first. The router can read its image only once the lab's registry lists edge's
CA, so `chalkctl validate -c edge` fails until then with
`DENIED: reading the registry needs a certificate of the cluster CA, … or of a reader CA`:

```console
$ chalkctl validate -c lab
node1: valid for the image node-metal at ghcr.io/alice/node-metal@sha256:babe6c8a2654c8734e82eebdbc0dd2d3cb23dfae12a7cb8dc07eafed7c18fbd6 (node-metal on metal, root hash 15c230ba420e), config b16e156b901fc2112a4142148fcc9c118cfa300c03564bc5cc22515feda75669
…
$ chalkctl config apply -c lab
cluster: health OK
plan: k8s/plan on node1 (running image), descriptor sha256:7e5a47dd67f2…
cluster: settle 1m: OK
node1: config 4 added, 0 removed, 1 changed
restarted k8s-registry-credentials.service
restarted k8s-registry-mirrors.service
restarted k8s-registry.service
restarted kubelet.service
node1 runs config b16e156b901fc2112a4142148fcc9c118cfa300c03564bc5cc22515feda75669
…
node3: delivered gate components-current on node3: OK "its components are current"
cluster: settle 1m: OK
$ chalkctl validate -c edge
router: valid for the image router-metal at ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2 (router-metal on metal, root hash 2faab9d7e929), config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b
```

The image references change no root hash, so neither cluster reboots. The files now give the
router its new address, which it accepts chalkd on only once the delivery is in. Deliver its config
over the old address, on trial, and confirm the trial over the new one:

```console
$ chalkctl config apply router -c edge --address 192.168.246.2 --try 5m --no-confirm
cluster: health OK
cluster: settle 30s: OK
router: config 4 added, 0 removed, 1 changed
router: delivering config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b on trial until 2026-12-10T21:36:07Z
router runs config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b on trial; it rolls back to config 183a347473c336f7cd7f65e1ddd53ddfd7c310652265397ff1a7e9808a3b7ef7 by itself unless confirmed within 5m0s
chalkctl config confirm router keeps it; chalkctl config rollback router rolls it back now
cluster: settle 30s: OK
$ chalkctl config confirm router -c edge
router: waiting for a new connection and the node's health to confirm config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b
router keeps config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b: the trial is confirmed
```

When the confirmation cannot reach `fdc8:a1b2:c3d4:1::1`, the router rolls back after five
minutes, and the files still name the new address: run `config apply` again with `--address`.

## Install the controller

The controller's release publishes `install.yaml`, which installs the controller in the namespace
`chalkos-system` and names its image by tag and digest. Download it, and copy that image and
busybox, which the checks below run, into the cluster registry, as
[Copy the container images](home-lab-air-gap.md#copy-the-container-images) and
[Push the images to the cluster registry](home-lab-air-gap.md#push-the-images-to-the-cluster-registry)
do for the cluster's images:

```sh
curl -fsSLO https://github.com/chalkos-dev/chalkos-controller/releases/download/v0.6.1/install.yaml
refs="$(yq 'select(.kind == "Deployment") | .spec.template.spec.containers[].image' install.yaml)
docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"
for ref in $refs; do
  name="${ref%%@*}"
  rm -rf "images/containers/$name" && mkdir -p "images/containers/$name"
  skopeo copy --policy policy.json --all --preserve-digests "docker://${name%:*}@${ref#*@}" "dir:images/containers/$name"
  for node in node1 node2 node3; do
    skopeo copy --policy policy.json --all --preserve-digests --dest-cert-dir registry-certs \
      "dir:images/containers/$name" "docker://$node:5000/$name"
  done
done
```

`registry-certs` holds the admin certificate of the air-gapped lab's pushes. It expires after
8 hours; issue it again as that guide does. `chalkctl k8s registry-list -c lab` then lists the
controller's image on every node:

```console
$ chalkctl k8s registry-list -c lab | grep -E 'NODE|chalkos-controller|busybox'
NODE             REPOSITORY                                       TAG                  DIGEST
node1            docker.io/library/busybox                        1.37                 sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec
node1            ghcr.io/chalkos-dev/chalkos-controller           v0.6.1               sha256:8b7e202c66f1907a356ef03faa1c34fcf82db1c24a9aad607d7380bb77cf9fcf
…
```

Apply `install.yaml`. containerd mirrors `ghcr.io` to the cluster registry, so the pod pulls the
image by its digest from there:

```console
$ kubectl apply -f install.yaml
namespace/chalkos-system created
customresourcedefinition.apiextensions.k8s.io/clusters.fleet.chalkos.dev created
…
deployment.apps/chalkos-controller created
validatingadmissionpolicy.admissionregistration.k8s.io/operations.fleet.chalkos.dev created
validatingadmissionpolicybinding.admissionregistration.k8s.io/operations.fleet.chalkos.dev created
$ kubectl -n chalkos-system rollout status deployment/chalkos-controller
Waiting for deployment "chalkos-controller" rollout to finish: 0 of 1 updated replicas are available...
deployment "chalkos-controller" successfully rolled out
$ kubectl -n chalkos-system get pods -o wide
NAME                                  READY   STATUS    RESTARTS   AGE   IP                 NODE    NOMINATED NODE   READINESS GATES
chalkos-controller-76f854b469-rrmq2   1/1     Running   0          12s   fd00:10:244:3::2   node3   <none>           <none>
```

The controller's [Install](https://controller.chalkos.dev/get-started/install/) page installs it
with Helm instead, and
[Install in an air gap](https://controller.chalkos.dev/get-started/install/#install-in-an-air-gap)
serves the chart from the cluster registry too.

Create the namespace that will hold the clusters' objects:

```sh
kubectl create namespace chalkos
```

## Check the path from a pod

The controller reaches chalkd from a pod. Check that path before the import, from a busybox pod
to the router and each node. busybox's `wget` starts a TLS handshake, and chalkd refuses it with
an alert, which shows that its answer came back:

```console
$ for address in fdc8:a1b2:c3d4:1::1 fdc8:a1b2:c3d4:ff::11 fdc8:a1b2:c3d4:ff::12 fdc8:a1b2:c3d4:ff::13; do
    echo "$address:"
    kubectl -n chalkos run probe --quiet --rm -i --restart=Never \
      --image=docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec -- \
      wget -T 5 --no-check-certificate -O /dev/null "https://[$address]:50000/" 2>&1 | grep -E 'TLS|timed out'
  done
fdc8:a1b2:c3d4:1::1:
wget: got bad TLS record (len:7) while expecting handshake record
fdc8:a1b2:c3d4:ff::11:
wget: got bad TLS record (len:7) while expecting handshake record
fdc8:a1b2:c3d4:ff::12:
wget: got bad TLS record (len:7) while expecting handshake record
fdc8:a1b2:c3d4:ff::13:
wget: got bad TLS record (len:7) while expecting handshake record
```

`wget: download timed out` in place of the alert means that the packets or the answers do not come
through: check the router's `management.interfaces`, and the routes as
[Networking](../how-it-works/networking.md) describes them. A check that only opens a connection,
such as `nc`, is not enough: the handshake can pass while the answers take another path.

## Import the clusters

`chalkctl cluster import` creates a cluster's objects in a namespace: the `Cluster`, paused, its
`MachinePool`, a `MachineConfig` for each config file, a `Secret` with the secrets file, and a
`Secret` with the values of each config file's `Secret` documents. It waits until the controller
has read every node and found it running the image and config the objects give it, then unpauses
the `Cluster` and records the handover in `runs/<cluster>.json`. `--to` names the kubeconfig's
context and the namespace.

Import `lab` first: it proves that the controller works before the router depends on it.

```console
$ chalkctl cluster import -c lab --to kubernetes://admin@lab/chalkos
read cluster lab of /home/alice/homelab/chalkos.yaml: 1 pool, 3 machines, 9 MachineConfigs, image node-metal
run record /home/alice/homelab/runs/lab.json: no unfinished run (last: deliver lab-20261210-4, Succeeded)
created in namespace chalkos of context admin@lab:
  Secret lab-secrets             secrets store, store version 3, trust generation 1
  Secret lab-bgp-secrets-values  1 value
  MachineConfigs                 lab-cluster-cluster, lab-cluster-endpoints, lab-bgp-fabric, lab-bgp-secrets, lab-cluster-os-images, lab-cluster-air-gapped, lab-nodes-node1, lab-nodes-node2, lab-nodes-node3
  Cluster lab (paused)           1 MachinePool, 0 Machines of their own
waiting for the controller to read the nodes (timeout 10m)
  node1  the controller to read the Machine
  node2  no Machine yet
  node3  no Machine yet
  node1  name ✓  image 15c230ba… ✓  config b16e156b… = desired  trust 1  UpToDate
  node2  name ✓  image 15c230ba… ✓  config 7b244f61… = desired  trust 1  UpToDate
  node3  name ✓  image 15c230ba… ✓  config 47fa5f2c… = desired  trust 1  UpToDate
no drift: unpaused Cluster lab
handover: /home/alice/homelab/runs/lab.json records that the controller at kubernetes://admin@lab/chalkos runs cluster lab;
  chalkctl refuses to run it from these files
the files are as they were. The secrets file stays a copy of the secrets at store version 3: the controller
  rotates the cluster's secrets in the Secret lab-secrets from now on
/home/alice/homelab/runs/lab.outputs.json tracks 1 output (k8s/kubeconfig); the controller does not know them: refresh them with chalkctl after a rotation, or run them as Operations
$ chalkctl cluster import -c edge --to kubernetes://admin@lab/chalkos
read cluster edge of /home/alice/homelab/chalkos.yaml: 1 pool, 1 machine, 3 MachineConfigs, image router-metal
…
  router  name ✓  image 2faab9d7… ✓  config fd2b8464… = desired  trust 1  UpToDate
no drift: unpaused Cluster edge
…
```

Both clusters and their machines show in the namespace:

```console
$ kubectl -n chalkos get clusters,machines
NAME                             FLAVOR   READY   PAUSED   RUN   AGE
cluster.fleet.chalkos.dev/edge   router   True    false          4s
cluster.fleet.chalkos.dev/lab    k8s      True    false          7s

NAME                               CLUSTER   POOL   ADDRESS                 PHASE     UP-TO-DATE   AGE
machine.fleet.chalkos.dev/node1    lab       lab    fdc8:a1b2:c3d4:ff::11   Running   True         7s
machine.fleet.chalkos.dev/node2    lab       lab    fdc8:a1b2:c3d4:ff::12   Running   True         7s
machine.fleet.chalkos.dev/node3    lab       lab    fdc8:a1b2:c3d4:ff::13   Running   True         7s
machine.fleet.chalkos.dev/router   edge      edge   fdc8:a1b2:c3d4:1::1     Running   True         4s
```

When a node is not read within ten minutes, import deletes what it created and names the nodes:
[The import times out](#the-import-times-out) covers it.

From now on chalkctl refuses to change either cluster from the files. Commands that only read
them, such as `status`, warn and go on:

```console
$ chalkctl config apply -c edge
chalkctl: warning: cluster edge is run by the chalkos controller at kubernetes://admin@lab/chalkos; these files and the secrets file are a copy as of the import
chalkctl: cluster edge is run by the chalkos controller at kubernetes://admin@lab/chalkos since 2026-12-10 22:32 (chalkctl cluster import). Change its objects there, or bring it back with chalkctl cluster export. To act anyway, as when that cluster is down, pass --take-over
```

## Turn the NAT64 on through the controller

The router runs without its NAT64, so a pod reaches nothing outside the lab:

```console
$ kubectl -n chalkos run before --quiet --rm -i --restart=Never \
    --image=docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec -- \
    wget -T 10 -O /dev/null http://[64:ff9b::101:101]/
Connecting to [64:ff9b::101:101] ([64:ff9b::101:101]:80)
wget: can't connect to remote host: Network is unreachable
```

The import turned each file of `edge` into a `MachineConfig`, and the `Cluster` names them in
`configs`:

```console
$ kubectl -n chalkos get cluster edge -o yaml | yq .spec
configs:
  - name: edge-router-router
  - name: edge-router-secrets
  - name: edge-router-os-images
flavor: router
images:
  router-metal:
    source:
      oci: ghcr.io/alice/router-metal@sha256:93ddcc5ac4a374f1cb1120327f81933fb5b26cb85266fed4d28f24f3219c6bd2
paused: false
secrets:
  secretRef:
    name: edge-secrets
```

The NAT64 lives in `router/nat64.yaml`, which the air-gapped lab left out. Write a
`MachineConfig` with its document, under the name the import would give that file:

```yaml title="edge-nat64.yaml"
apiVersion: fleet.chalkos.dev/v1alpha1
kind: MachineConfig
metadata: {name: edge-router-nat64, namespace: chalkos}
spec:
  documents:
    - apiVersion: router.chalkos.dev/v1alpha1
      kind: NAT64
      metadata: {name: nat64}
      spec: {prefix: "64:ff9b::/96"}
```

Create it, and add it to the `Cluster`'s `configs`:

```console
$ kubectl apply -f edge-nat64.yaml
machineconfig.fleet.chalkos.dev/edge-router-nat64 created
$ kubectl -n chalkos patch cluster edge --type json \
    -p '[{"op": "add", "path": "/spec/configs/-", "value": {"name": "edge-router-nat64"}}]'
cluster.fleet.chalkos.dev/edge patched
```

The change of the `Cluster` starts a run at once. Watch it in a second terminal, with
`kubectl -n chalkos get cluster edge -w`:

```text
NAME   FLAVOR   READY   PAUSED   RUN       AGE
edge   router   True    false              26s
edge   router   True    false    Running   27s
edge   router   True    false    Running   58s
```

The router's new config sets its WireGuard interface up again, which drops the workstation's
connections through the tunnel for a moment, so the watch may end with
`http2: client connection lost`. Start it again. The run delivers the config on trial, as
`chalkctl config apply --try` does, and confirms it once the router answers with its health; it
took 72 seconds here, 60 of them for the settle before and after the delivery:

```console
$ kubectl -n chalkos get cluster edge
NAME   FLAVOR   READY   PAUSED   RUN         AGE
edge   router   True    false    Succeeded   10m
$ kubectl events -n chalkos --for cluster.fleet.chalkos.dev/edge
LAST SEEN   TYPE     REASON         OBJECT         MESSAGE
10m         Normal   RunStarted     Cluster/edge   deliver of 1 nodes
9m10s       Normal   RunSucceeded   Cluster/edge   run edge-20261210-3 succeeded
$ kubectl -n chalkos-system logs deploy/chalkos-controller | grep chalkos/edge | jq -r '[.ts, .msg] | @tsv'
2026-12-10T21:33:07Z	cluster: health OK
2026-12-10T21:33:07Z	router accepted fence edge/2 from chalkctl/alice@workstation#7f28 at 21:31:48; this run takes edge/3
2026-12-10T21:33:37Z	cluster: settle 30s: OK
2026-12-10T21:33:38Z	router: config 1 added, 0 removed, 0 changed
2026-12-10T21:33:38Z	router: delivering config bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6 on trial until 2026-12-10T21:43:38Z
2026-12-10T21:33:39Z	router runs config bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6 on trial; it rolls back to config fd2b84641f9949d5dcc188714e1b020e023a3e17c24f4906f9ec67468f58630b by itself unless confirmed within 10m0s
2026-12-10T21:33:39Z	router: waiting for a new connection and the node's health to confirm config bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6
2026-12-10T21:33:39Z	router keeps config bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6: the trial is confirmed
2026-12-10T21:34:18Z	cluster: settle 30s: OK
```

`kubectl -n chalkos get cluster edge -o yaml | yq .status.run` holds the run's record, the same
record chalkctl keeps in `runs/`. The pods now reach the internet through the NAT64; the
`403 Forbidden` is the answer of `1.1.1.1` to a request without a name:

```console
$ kubectl -n chalkos run after --quiet --rm -i --restart=Never \
    --image=docker.io/library/busybox:1.37@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec -- \
    wget -T 10 -S -O /dev/null http://[64:ff9b::101:101]/ 2>&1 | head -2
Connecting to [64:ff9b::101:101] ([64:ff9b::101:101]:80)
  HTTP/1.1 403 Forbidden
$ chalkctl status router -c edge | sed -n '/^nat64/,/^certificates/p'
chalkctl: warning: cluster edge is run by the chalkos controller at kubernetes://admin@lab/chalkos; these files and the secrets file are a copy as of the import
nat64:
  NAME   SESSIONS  BINDINGS  TCP   UDP   ICMP
  nat64  1         1         4535  4535  4535
certificates:
```

Other changes go the same way: `kubectl -n chalkos edit machineconfig <name>` changes a file's
documents, and the controller delivers the change to the nodes that get it. The files in
`homelab` no longer follow: `chalkos.yaml` still leaves `router/nat64.yaml` out.
[Go back to chalkctl](#go-back-to-chalkctl) writes the controller's objects back into files.

## Upgrade through the controller

An upgrade is a new digest in the `Cluster`'s `spec.images`. The controller rolls it out as
`chalkctl upgrade` does: one node at a time, each drained, rebooted into the new image, found
healthy and uncordoned.

### Build and push new images

New images come from a newer chalkos-k8s release, as
[Change things later](home-lab.md#change-things-later) builds them, or from a change of your own.
Here a module that every image of `mkImages` gets adds a file to `/etc`, a stand-in for such a
change:

```diff title="flake.nix"
       images = chalkos.lib.mkImages {
         # The commit the images are built from, which chalkctl shows beside an image's root hash.
         revision = self.rev or self.dirtyRev or null;
+        # A module that every image of the lab gets: a stand-in for a change that alters the
+        # images, such as a newer chalkos-k8s release.
+        modules = [ { environment.etc."homelab-release".text = "2\n"; } ];
```

A new commit alone changes no root hash: the revision goes into the image's metadata, not into
its store. Build both images, write their layouts, and push them under a new tag:

```console
$ git commit -am "images: release 2"
$ nix build .#router-metal -o images/router-metal
$ nix build .#node-metal -o images/node-metal
$ jq -r .rootHash images/router-metal/metadata.json images/node-metal/metadata.json
e3741dc79761506369012f6da48196ef4624c9ead6fbeb983db90473b324c4a8
96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2
$ chalkbuild oci images/router-metal images/oci/router-metal-2
wrote images/oci/router-metal-2, manifest sha256:bdde3785657e086cb2f140fecd0564ba4ac5806d916164c25eee6851cf1217c8
$ chalkbuild oci images/node-metal images/oci/node-metal-2
wrote images/oci/node-metal-2, manifest sha256:686980e907976189039801cac58028ac5c00bd67463c7a8c946318090588708e
$ chalkctl client new -c lab --name push --role admin --ttl 8h --out admin.json --overwrite
wrote admin.json for push with the admin role; its certificate expires on 2026-12-11
$ for image in router-metal node-metal; do
    for endpoint in fdc8:a1b2:c3d4:ff::11 fdc8:a1b2:c3d4:ff::12 fdc8:a1b2:c3d4:ff::13; do
      chalkbuild push --client-file admin.json images/oci/$image-2 "[$endpoint]:5000/ghcr.io/alice/$image:2"
    done
  done
[fdc8:a1b2:c3d4:ff::11]:5000/ghcr.io/alice/router-metal@sha256:bdde3785657e086cb2f140fecd0564ba4ac5806d916164c25eee6851cf1217c8
…
[fdc8:a1b2:c3d4:ff::13]:5000/ghcr.io/alice/node-metal@sha256:686980e907976189039801cac58028ac5c00bd67463c7a8c946318090588708e
```

`admin.json` from [Push the OS images to the cluster registry](#push-the-os-images-to-the-cluster-registry)
expired 8 hours after it was issued, so the push issues a new one first. chalkctl refuses to
replace an existing `--out` file unless you pass `--overwrite`.

### Upgrade the nodes

Put the node image's new digest into the `Cluster` `lab`:

```console
$ kubectl -n chalkos patch cluster lab --type merge \
    -p '{"spec": {"images": {"node-metal": {"source": {"oci": "ghcr.io/alice/node-metal@sha256:686980e907976189039801cac58028ac5c00bd67463c7a8c946318090588708e"}}}}}'
cluster.fleet.chalkos.dev/lab patched
```

`kubectl -n chalkos get machines -w` shows each node turn `Updating` in its turn. The controller
runs in the cluster it upgrades, and keeps working through it:

- The API server stays up throughout: two of the three etcd members are enough, and the VIP moves
  before a node reboots. Polled from the workstation once a second, `/readyz` failed once in
  13 minutes, when the VIP moved.
- The drain before a node's reboot evicts the controller's pod when it runs on that node. The run
  stops at a safe point, the Deployment starts a pod on another node, and that pod takes the
  leader lease and resumes the run, skipping the nodes it finished.

The run took 13 minutes for the three nodes here. Its events show the eviction, which came with
node3's drain:

```console
$ kubectl events -n chalkos --for cluster.fleet.chalkos.dev/lab
LAST SEEN   TYPE     REASON         OBJECT        MESSAGE
20m         Normal   RunStarted     Cluster/lab   upgrade of 3 nodes
12m         Normal   RunStopped     Cluster/lab   run lab-20261210-5 stopped at a safe point (requested)
12m         Normal   RunResumed     Cluster/lab   resuming run lab-20261210-5 (upgrade) of 3 nodes, 2 done
7m46s       Normal   RunSucceeded   Cluster/lab   run lab-20261210-5 succeeded
$ kubectl -n chalkos-system logs deploy/chalkos-controller | grep -E 'lease|chalkos/lab' | jq -r '[.ts, .msg] | @tsv'
2026-12-10T21:55:22Z	Attempting to acquire leader lease...
2026-12-10T21:55:39Z	Successfully acquired lease
2026-12-10T21:55:42Z	cluster: health OK
2026-12-10T21:55:42Z	plan: k8s/plan on node1 (running image), descriptor sha256:7e5a47dd67f2…
2026-12-10T21:55:43Z	node1: finished before the run was resumed; settled around only if changed again
…
2026-12-10T21:56:48Z	node3: beforeReboot gate etcd-quorum on node1: OK "without node3 etcd has 2 healthy voters of 3"
2026-12-10T21:56:54Z	node3: beforeReboot action drain on node1: OK "cordoned, evicted 1 pod, kept 6"
2026-12-10T21:56:54Z	node3: beforeReboot action vip-release on node3: OK "released the VIPs"
2026-12-10T21:56:54Z	node3: activated 96ce47af774b (892dd382e1c3-dirty), which boots next as chalkos_2+3.efi
2026-12-10T21:56:54Z	node3: rebooting into 96ce47af774b (892dd382e1c3-dirty)
…
2026-12-10T21:58:52Z	node3: runs 96ce47af774b (892dd382e1c3-dirty), found healthy
2026-12-10T21:58:53Z	node3: afterReboot action uncordon on node1: OK "uncordoned"
2026-12-10T22:00:01Z	cluster: settle 1m: OK
2026-12-10T22:00:01Z	upgraded 3 nodes to 96ce47af774b (892dd382e1c3-dirty)
$ kubectl -n chalkos get machines -o custom-columns=NAME:.metadata.name,PHASE:.status.phase,ROOT:.status.os.rootHash,DESIRED:.status.os.desiredRootHash
NAME     PHASE     ROOT                                                               DESIRED
node1    Running   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2
node2    Running   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2
node3    Running   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2   96ce47af774b9addc34652309187dec833f48ea16a9ae04d0e4195aaf5a2eaf2
router   Running   2faab9d7e929a183f41360fe35fb92bc3e45f6ed89951a0647468e7b37325c9e   2faab9d7e929a183f41360fe35fb92bc3e45f6ed89951a0647468e7b37325c9e
```

### Upgrade the router

Upgrade the router in a run of its own, after the nodes. Put its new digest into the `Cluster`
`edge`:

```console
$ kubectl -n chalkos patch cluster edge --type merge \
    -p '{"spec": {"images": {"router-metal": {"source": {"oci": "ghcr.io/alice/router-metal@sha256:bdde3785657e086cb2f140fecd0564ba4ac5806d916164c25eee6851cf1217c8"}}}}}'
cluster.fleet.chalkos.dev/edge patched
```

No run starts. The lab has one router, and the router flavor refuses to reboot it without leave,
as `chalkctl upgrade` refuses without `--allow-disruption`. The `Cluster`'s `Progressing`
condition says so:

```console
$ kubectl -n chalkos get cluster edge -o jsonpath='{.status.conditions[?(@.type=="Progressing")].message}{"\n"}'
the run failed to start: no other router carries the routes while router reboots; set spec.rollout.allowDisruption on the Cluster, and on a MachinePool of the nodes that sets a rollout, to go ahead; the controller tries again at 2026-12-10T22:13:05Z, or once the Cluster's spec changes
```

While the router reboots, the nodes lose each other, so etcd loses its quorum and the API server
stops answering, the controller's own included. Allow the disruption:

```console
$ kubectl -n chalkos patch cluster edge --type merge -p '{"spec": {"rollout": {"allowDisruption": true}}}'
cluster.fleet.chalkos.dev/edge patched
```

The change of the spec starts the run at once. What happened here:

| Time (UTC) | What happened |
| --- | --- |
| 22:08:14 | The run starts. |
| 22:08:49 | The router has installed the image, announces a graceful shutdown of its BGP sessions, and reboots. |
| 22:08:54 | node1's API server stops answering, as seen from a pod on node1. |
| 22:09:01 | The controller cannot renew its leader lease, and its process exits. The kubelet restarts it in place. |
| 22:09:22 | The API server answers again: about 30 seconds without it inside the lab, 40 from the workstation. |
| 22:09:41 | The restarted controller takes the leader lease and resumes the run. |
| 22:10:13 | The router runs the new image with its six BGP sessions up. |
| 22:10:54 | The run succeeds, after its settle. |

```console
$ kubectl events -n chalkos --for cluster.fleet.chalkos.dev/edge
LAST SEEN   TYPE      REASON         OBJECT         MESSAGE
…
3m4s        Normal    RunStarted     Cluster/edge   upgrade of 1 nodes
3m3s        Warning   RunFailed      Cluster/edge   no other router carries the routes while router reboots; set spec.rollout.allowDisruption on the Cluster, and on a MachinePool of the nodes that sets a rollout, to go ahead
2m55s       Normal    RunStarted     Cluster/edge   upgrade of 1 nodes
86s         Normal    RunResumed     Cluster/edge   resuming run edge-20261210-4 (upgrade) of 1 node, 0 done
14s         Normal    RunSucceeded   Cluster/edge   run edge-20261210-4 succeeded
$ kubectl -n chalkos-system get pods -o wide
NAME                                  READY   STATUS    RESTARTS       AGE   IP                 NODE    NOMINATED NODE   READINESS GATES
chalkos-controller-76f854b469-wld22   1/1     Running   1 (2m8s ago)   15m   fd00:10:244:1::a   node2   <none>           <none>
```

`allowDisruption` stays set, so the next upgrade of the router starts at once. Remove it with
`kubectl -n chalkos patch cluster edge --type json -p '[{"op": "remove", "path": "/spec/rollout"}]'`
to have the controller ask again.

### What depends on what

The lab runs the controller that manages it, so keep these in mind:

- Keep three control planes. With one, the node's own upgrade stops the API server and the
  controller together; they come back after the reboot, but nothing in the lab helps a node that
  does not.
- Name the images by digest, as this guide does, so that every upgrade is one you start.
- Upgrade the router in a step of its own: the lab and the controller stop while it reboots.
- The router reads its OS image from the lab's registry, so a router upgrade needs a running lab.
- Keep `wan` in the router's management interfaces and the tunnel working, and keep current copies
  of the secrets files: [Break glass](#break-glass).

## Break glass

When the lab is down, so are the controller and the `Secret` objects that hold the clusters'
secrets. You reach the router and the nodes with chalkctl as before: the tunnel ends on the
router, and the contexts' client files are as valid as on the day of the import.

### Keep the secrets files current

After the import, `edge.json` and `lab.json` are copies as of that day. The controller keeps the
secrets in the `Secret` objects from then on and writes them when it renews or rotates something,
as the `SecretsSynced` events of the `Cluster`s show. Copy them back into the files after each
such write, so that a command that needs a secrets file has a current one when the lab is down:

```console
$ set -o pipefail; umask 077
$ for cluster in edge lab; do
    kubectl -n chalkos get secret $cluster-secrets -o jsonpath='{.data.secrets\.json}' | base64 -d > $cluster.json.new &&
      jq -e . $cluster.json.new >/dev/null && mv $cluster.json.new $cluster.json
  done
$ ls -l edge.json lab.json
-rw------- 1 alice alice 2633 Dec 10 23:11 edge.json
-rw------- 1 alice alice 7639 Dec 10 23:11 lab.json
```

Each copy goes to a `.new` file first and replaces the old file only if kubectl succeeded and the
copy is valid JSON, so a failed read leaves the old file as it was. `umask 077` creates the new
files with mode 0600. In this lab the copies were the same as the files, since nothing had
rotated.

### Work on the router while the lab is down

Power the three nodes off to take the lab down:

```console
$ for node in node1 node2 node3; do ./vm.sh poweroff $node; done
$ kubectl get nodes --request-timeout 10s
Unable to connect to the server: dial tcp [fdc8:a1b2:c3d4:ff::10]:6443: connect: network is unreachable
```

chalkctl still reads the router, with a warning. `CONFIG differs`, because the files lack the NAT64
that the controller added. `status router` also says it cannot read the router's image: the image
lives in the lab's registry, which is down with the lab.

```console
$ chalkctl status -c edge
chalkctl: warning: cluster edge is run by the chalkos controller at kubernetes://admin@lab/chalkos; these files and the secrets file are a copy as of the import
CLUSTER  FLAVOR  NODE    IMAGE                              BOOT     CONFIG   FENCE   PROBLEMS
edge     router  router  e3741dc79761 (892dd382e1c3-dirty)  healthy  differs  edge/5  1
```

A command that changes the router needs `--take-over`, which lifts the refusal for that command
and says so. The controller is not told, so when its API server answers, pause the `Cluster`
first, as [Working on a cluster with chalkctl](https://controller.chalkos.dev/concepts/pause/#working-on-a-cluster-with-chalkctl)
describes. Reboot the router:

```console
$ chalkctl node reboot router -c edge --take-over --allow-disruption
chalkctl: --take-over: running cluster edge although the chalkos controller at kubernetes://admin@lab/chalkos runs it; the controller is not told, so pause its Cluster first when its API server answers
router: beforeReboot gate peer-carries: disruptive, allowed: "no other router carries the routes while router reboots"
cluster: health OK
chalkctl: router accepted fence edge/5 from controller/chalkos-controller-76f854b469-wld22 at 22:09:42; this run takes edge/6
cluster: settle 30s: OK
…
router: rebooting into e3741dc79761 (892dd382e1c3-dirty)
…
router: runs e3741dc79761 (892dd382e1c3-dirty), found healthy
router: afterReboot action bgp-restore on router: OK "router announces no graceful shutdown"
…
cluster: settle 30s: OK
```

Do not deliver the router's config from these files with `--take-over` unless you mean to: they
lack the NAT64, so the delivery would remove it. Write such a change into the `MachineConfig`s
too, or the controller undoes it once it runs again.

Start the nodes again:

```sh
for node in node1 node2 node3; do ./vm.sh start $node; done
```

The API server answered 35 seconds after the start here, and the controller took its lease about a
minute later. It found every node as its objects want it, and started no run:

```console
$ kubectl -n chalkos get cluster edge -o jsonpath='{.status.conditions[?(@.type=="Progressing")].message}{"\n"}'
every node the controller reaches runs its desired image and config
```

When chalkctl changed the secrets file during the outage, as a renewal of a node's certificate
does, write it back into the `Secret` before you unpause, as
[Working on a cluster with chalkctl](https://controller.chalkos.dev/concepts/pause/#working-on-a-cluster-with-chalkctl)
shows.

## Go back to chalkctl

`chalkctl cluster export` hands a cluster back to chalkctl. It pauses the `Cluster`, waits until
no run is active, and releases it: the controller stops reading the nodes and drops its
finalizers, so deleting the objects later removes no node. Then it writes the cluster's files into
a new directory, each image pinned to the digest the controller resolved. `--plaintext` writes the
secrets file and the values of the `Secret` documents unencrypted, as the lab keeps its files:

```console
$ chalkctl cluster export -c edge --from kubernetes://admin@lab/chalkos --out edge-files --plaintext
paused Cluster edge; no run is active (last: upgrade edge-20261210-4, Succeeded)
released Cluster edge: the controller no longer reads its nodes or removes them
wrote edge-files/chalkos.yaml    Cluster edge, MachinePool edge (1 inline machine), 4 MachineConfigs
wrote edge-files/values.json     2 values of Secret documents, named as file:// sources
wrote edge-files/edge.json       the secrets store, store version 1, trust generation 1
wrote edge-files/runs/edge.json  fence edge/5, handed over from kubernetes://admin@lab/chalkos
image router-metal: ghcr.io/alice/router-metal@sha256:bdde3785657e086cb2f140fecd0564ba4ac5806d916164c25eee6851cf1217c8 (the digest the controller pinned)
warning: edge-files/edge.json and edge-files/values.json hold the cluster's secrets unencrypted; protect them by other means, for example keep them out of version control with a .gitignore entry
the objects stay in namespace chalkos of context admin@lab, released. Delete them with:
  kubectl --context admin@lab -n chalkos delete cluster/edge machinepool/edge machineconfig/edge-router-nat64 machineconfig/edge-router-os-images machineconfig/edge-router-router machineconfig/edge-router-secrets secret/edge-router-secrets-values secret/edge-secrets
$ chalkctl cluster export -c lab --from kubernetes://admin@lab/chalkos --out lab-files --plaintext
paused Cluster lab; no run is active (last: upgrade lab-20261210-5, Succeeded)
released Cluster lab: the controller no longer reads its nodes or removes them
wrote lab-files/chalkos.yaml   Cluster lab, MachinePool lab (3 inline machines), 9 MachineConfigs
wrote lab-files/values.json    1 value of Secret documents, named as file:// sources
wrote lab-files/lab.json       the secrets store, store version 3, trust generation 1
wrote lab-files/runs/lab.json  fence lab/6, handed over from kubernetes://admin@lab/chalkos
…
```

`edge-files/chalkos.yaml` holds the `Cluster`, its pool, and one `MachineConfig` per file, with
the NAT64 among them and `rollout.allowDisruption` still set:

```yaml title="edge-files/chalkos.yaml"
%CHALKOS 1
---
apiVersion: fleet.chalkos.dev/v1alpha1
kind: Cluster
metadata:
  name: edge
spec:
  configs:
    - name: edge-router-router
    - name: edge-router-secrets
    - name: edge-router-os-images
    - name: edge-router-nat64
  flavor: router
  images:
    router-metal:
      source:
        oci: ghcr.io/alice/router-metal@sha256:bdde3785657e086cb2f140fecd0564ba4ac5806d916164c25eee6851cf1217c8
  rollout:
    allowDisruption: true
  secrets:
    file:
      path: edge.json
---
apiVersion: fleet.chalkos.dev/v1alpha1
kind: MachineConfig
metadata:
  name: edge-router-nat64
spec:
  documents:
    - apiVersion: router.chalkos.dev/v1alpha1
      kind: NAT64
      metadata:
        name: nat64
      spec:
        prefix: 64:ff9b::/96
…
```

The example's `.gitignore` keeps `edge.json`, `lab.json` and `runs/` out of git in any directory.
Add the values files:

```sh
echo values.json >> .gitignore
```

Point the contexts at the new directories, and check that the files give every node the config it
runs:

```console
$ chalkctl context set edge --file edge-files
context edge: cluster edge of /home/alice/homelab/edge-files
$ chalkctl context set lab --file lab-files
context lab: cluster lab of /home/alice/homelab/lab-files
$ chalkctl status --context edge
CLUSTER  FLAVOR  NODE    IMAGE                              BOOT     CONFIG          FENCE   PROBLEMS
edge     router  router  e3741dc79761 (892dd382e1c3-dirty)  healthy  cluster files'  edge/6  0
$ chalkctl config apply router --context edge --dry-run
router: config unchanged
router: config bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6 → bb431927d4e9ad894e8ae6211bb51e4f408a82a96c97cbeabb1c55165fbef4f6
  outputs:  none
  effects:  none
  storage:  none
$ chalkctl config apply node1 node2 node3 --context lab --dry-run | grep unchanged
node1: config unchanged
node2: config unchanged
node3: config unchanged
```

`chalkos.yaml` in `homelab` still records the handover in `runs/`, and in that directory it wins
over the current context. Name the context with `--context edge` or `--context lab` there, or run
chalkctl in `edge-files` or `lab-files`, where `-c` is not needed. `chalkctl k8s kubeconfig
--context lab --overwrite` writes a new kubeconfig.

Delete the released objects with the commands that export printed, then the namespace and the
controller:

```console
$ kubectl --context admin@lab -n chalkos delete cluster/edge machinepool/edge machineconfig/edge-router-nat64 machineconfig/edge-router-os-images machineconfig/edge-router-router machineconfig/edge-router-secrets secret/edge-router-secrets-values secret/edge-secrets
cluster.fleet.chalkos.dev "edge" deleted from chalkos namespace
…
$ kubectl --context admin@lab -n chalkos delete cluster/lab machinepool/lab machineconfig/lab-bgp-fabric machineconfig/lab-bgp-secrets machineconfig/lab-cluster-air-gapped machineconfig/lab-cluster-cluster machineconfig/lab-cluster-endpoints machineconfig/lab-cluster-os-images machineconfig/lab-nodes-node1 machineconfig/lab-nodes-node2 machineconfig/lab-nodes-node3 secret/lab-bgp-secrets-values secret/lab-secrets
cluster.fleet.chalkos.dev "lab" deleted from chalkos namespace
…
$ kubectl delete namespace chalkos
namespace "chalkos" deleted
$ kubectl delete -f install.yaml
namespace "chalkos-system" deleted
customresourcedefinition.apiextensions.k8s.io "clusters.fleet.chalkos.dev" deleted
…
```

To hand a cluster back to the controller instead, remove the annotation
`fleet.chalkos.dev/release` from its `Cluster` and unpause it, or import the exported files again
with `chalkctl cluster import -f edge-files --to kubernetes://admin@lab/chalkos`.

## Troubleshooting

### The import times out

Import waits ten minutes for the controller to read every node, then deletes what it created and
names the nodes it did not read. The nodes, the files and the run record stay as they were. Run
the check of [Check the path from a pod](#check-the-path-from-a-pod) for each node it names, and
read the `Machine`'s `Ready` condition:

```sh
kubectl -n chalkos get machine node1 -o jsonpath='{.status.conditions[?(@.type=="Ready")].message}{"\n"}'
```

### A run does not start

The `Cluster`'s `Progressing` condition says why the controller started no run, or why the last
one stopped, and when it tries again. [Runs](https://controller.chalkos.dev/concepts/runs/)
lists the reasons.

### A watch ends with `client connection lost`

The workstation reaches the API server through the router. A change of the router's WireGuard
config or a reboot of the router drops that path for a moment, and `kubectl get -w` ends. Start
the watch again; the run goes on inside the lab.

### A Machine shows `UP-TO-DATE False` after its run succeeded

The controller reads the node again later and sets the condition then; it took about ten minutes
after the NAT64 run here. The run's own record, `kubectl -n chalkos get cluster edge -o yaml | yq
.status.run`, says what the run did.

## What next

- [chalkos controller](https://controller.chalkos.dev/) explains
  [runs](https://controller.chalkos.dev/concepts/runs/),
  [the Lease](https://controller.chalkos.dev/concepts/lease/) and
  [pausing a cluster](https://controller.chalkos.dev/concepts/pause/).
- [Move a cluster between chalkctl and the controller](https://chalkos.dev/operate/runs/#what-changes-when-the-chalkos-controller-runs-a-cluster)
  describes import, export and `--take-over` for any cluster.
- [Run a chalkos-k8s cluster on KubeVirt](kubevirt.md) has the controller create a cluster's
  machines too.
