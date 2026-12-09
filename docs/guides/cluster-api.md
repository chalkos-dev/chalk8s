---
title: "Run clusters with Cluster API"
description: "What the chalkos Cluster API providers do, why their current release does not run chalkos-k8s images yet, and what chalkos gives a provider today"
---

# Run clusters with Cluster API

The chalkos Cluster API providers create, scale, upgrade, remediate and rotate chalkos Kubernetes
clusters from [Cluster API](https://cluster-api.sigs.k8s.io/). They are a bootstrap provider and a
control-plane provider in the repository
[cluster-api-provider-chalkos](https://github.com/trevex/cluster-api-provider-chalkos). Their
latest release, v0.6.1, builds on chalkos v0.14.0 and runs the Kubernetes images that chalkos
published itself at the time, before the Kubernetes flavor moved out of chalkos into chalkos-k8s.

The providers do not run chalkos-k8s images yet. This page describes how they work, what keeps
v0.6.1 from chalkos-k8s, and which parts of chalkos's SDK a provider builds on today. To try the
providers as they are, the provider README's
[Quick start](https://github.com/trevex/cluster-api-provider-chalkos#quick-start) runs a KubeVirt
lab from chalkos v0.14's released images.

## What the providers do

The two providers ship together and work only together. Their API is `v1alpha1`:

| Kind | Provider | What it holds |
| --- | --- | --- |
| `ChalkosControlPlane` | control plane | The control plane's replicas, Kubernetes version, chalkos image, infrastructure template, rotations and the cluster-wide chalkos config documents in `files`. |
| `ChalkosControlPlaneTemplate` | control plane | The same without the replicas, version, infrastructure reference and rotations, for a ClusterClass. |
| `ChalkosConfig` | bootstrap | One Machine's image and the documents of its pool, such as a Node's labels and taints. |
| `ChalkosConfigTemplate` | bootstrap | The ChalkosConfig that a MachineDeployment or MachineSet clones for each Machine. |

The control-plane provider creates the control-plane Machines one at a time, bootstraps the
cluster on the first and joins the others to etcd. The bootstrap provider installs every Machine's
node, workers included. v0.6.1 also scales the control plane up and down, removes Machines through
a pre-terminate hook that takes a node out of etcd and revokes it, rolls the control plane out on
a changed version, image or template, remediates control-plane Machines that a MachineHealthCheck
marks unhealthy, rotates the cluster's CAs and keys, and renews the workers' node certificates.
The provider README's
[Status and limitations](https://github.com/trevex/cluster-api-provider-chalkos#status-and-limitations)
lists what works and what does not. Its end-to-end test runs on KubeVirt through
[CAPK](https://github.com/kubernetes-sigs/cluster-api-provider-kubevirt); other infrastructure
providers are untested.

### The install goes over chalkd

The providers never pass a node's configuration through the infrastructure provider. A Machine's
bootstrap data Secret holds a fixed marker, which the infrastructure provider hands to the machine
as user data, and chalkos reads no user data. The machine boots the chalkos image into maintenance
mode, and the bootstrap provider connects to chalkd at the Machine's `InternalIP`. It installs the
node in place: the documents, the node's certificates and the keys reach the machine in that call,
over TLS. The infrastructure provider must therefore report each Machine's `providerID` and an
`InternalIP` that the providers reach.

### How the providers trust a node

A machine in maintenance mode presents a self-signed certificate. When the image carries no
Bootstrap CA, the bootstrap provider trusts that certificate on first use: it reads the
fingerprint over an unverified connection, then connects again pinned to it, so the install goes
to that certificate alone. It records each fingerprint with the time it saw it in the
ChalkosConfig's `status.maintenanceFingerprints`, so you can compare them later with fingerprints
taken from the machines' consoles. After the install the node presents a certificate of the
cluster's node issuer, and the providers verify it.
[A node in maintenance mode is trusted by its fingerprint](https://chalkos.dev/how-it-works/node/security/#a-node-in-maintenance-mode-is-trusted-by-its-fingerprint)
explains the trade-off.

An image built with the cluster CA as its Bootstrap CA accepts only the cluster's clients, also in
maintenance mode. For such images, create the cluster's secrets Secret yourself before the Cluster,
from the output of `chalkctl gen secrets --cluster <cluster> --plaintext`, and build the images with
the cluster CA of the `<cluster>.pub.json` written beside it, as the provider README's
[Security model](https://github.com/trevex/cluster-api-provider-chalkos#security-model)
describes.

### The cluster's secrets and its kubeconfig

The control-plane provider generates the cluster's secrets once the Cluster has a control-plane
endpoint. They live in plaintext in the Secret `<cluster>-chalkos-secrets`, under the key
`secrets.json`: every CA and private key of the cluster, the cluster CA and the node issuer among
them. Anyone who can read that Secret controls the cluster, so restrict read access to Secrets in
the Cluster's namespace, and encrypt Secrets at rest in the management cluster.

The provider keeps an admin kubeconfig in the Secret `<cluster>-kubeconfig`, as Cluster API
expects. Its client certificate is valid for a day by default and is issued again after two thirds
of that time, and with each phase of a rotation of the Kubernetes CAs.

## What keeps v0.6.1 from chalkos-k8s

chalkos changed under the providers after v0.14.0, and the Kubernetes flavor left chalkos for
chalkos-k8s. Each difference below stops the providers on a chalkos-k8s image:

- The providers write their documents as `kubernetes.chalkos.dev/v1alpha1`. chalkos-k8s's kinds
  are `k8s.chalkos.dev/v1alpha1`.
- The providers set the `Cluster` document's `spec.endpoint` to a URL from the Cluster API
  Cluster's `controlPlaneEndpoint`. In chalkos-k8s the `Cluster` names its API server's endpoint
  by reference to an `Endpoint` document, `endpoint.endpointRef`, and its VIP likewise,
  `vip.endpointRef`, as [Configure Kubernetes](../k8s/configure.md) describes.
- The providers bootstrap the cluster, take members out of etcd and revoke nodes through chalkd's
  Kubernetes calls, such as `RevokeNode`, from chalkos v0.14's SDK package for Kubernetes. chalkos
  has neither those calls nor that package now. chalkos-k8s declares the bring-up, the `remove`
  phase and the `revoke` phase in its orchestration descriptor, and runs them as hooks on the
  nodes, such as `bootstrap`, `drain`, `etcd-leave` and `revoke`.
- The providers install a node with its Kubernetes materials. chalkos's install delivers no
  materials now: a node gets them from the bring-up, which runs as the flavor's descriptor
  declares it.
- The providers' lab reads the Kubernetes version from the image's annotation
  `dev.chalkos.kubernetes.version`, and names the images
  `ghcr.io/trevex/chalkos/kubernetes-<minor>-kvm` and their containerDisks
  `ghcr.io/trevex/chalkos/kubernetes-<minor>-kvm-disk`. chalkos-k8s publishes
  `ghcr.io/chalkos-dev/chalkos-k8s/k8s-<minor>-kvm`, such as `k8s-1-37-kvm`, with the containerDisk
  `k8s-<minor>-kvm-disk`, and its images carry the annotation `dev.chalkos.k8s.version`.

## What chalkos gives a provider today

chalkos's Go SDK, the package `github.com/chalkos-dev/chalkos/pkg/sdk`, is what chalkctl and other
clients of chalkd share. It names no flavor: a caller passes the flavors it knows, and a flavor's
own behaviour comes from the descriptor and hooks of its images. The parts a Cluster API provider
uses:

| Package | What it gives a provider |
| --- | --- |
| `pkg/sdk` | Admin credentials from a cluster's secrets; connections to nodes in maintenance mode, trusted on first use with the fingerprint returned for the provider to record, and to installed nodes; the check of an image's Bootstrap CA; and an install in place from a registry, with the pull secrets of the Machine's image as its keychain. |
| `pkg/sdk/bringup` | The bring-up of a cluster as its images' descriptor declares it: the bootstrap on one node, then the joins wave by wave. `chalkctl config apply` runs it. |
| `pkg/sdk/rotation` | The rotation driver behind `chalkctl rotate`, one bounded step per call, with a store the caller keeps the secrets and the running rotation in. |
| `pkg/sdk/hookcall` | One call of a node's hook, as chalkctl's `node hook` and a flavor's operations make it. |

A provider for chalkos-k8s therefore runs the bring-up, removal, revocation and rotations through
these packages and chalkos-k8s's descriptor, where v0.6.1 calls chalkd's former Kubernetes API.
[Orchestrate a flavor](https://chalkos.dev/build/orchestrate-a-flavor/) describes the descriptor
that these packages read.

## What next

- The [provider README](https://github.com/trevex/cluster-api-provider-chalkos#readme) is the full
  reference of the providers' API, their security model, rolls, remediation and rotations.
- [Run a chalkos-k8s cluster on KubeVirt](kubevirt.md) provisions a chalkos-k8s cluster of
  KubeVirt VMs with the chalkos controller, which runs chalkos-k8s images today.
- [Build a cluster on real machines](cluster-on-machines.md) runs a chalkos-k8s cluster with
  chalkctl, which brings it up through the same descriptor.
- [Plan a cluster](../k8s/plan.md) explains the choices behind a cluster's documents.
- [Rotate the Kubernetes CAs and keys](../k8s/rotate-kubernetes-cas.md) explains the rotations a
  provider drives on the nodes.
