---
title: "Run Kubernetes"
description: "Plan, bring up and run Kubernetes clusters on nodes of chalkos-k8s images"
---

# Run Kubernetes

These pages are for operators who run a Kubernetes cluster on nodes whose image carries chalkos-k8s,
the k8s flavor of chalkos. They build on chalkos's [Operate nodes](https://chalkos.dev/operate/):
they assume a workstation with the fleet documents and the secrets file, and nodes installed as
[Install a node](https://chalkos.dev/operate/install/) describes. Plan the cluster before you
install its nodes, because a few of its settings are fixed once it runs.

## Read in this order

1. [Plan a cluster](plan.md) fixes the settings that cannot change later.
2. [Bring up a cluster and get a kubeconfig](bootstrap.md) bootstraps the first control plane and
   joins the other nodes with `chalkctl config apply`.
3. [Run a highly available control plane](ha-control-plane.md) adds the other control planes.
4. [Upgrade Kubernetes](upgrade-kubernetes.md) moves the cluster to a newer release.

## Set up

These pages take a cluster from its plan to a highly available control plane, which may serve the
cluster's images and whose nodes may announce their addresses over BGP, and run the workloads
that need kernel modules or programs of the host.

<div class="grid cards" markdown>

-   __[Plan a cluster](plan.md)__

    ---

    Decide the control planes, the cluster endpoint, the address families and scheduling before installing a cluster

-   __[Bring up a cluster and get a kubeconfig](bootstrap.md)__

    ---

    Bootstrap the first control plane, join the other nodes and issue kubeconfigs for the Kubernetes API

-   __[Configure Kubernetes](configure.md)__

    ---

    Set the cluster's settings, each node's labels, taints and flags, the pod network and your own add-ons

-   __[Run a highly available control plane](ha-control-plane.md)__

    ---

    Run three control planes behind a VIP, and add, replace or remove one while etcd keeps its quorum

-   __[Run an air-gapped cluster with the cluster registry](cluster-registry.md)__

    ---

    Serve container images from the control planes to a cluster that cannot reach their registries

-   __[Announce addresses with BGP](bgp.md)__

    ---

    Announce a node's addresses and the routed VIP with the flavor's BGP speaker

-   __[Storage and GPU workloads](storage-and-gpu.md)__

    ---

    Run Rook and Ceph CSI, KubeVirt, Longhorn and NVIDIA's GPU operator on chalkos-k8s nodes

</div>

## Maintain

These pages keep a running cluster current and fix what goes wrong.

<div class="grid cards" markdown>

-   __[Upgrade Kubernetes](upgrade-kubernetes.md)__

    ---

    Move a cluster to a new Kubernetes release: the control plane through config first, then the kubelets through new images

-   __[Rotate the Kubernetes CAs and keys](rotate-kubernetes-cas.md)__

    ---

    Replace the Kubernetes CAs, the service-account key and the encryption key phase by phase, and revoke Kubernetes access

-   __[Troubleshoot Kubernetes](troubleshooting.md)__

    ---

    Find out why a node's Kubernetes does not start, join, serve logs, reach other pods or get its kubelet certificates

</div>
