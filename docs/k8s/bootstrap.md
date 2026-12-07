---
title: "Bring up a cluster and get a kubeconfig"
description: "Bootstrap the first control plane, join the other nodes and issue kubeconfigs for the Kubernetes API"
---

# Bring up a cluster and get a kubeconfig

This page is for an operator whose nodes are installed and waiting for their cluster. One
`chalkctl config apply` of the cluster bootstraps Kubernetes on the first control plane and joins
every other node, through the bring-up that the flavor's orchestration descriptor describes. At the
end every node is `Ready` in Kubernetes, and you hold a kubeconfig for the API server. The examples
come from chalkos-k8s's end-to-end test, whose cluster `lab` has the control plane `cp1` and the
worker `w1`.

In short:

```sh
chalkctl secrets sync --cluster lab --secrets=secrets.age   # before the installs
chalkctl config apply --cluster lab --secrets=secrets.age
chalkctl k8s kubeconfig --cluster lab --secrets=secrets.age
kubectl --kubeconfig kubeconfig get nodes
```

## Before you begin

- The secrets file holds the cluster's Kubernetes CAs and keys. The images of chalkos-k8s declare
  them, and [`chalkctl secrets sync`](https://chalkos.dev/reference/cli/chalkctl_secrets_sync/)
  generates them once the fleet documents' images can be read; `chalkctl install` needs them.
- Every node is installed and back up in normal mode, as
  [Install a node](https://chalkos.dev/operate/install/) describes. An install delivers the node's
  config and no Kubernetes materials, so the node runs no kubelet yet.
- The cluster's `Cluster` document names the endpoint you chose in [Plan a cluster](plan.md).
- You hold the secrets file, here `secrets.age`. The bring-up and `chalkctl k8s kubeconfig` issue
  certificates from it; `chalkctl status` runs with your client file.
- kubectl is on your workstation, for the check at the end.

## Check that the nodes wait

A node without Kubernetes materials holds no certificates of the cluster, so it waits.
[`chalkctl status`](https://chalkos.dev/reference/cli/chalkctl_status/) shows it in the flavor's
section, which the status hook answers:

```text
kubernetes: control plane, no materials
```

A worker reads `kubernetes: worker, no materials`.

## Bring the cluster up

Run [`chalkctl config apply`](https://chalkos.dev/reference/cli/chalkctl_config_apply/) on the
cluster. When the secrets file does not record the cluster as initialized, chalkctl brings it up
before it delivers config. The trail of chalkos-k8s's end-to-end test:

```console
$ chalkctl config apply --cluster lab --secrets=secrets.age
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

The bring-up has three parts:

1. The bootstrap. The first control plane by name, cp1, receives its materials: the cluster's CAs
   with their keys, from which it issues its own certificates. The hook `bootstrap` then records
   the bootstrap on STATE, starts etcd as the cluster's first member, starts the API server, the
   controller-manager and the scheduler, and applies chalkos-k8s's add-ons and the objects of the
   `Addon` documents. It answers `RETRY` until the node's Node is Ready and its control-plane pods
   are current, and then `OK` with the etcd cluster's ID. A hook that answers `RETRY` is asked
   again, so the last answer of a bootstrap that took a few tries is `bootstrapped already`.
2. The record. chalkctl writes the etcd cluster's ID into the secrets file as the cluster's
   `initialized`. From then on chalkctl never bootstraps the cluster again: each later
   `config apply` checks that the first node that reports an ID reports the recorded one, and stops
   when another ID answers, as from a cluster created again behind the secrets file's back.
3. The joins. Every node without materials gets them, in waves: the control planes one at a time,
   the workers up to five at a time. A control plane counts as joined once it is an etcd voter
   whose Node is Ready and whose control-plane pods are current; a worker once its Node is Ready.
   Each node has 20 minutes.

The delivery follows, which here finds every node running its config already. The bootstrap hook
waits up to 10 minutes; most of that time goes into pulling the control plane's images. A bring-up
that stops part way, such as on a timeout, continues where it stopped when you run the same command
again.

Nothing else runs a join command. A node installed into an initialized cluster later, such as a
new worker, joins at the next `chalkctl config apply` of the cluster, as
[Add and remove nodes](https://chalkos.dev/operate/add-remove-nodes/) describes.

## Watch the nodes join

While a control plane joins, its status names the step after `joining the cluster at <endpoint>:`,
such as:

```text
kubernetes: control plane, joining the cluster at https://192.168.1.10:6443: checking etcd's members
kubernetes: control plane, joining the cluster at https://192.168.1.10:6443: etcd member <id> catches up
```

`<id>` is the new member's etcd ID in hexadecimal. etcd accepts one learner at a time, which is why
control planes join one after another. A joined control plane reads `bootstrapped`, the same as the
first one:

```text
kubernetes: control plane, bootstrapped
node ready: True
versions: API server 1.37.3, kubelet 1.37.3, control-plane pods current
control plane: current
etcd: voter, leader, cluster 8138989705488bf0
```

When the cluster has a VIP, a control plane's section carries the line `vip: holder` or
`vip: standby`, and the `etcd` line of a control plane that does not lead reads `voter` without
`leader`. [Run a highly available control plane](ha-control-plane.md) covers the joins of three
control planes and what stops one.

A worker's kubelet registers its node at the endpoint with the kubelet client certificate of its
materials. Once flannel runs on the node, the node is ready:

```text
kubernetes: worker, joined
node ready: True
versions: API server 1.37.3, kubelet 1.37.3
```

## Get a kubeconfig

The operation `chalkctl k8s kubeconfig` writes an admin kubeconfig for the cluster endpoint, with a
client certificate it issues from the cluster's Kubernetes CA in the secrets file:

```console
$ chalkctl k8s kubeconfig --cluster lab --user e2e --validity 1h --secrets=secrets.age
issue   credential from lab/ca, CN=e2e O=chalkos:cluster-admins, 1h OK  sha256:3cb375f381ff… (credential, redacted)
render  kubeconfig                                          OK
wrote kubeconfig (mode 0600)
```

The trail names the certificate by its SHA-256 and never prints the key. The defaults write
`./kubeconfig` for the user `admin`, valid for eight hours. Write a new one from the secrets file
when it expires, or pass a longer `--validity` for a kubeconfig that must last. The file holds the
certificate's private key and is written with mode 0600. chalkctl leaves an existing file as it is
unless `--overwrite` is given. The flags:

| Flag | Default | Sets |
| --- | --- | --- |
| `--kubeconfig` | `kubeconfig` | The file to write; `-` writes to standard output. |
| `--validity` | `8h` | How long the certificate is valid. |
| `--user` | `admin` | The user name in the certificate, which the API server's audit log records. |
| `--cluster` | the only cluster of the flavor | The cluster of the fleet documents. |

The kubeconfig names the fleet documents' cluster as its cluster and `<user>@<cluster>` as its
context, so two clusters' kubeconfigs merge without clashing names. Its server is the URL of the
endpoint, and it trusts every certificate the nodes accept for the cluster's Kubernetes CA, so it
keeps working through a rotation of the CA.
[chalkctl k8s operations](../reference/operations.md#kubeconfig) lists every flag of the operation.

## Give someone access to the Kubernetes API

Issue each person a kubeconfig of their own, with their name and the shortest validity your routine
tolerates:

```sh
chalkctl k8s kubeconfig --user alice --validity 2160h --kubeconfig alice.kubeconfig --secrets=secrets.age
```

Every kubeconfig of `chalkctl k8s kubeconfig` puts its holder in the group
`chalkos:cluster-admins`, which chalkos-k8s's add-ons bind to `cluster-admin`, so each one grants
full access to the cluster.

Nothing revokes a single kubeconfig. It works until its certificate expires or the Kubernetes CA is
rotated. [Rotate the Kubernetes CAs and keys](rotate-kubernetes-cas.md) takes access away from
everyone at once, so a short `--validity` lets a kubeconfig lapse without a rotation.

Narrower access uses Kubernetes RBAC. The API server accepts only client certificates and
service-account tokens, as
[Configure Kubernetes](configure.md#choose-how-clients-authenticate-to-the-api-server) explains. A
cluster admin can issue a client certificate for a user and group of their choice through the
Kubernetes
[certificate signing request API](https://kubernetes.io/docs/reference/access-authn-authz/certificate-signing-requests/#normal-user),
and bind that user or group to a narrower role.

## Check that it worked

List the nodes with the kubeconfig:

```sh
kubectl --kubeconfig kubeconfig get nodes
```

Every node of the cluster appears `Ready`, with the Kubernetes release of its image. `ROLES` shows
`control-plane` for the control planes: a control plane labels its Node
`node-role.kubernetes.io/control-plane` once the kubelet registered it, and labels it again within
about 10 seconds when the label is removed. A worker's `ROLES` shows `<none>`. A node may show
`NotReady` for the first minute, until flannel runs on it.

`chalkctl status` shows each node's Kubernetes section, as in the sections above, and
`chalkctl k8s etcd-members --cluster lab` lists etcd's members:

```text
etcd-members etcd-members on cp1                                 OK  members: 1
NAME  ID                VOTER  LEADER  HEALTHY  PROBLEM
cp1   2ba6e48b8cf1a0c1  true   true    true
```

## If something goes wrong

| Symptom | Cause | Fix |
| --- | --- | --- |
| `chalkctl install` or `config apply` misses the cluster's Kubernetes materials | The secrets file holds no materials of the images' flavor yet. | Run `chalkctl secrets sync --cluster <cluster>`. |
| The bootstrap keeps answering `RETRY` with `its Node is not Ready yet` | The control plane is still pulling its images, or flannel does not run yet. | Wait, and watch `chalkctl status cp1`. Run the same `config apply` again after a timeout. |
| The bootstrap keeps answering `RETRY` with `the cluster's API server answers at ...; this node joins it on its own` | An API server already answers at the endpoint. | Bootstrap only a new cluster; check the endpoint's addresses. |
| The bootstrap keeps answering `RETRY` with `an API server of another CA answers at ...` | The node was installed from another secrets file than the cluster at the endpoint, or another cluster uses the endpoint. | Reinstall the node from the cluster's secrets file, or give the new cluster an endpoint of its own. |
| A control plane's join stops at `... remove it with chalkctl k8s etcd-remove-member --member <name>` | etcd holds a stale member of the node's name. | Remove the member as the message says; [Run a highly available control plane](ha-control-plane.md) explains. |
| A worker's `node ready` stays `unknown` or `False` | Its kubelet cannot register at the endpoint, or flannel does not run. | Check `chalkctl logs <node> --unit=kubelet.service`. |

[Troubleshoot Kubernetes](troubleshooting.md) covers further symptoms.

## What next

- [Configure Kubernetes](configure.md): labels, taints, extra flags and add-ons.
- [Run a highly available control plane](ha-control-plane.md).
- [Add and remove nodes](https://chalkos.dev/operate/add-remove-nodes/) to grow the cluster with
  more workers.
- chalkos's [Status, logs and the console](https://chalkos.dev/operate/status-and-logs/#read-a-flavors-section)
  for the rest of `chalkctl status`.
