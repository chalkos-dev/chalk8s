---
title: "Quick start"
description: "Build a chalkos-k8s image, run a control plane and a worker as QEMU virtual machines with chalklab, bring the cluster up and change its config"
---

# Quick start

This tutorial runs a Kubernetes cluster of one control plane, `cp1`, and one worker, `w1`, on
your machine. It builds a chalkos-k8s image, installs both nodes, brings the cluster up with
`chalkctl config apply`, runs kubectl against it, changes the cluster's config and removes the lab
again. chalklab runs the two nodes as QEMU virtual machines, each with UEFI firmware, Secure Boot
and a TPM, so they go through the same install and bring-up as real machines.

The `lab` template holds the files: a flake that builds the image, the cluster files of the
cluster `lab` and its two nodes, each node's config and the lab file that chalklab reads. The
first build takes a while, as Nix builds the image or fetches its parts from a binary cache. The
cluster runs within a few minutes after that.

## Before you begin

You need:

- an x86-64 Linux machine with [Nix](https://nixos.org/download/) and flakes enabled;
- read and write access to `/dev/kvm`, which most distributions give to members of the `kvm`
  group;
- about 3 GiB of free memory for the two virtual machines, and about 20 GiB of free disk for
  `/nix/store` and the lab;
- git.

You do not need root. chalkos's [Requirements](https://chalkos.dev/get-started/requirements/#lab-host)
lists the details. The template's development shell gives you chalklab and chalkctl of the chalkos
version that chalkos-k8s pins, and kubectl.

## Terms you meet on this page

| Term | Meaning |
| --- | --- |
| cluster files | `chalkos.yaml`: the cluster with its image and secrets file, and its nodes, with the address chalkctl reaches each node at and the files of its config. |
| secrets file | The one file of the cluster that holds its cluster CA, its node issuer and its Kubernetes CAs and keys, written by `chalkctl gen secrets` and `chalkctl secrets sync`. |
| materials | The CAs, keys and certificates of the cluster that a node receives from the secrets file: a control plane's include the CAs' keys, a worker's its kubelet's certificate. |
| bring-up | What `chalkctl config apply` does for a cluster the secrets file does not record as initialized: it bootstraps the first control plane and joins the other nodes. |
| maintenance mode | The mode chalkd runs in before a node is installed. It prints its certificate's fingerprint on the console. |

chalkos's [glossary](https://chalkos.dev/reference/glossary/) defines every other term.

## Create the lab's files

Create a directory and initialise it from the `lab` template:

```sh
mkdir lab && cd lab
nix flake init -t github:chalkos-dev/chalkos-k8s#lab
```

The files:

| File | Holds |
| --- | --- |
| `flake.nix` | Pins chalkos-k8s, and through it chalkos. Builds the image `k8s-kvm` with `chalkos-k8s.nixosModules.k8s`, and has the development shell. |
| `chalkos.yaml` | The cluster files: the cluster `lab` of the flavor `k8s` with its image `k8s-kvm` and secrets file, and its nodes `cp1` and `w1` with their addresses on the lab network and their files. |
| `cluster/` | The documents every node gets: the `Cluster`, `Flannel` and `Endpoint` documents of Kubernetes. |
| `nodes/cp1.yaml`, `nodes/w1.yaml` | Each node's system disk, networks and `Node` document, which makes cp1 the control plane and w1 a worker. |
| `chalklab.yaml` | The lab file: the nodes chalklab runs, with their MAC addresses on the lab network and the ports forwarded to your machine, among them cp1's API server port 6443. |

The cluster files name the cluster's flavor, the image its nodes run and its secrets file:

```yaml title="chalkos.yaml"
apiVersion: fleet.chalkos.dev/v1alpha1
kind: Cluster
metadata: {name: lab}
spec:
  flavor: k8s
  images:
    # nix build .#k8s-kvm -o images/k8s-kvm puts the image here.
    k8s-kvm: {source: {directory: images/k8s-kvm}}
  secrets: {file: {path: lab.json}}
  files: [cluster/*.yaml]
---
apiVersion: fleet.chalkos.dev/v1alpha1
kind: MachinePool
metadata: {name: lab}
spec:
  clusterRef: {name: lab}
  imageName: k8s-kvm
  machines:
    cp1: {address: 192.168.100.11, files: [nodes/cp1.yaml]}
    w1: {address: 192.168.100.12, files: [nodes/w1.yaml]}
```

Each node's `Node` document gives its type in the cluster:

```yaml title="nodes/cp1.yaml"
apiVersion: k8s.chalkos.dev/v1alpha1
kind: Node
metadata: {name: default}
spec:
  type: controlplane
```

Nix evaluates a flake from the files git tracks, so put the files under git:

```sh
git init && git add .
```

## Enter the development shell

Run every later command of this tutorial in the flake's development shell:

```sh
nix develop
```

The first run writes `flake.lock`, which records the versions of chalkos-k8s and chalkos.

## Generate the secrets and build the image

[`chalkctl gen secrets`](https://chalkos.dev/reference/cli/chalkctl_gen_secrets/) writes the
secrets of the cluster `lab`: its cluster CA, its node issuer and the secret that recovery keys
derive from:

```sh
chalkctl gen secrets --cluster lab --plaintext
```

It writes `lab.json`, which holds every secret, including the cluster CA's key, which grants admin
access to every node; the template's `.gitignore` keeps it out of git.

!!! info "The secrets file is in plain text"

    This tutorial keeps the secrets file in plain text for simplicity. The file holds the cluster's
    private keys, so a real deployment encrypts it with age or SOPS, as
    [Manage secrets](https://chalkos.dev/operate/secrets/) describes.

`lab.pub.json` is the public part. The flake makes its cluster CA the image's Bootstrap CA, so in
maintenance mode the nodes accept only the cluster's clients. A rotation of the cluster CA then
needs the image built again; a real cluster gives its images a Bootstrap CA of their own with
`chalkbuild bootstrap-ca new`, as chalkos's
[The Bootstrap CA in the images](https://chalkos.dev/get-started/decisions/#the-bootstrap-ca-in-the-images)
explains. Extract the cluster CA, add both files to git and build the image where `chalkos.yaml`
points:

```sh
jq -r '.ca[0]' lab.pub.json > bootstrap-ca.pem
git add lab.pub.json bootstrap-ca.pem
nix build .#k8s-kvm -o images/k8s-kvm
```

The image declares the cluster's Kubernetes CAs and keys, which `gen secrets` could not read before
the build. [`chalkctl secrets sync`](https://chalkos.dev/reference/cli/chalkctl_secrets_sync/)
generates them from the built image. The output of chalkos-k8s's end-to-end test, whose cluster is
also called `lab`:

```console
$ chalkctl secrets sync --cluster lab --secrets=lab.json
lab  ca                 x509-ca, CN kubernetes          generated
lab  encryptionKey      named-symmetric-key, 32 bytes   generated
lab  etcdCA             x509-ca, CN etcd-ca             generated
lab  frontProxyCA       x509-ca, CN front-proxy-ca      generated
lab  kubeletServingCA   x509-ca, CN kubelet-serving-ca  generated
lab  serviceAccountKey  signing-key, ecdsa-p256         generated
lab.json: store version 1 → 2
```

`ca` is the cluster's Kubernetes CA, from which every client certificate of the API server comes,
`etcdCA`, `frontProxyCA` and `kubeletServingCA` are the CAs of etcd, the aggregation layer and the
kubelets' serving certificates, `serviceAccountKey` signs service-account tokens and
`encryptionKey` encrypts Secrets in etcd. Commit the files with `flake.lock`, so the lab keeps the
same versions:

```sh
git add . && git commit -m "A chalkos-k8s lab"
```

## Check the config against the image

[`chalkctl validate`](https://chalkos.dev/reference/cli/chalkctl_validate/) checks each node's
config against the schemas of the image, without a node:

```sh
chalkctl validate
```

It prints a line per node that names its image and config version, or the file, document and field
that the image refuses.

## Create the lab

[`chalklab create`](https://chalkos.dev/reference/cli/chalklab_create/) starts both virtual
machines and installs each node with the secrets file the Cluster names in `spec.secrets.file`,
`lab.json`. In chalkos-k8s's end-to-end test it printed:

```console
$ chalklab create
creating the lab's Secure Boot keys in /home/alice/.local/state/chalklab/lab/keys
copying the image of cp1 from /home/alice/lab/images/k8s-kvm
copying the image of w1 from /home/alice/lab/images/k8s-kvm
starting cp1, w1
wrote /home/alice/.local/state/chalklab/lab/chalkctl.json for chalklab with the admin role; its certificate expires on 2027-12-07
waiting for cp1 to come up in maintenance mode
cp1 runs in maintenance mode with the certificate fingerprint 5260e6cba770c8e567feafe9b0b34c5da5a2e552d223abba422115a6de27244b
installing cp1 in place
cp1 is installed and reboots
chalkctl recovery-key cp1 prints the key that unlocks it when its TPM fails
waiting for w1 to come up in maintenance mode
w1 runs in maintenance mode with the certificate fingerprint 18ba5f1b17644ea064f56283278fa1e903773efc3000652619f184ea214d6a5e
installing w1 in place
w1 is installed and reboots
chalkctl recovery-key w1 prints the key that unlocks it when its TPM fails

the lab lab runs cp1, w1
context lab is now current, but ./chalkos.yaml beats it in this directory; try chalkctl status --context lab
chalklab status shows the lab, and chalklab destroy removes it with its contexts.
The lab's cluster files name unsigned images, which its firmware refuses; upgrade with a
copy signed by the lab's db key:
  chalklab sign <image dir> --out <signed dir>
  chalkctl upgrade --image <signed dir> --context lab
```

The output follows the life of a node:

1. chalklab creates Secure Boot keys for this lab, enrols them in the firmware of the virtual
   machines and signs a copy of the image for each node with them. It writes an admin client file,
   `chalkctl.json`, and the lab's cluster files, `chalkos.yaml` in the lab's state. It registers
   the chalkctl [context](https://chalkos.dev/operate/contexts/) `lab`, which names both, and makes
   it the current context.
2. Each virtual machine boots its image in maintenance mode, where chalkd prints its certificate's
   fingerprint on the serial console. chalklab reads it there and runs `chalkctl install` with
   `--fingerprint`, so chalkctl talks only to that chalkd.
3. The install creates the node's encrypted STATE and VAR partitions, sealed to its TPM, writes its
   config and certificates and reboots it. It delivers no Kubernetes materials, so after the reboot
   both nodes wait for their cluster.

The `chalkos.yaml` in this directory names the nodes at their addresses on the lab network, and
cluster files in the working directory beat the current context. Name the context for this shell,
so chalkctl reads the lab's cluster files and client file:

```sh
export CHALKOSCONTEXT=lab
```

Each virtual machine has two network cards. One is on the lab network, a switch that connects only
the virtual machines, with the addresses the nodes' `Network` documents give them. The other is on
QEMU's user-mode network, which reaches the internet and carries the ports that chalklab forwards
from `127.0.0.1` on your machine: each node's chalkd and the ports the lab file names. Your machine
is not on the lab network, so the lab's cluster files are a copy of yours that names each node at
its forwarded port. Their file paths are absolute, so an edit of `cluster/` or `nodes/` in this
directory reaches both.

```mermaid
flowchart LR
    subgraph host["your machine"]
        kubectl
        chalkctl
        sup["chalklab supervisor"]
    end
    kubectl -->|"forwarded port to 6443"| cp1["cp1 VM"]
    chalkctl -->|"forwarded port to 50000"| cp1
    chalkctl -->|"forwarded port to 50000"| w1["w1 VM"]
    sup -->|runs| cp1
    sup -->|runs| w1
    sup -->|runs| switch["lab switch"]
    cp1 --- switch
    w1 --- switch
```

## Bring the cluster up

[`chalkctl config apply`](https://chalkos.dev/reference/cli/chalkctl_config_apply/) of the cluster
brings it up, because the secrets file does not record it as initialized yet. Delivering config
needs the secrets file, which `--secrets` names; a client file does not suffice. In chalkos-k8s's
end-to-end test it printed:

```console
$ chalkctl config apply --cluster lab --secrets=lab.json
bootstrap lab on cp1
  materials cp1
  bootstrap on cp1: RETRY "etcd cluster 8138989705488bf0; its Node is not Ready yet: False"
  bootstrap on cp1: RETRY "etcd cluster 8138989705488bf0; its Node is not Ready yet: False"
  bootstrap on cp1: OK "bootstrapped already: etcd cluster 8138989705488bf0"
  store     lab initialized, cluster ID 8138989705488bf0
  materials w1
join w1: joined
cluster: health OK
plan: k8s/plan on cp1 (running image), descriptor sha256:9ef3e33bfb8d…
cp1 runs config c229b231d4dbcd1d22854f8a3be17e68f914920b47a2952811b2493e6d3a7c6f already
cp1: waiting for k8s to serve with the config
cp1: delivered gate components-current on cp1: OK "its components are current"
w1 runs config 501a0b16c6818ed648234281840dda38c343201b32494e21e127fc31897b8f5d already
w1: waiting for k8s to serve with the config
w1: delivered gate components-current on w1: OK "its components are current"
```

chalkctl gave cp1, the control plane, its materials and called the flavor's `bootstrap` hook there,
which started etcd and the control plane and applied the add-ons: kube-proxy, flannel and CoreDNS.
The hook answered `RETRY` until cp1's Node was Ready, then `OK` with the etcd cluster's ID, which
chalkctl recorded in the secrets file. Then w1 got its materials and joined once its Node was Ready.
Last came the delivery, which found both nodes running their config already.
[Bring up a cluster](../k8s/bootstrap.md) explains each line.

## Use the cluster with kubectl

The operation `chalkctl k8s kubeconfig` writes an admin kubeconfig, `kubeconfig`, with a client
certificate it issues from the cluster's Kubernetes CA in the secrets file:

```sh
chalkctl k8s kubeconfig --secrets=lab.json
```

The kubeconfig names the API server at cp1's address on the lab network, which your machine does
not reach. [`chalklab status`](https://chalkos.dev/reference/cli/chalklab_status/) prints the ports
chalklab forwards, each as `GUEST=HOST`: cp1's `FORWARDS` column holds `6443=127.0.0.1:<port>`.
Point the kubeconfig's cluster at that port. The API server's certificate does not name
`127.0.0.1`, so name the server `kubernetes`, a name the certificate holds, for the TLS check.
[Get kubeconfigs](../k8s/kubeconfig.md) covers the kubeconfig's flags and validity:

```sh
kubectl --kubeconfig kubeconfig config set-cluster lab \
  --server=https://127.0.0.1:<port> --tls-server-name=kubernetes
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
```

Both nodes appear `Ready`, cp1 with the role `control-plane`. They may show `NotReady` for the first
minute, until flannel, the network plugin, runs on them. `kubectl get pods -A` lists the control
plane's static pods on cp1 next to the add-ons' pods.

## Look at a node with chalkctl

The nodes have no SSH and no login. chalkctl talks to chalkd on each node over mutual TLS instead.
[`chalkctl status`](https://chalkos.dev/reference/cli/chalkctl_status/) shows what a node runs, with
the flavor's section in the middle, which the flavor's `status` hook answers. The status of cp1 in
the end-to-end test:

```console
$ chalkctl status cp1
cp1: healthy
config c229b231d4dbcd1d22854f8a3be17e68f914920b47a2952811b2493e6d3a7c6f (the cluster files')
activated config unrecorded
platform kvm (the cluster files')
image ee2b7a7fcaa5, booted from chalkos_1.efi
module policy: enforced (version 0.19.1)
VOLUME  DISK    MOUNT POINT  STATE
var     system  /var         mounted
OUTPUT        HASH          STATE
chrony        0c0f285d50fd  rendered
k8s-bfd       e3b0c44298fc  rendered
k8s-cluster   2de7e0e03da1  rendered
k8s-frr       c3cf683a38aa  rendered
k8s-registry  0020c64cd872  rendered
networkd      bc65ffd5393c  rendered
kubernetes: control plane, bootstrapped
node ready: True
versions: API server 1.37.3, kubelet 1.37.3, control-plane pods current
control plane: current
etcd: voter, leader, cluster 8138989705488bf0
certificates:
  node                       expires 2027-12-07
  cluster CA                 expires 2126-01-01
  material ca                expires 2036-12-04
  material etcdCA            expires 2036-12-04
  material frontProxyCA      expires 2036-12-04
  material kubeletServingCA  expires 2036-12-04
  material nodeIssuer        expires 2126-01-01
  apiserver                  expires 2027-12-07
  apiserver-etcd-client      expires 2027-12-07
  apiserver-kubelet-client   expires 2027-12-07
  etcd-peer                  expires 2027-12-07
  etcd-server                expires 2027-12-07
  front-proxy-client         expires 2027-12-07
trust:
  cluster CA   89de274c4d68aa61
  node issuer  0d0a7bb5264f52c8 (issues)
materials: cluster lab, store version 2
time: synchronised to 10.0.2.2, offset -0.000000 s
```

The flavor's lines say:

- `kubernetes: control plane, bootstrapped`: cp1 is the control plane that bootstrapped the
  cluster.
- `node ready: True`: its Node is Ready in Kubernetes.
- `versions: ...`: the API server its config names and the kubelet its image carries, and its
  control-plane pods run the images of its config.
- `control plane: current`: its API server and etcd run with the certificates it holds.
- `etcd: voter, leader, cluster ...`: its etcd member votes and leads the etcd cluster of that ID.

`chalkctl status w1` shows `kubernetes: worker, joined`. The outputs whose names start with `k8s-`
are the flavor's: `k8s-cluster` holds the node's Kubernetes settings, and the others serve the
cluster registry and BGP, which this lab does not use. chalkos's
[Status, logs and the console](https://chalkos.dev/operate/status-and-logs/) explains the other
lines.

[`chalklab console`](https://chalkos.dev/reference/cli/chalklab_console/) prints a node's serial
console, where the firmware, the kernel and chalkd write, and follows it until you press Ctrl+C.

## Change the cluster's config

A node's config is the YAML of its files, which changes without a new image, and
`chalkctl config apply` delivers it to the running nodes. Add a file to `cluster/` with an `Addon`
document, whose objects the control plane applies to the cluster:

```yaml title="cluster/apps.yaml"
apiVersion: k8s.chalkos.dev/v1alpha1
kind: Addon
metadata: {name: apps}
spec:
  objects:
    - apiVersion: v1
      kind: Namespace
      metadata: {name: apps}
```

Check the config against the image, preview what it changes on cp1 with `--diff`, which takes one
node and changes nothing, and deliver it to the cluster:

```sh
git add cluster/apps.yaml
chalkctl validate
chalkctl config apply cp1 --secrets=lab.json --diff
chalkctl config apply --cluster lab --secrets=lab.json
```

The cluster is initialized now, so `config apply` brings nothing up and delivers the config to each
node in turn. Every node gets the `Addon` document, but only the control plane applies its objects:
the delivery reloads `k8s-agent.service`, which applies them with server-side apply.

## Check that it worked

The namespace exists, and both nodes run the new config, which `chalkctl status` shows as the
cluster files':

```sh
kubectl get namespace apps
chalkctl status cp1
chalkctl status w1
```

## Remove the lab

[`chalklab destroy`](https://chalkos.dev/reference/cli/chalklab_destroy/) stops the virtual machines
and removes the lab's state, its disks and keys included:

```console
$ chalklab destroy
removed the lab in /home/alice/.local/state/chalklab/lab
deleted the context lab
```

`chalklab destroy` also deletes the context `lab`. The exported variables still name the removed
lab and its kubeconfig, so clear them before chalkctl or kubectl reads another cluster:

```sh
unset KUBECONFIG CHALKOSCONTEXT
```

The files and the image stay, so `chalklab create` makes the same virtual machines again. The
secrets file still records the cluster `lab` as initialized, with the ID of the etcd cluster that
was just removed, and chalkctl never bootstraps an initialized cluster again. To bring a new
cluster up in the lab, start from a copy of `lab.json` taken before the first bring-up, or run the
tutorial again in a new directory.

## Fix a lab that does not start

`chalklab create` and `chalklab start` run each node as a QEMU virtual machine on KVM. Their errors
name the cause:

- `/dev/kvm does not exist: ...`: the machine has no hardware virtualisation, it is disabled in the
  firmware, or the kvm module is not loaded. chalklab needs an x86-64 machine with KVM.
- `you may not open /dev/kvm: ...`: join the `kvm` group and log in again. On NixOS, add the group
  to `users.users.<you>.extraGroups`.
- `<node> did not come up in maintenance mode: ...`: the VM booted, but chalkd did not print its
  fingerprint. The error names the console log, and `chalklab console <node>` shows it.
- `the lab <name> exists in ...; chalklab destroy removes it`: a lab of the lab file's name exists.
  `chalklab start` starts it again, and `chalklab destroy` removes it.

VMs that start but run slowly, or stop, usually lack memory. `chalklab status` shows which VMs run.

## What next

- [Plan a cluster](../k8s/plan.md) and [Bring up a cluster](../k8s/bootstrap.md)
  take the same steps on real machines, and
  [Build a cluster on real machines](../guides/cluster-on-machines.md) walks through them.
- [Configure Kubernetes](../k8s/configure.md) covers the `Cluster`, `Node`, `Flannel` and `Addon`
  documents.
- [Run a highly available control plane](../k8s/ha-control-plane.md) runs three control planes
  behind a VIP.
- [How Kubernetes runs on a node](../how-it-works/overview.md) explains what runs on each node.
- chalkos's [Quick start](https://chalkos.dev/get-started/quick-start/) builds and installs a node
  without a flavor.
