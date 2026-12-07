---
title: "chalkos-k8s"
description: "chalkos-k8s, the Kubernetes flavor of chalkos: what it adds to a node, its images and where to start"
---

# chalkos-k8s

chalkos-k8s is the Kubernetes flavor of [chalkos](https://chalkos.dev/). An image whose modules
list `chalkos-k8s.nixosModules.k8s` makes its nodes Kubernetes nodes: they run containerd, the
kubelet and, on a control plane, etcd and the control plane's static pods, and they accept the
kinds of `k8s.chalkos.dev/v1alpha1`. A Kubernetes node installs, upgrades and recovers like any
chalkos node, as [Operate nodes](https://chalkos.dev/operate/) describes.

chalkos-k8s publishes one image per Kubernetes minor release and platform, such as `k8s-1-37-kvm`
and `k8s-1-37-metal`, to `ghcr.io/chalkos-dev/chalkos-k8s`. The flavor's operations run as
`chalkctl k8s <operation>`, such as `chalkctl k8s kubeconfig`, which writes an admin kubeconfig.

## Pages

| Page | What it covers |
| --- | --- |
| [Run an air-gapped cluster with the cluster registry](k8s/cluster-registry.md) | serving the cluster's images from its own nodes |
| [Announce addresses with BGP](k8s/bgp.md) | announcing a node's addresses and the routed VIP to its routers |
