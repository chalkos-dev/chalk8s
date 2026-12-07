---
title: "Rotate the Kubernetes CAs and keys"
description: "Replace the cluster's Kubernetes CAs, its service-account key and its encryption key phase by phase with chalkctl rotate, and take Kubernetes access away"
---

# Rotate the Kubernetes CAs and keys

This page is for an operator who replaces what the API server, etcd and the kubelets trust: after a
key may have leaked, to take Kubernetes access away, or before a CA expires. At the end every node
holds the new value alone, and every kubeconfig in use chains to the new CAs.

[`chalkctl rotate`](https://chalkos.dev/reference/cli/chalkctl_rotate/) rotates three targets of
the k8s flavor in a cluster, here `lab`:

| Target | What it replaces | What stops working after the finish |
| --- | --- | --- |
| `lab/cas` | The group of the cluster's four CAs: the Kubernetes CA, the front-proxy CA, the etcd CA and the kubelet serving CA, and the certificates they issued | Kubeconfigs whose certificate the old Kubernetes CA issued |
| `lab/serviceAccountKey` | The key the API server signs service-account tokens with | Tokens signed with the old key |
| `lab/encryptionKey` | The key the API server encrypts Secrets in etcd with | Nothing; etcd holds every encrypted object under the new key |

Each rotation runs the phases accept, switch, refresh and finish, as
[chalkos's rotations](https://chalkos.dev/how-it-works/node/certificates/) run them: accept
makes every holder trust the new value beside the old one, switch makes the new value issue or
sign, refresh renews what the old value issued, and finish removes the old value. Every node
confirms a phase before the next one starts. The control planes take each phase one at a time:
each counts once its components run on its new files, so the next one starts only while etcd and
the API servers are whole again.

## Before you begin

- You hold the secrets file, which the rotation updates in place and keeps the version from before
  as `<file>.prev`.
- Every node of the cluster runs and is reachable. Each phase waits until every node confirms it.
- No other rotation of the cluster runs. Each cluster runs one rotation at a time.
- kubectl and a kubeconfig, for the steps between the phases.

## Rotate the Kubernetes CAs

`cas` replaces the cluster's four CAs together. It pauses twice, after accept and after refresh,
because kubeconfigs and workloads that talk to the API server need the new CA before the old one
goes:

```mermaid
flowchart TD
    start["chalkctl rotate lab/cas"] --> accept["Accept: every node trusts both CAs; add-ons restart"]
    accept --> pause1(["Pause: restart your workloads, issue kubeconfigs"])
    pause1 -->|--resume| switch["Switch: the new CAs issue"]
    switch --> refresh["Refresh: every kubelet gets a serving certificate of the new CA"]
    refresh --> pause2(["Pause: issue kubeconfigs for whoever has none"])
    pause2 -->|--finish| finish["Finish: every node trusts the new CAs alone"]
    finish --> reissue(["Issue the kubeconfigs once more"])
```

The rounded steps are where you act. Start the rotation:

```sh
chalkctl rotate lab/cas --secrets=secrets.age
```

In accept, each control plane in turn takes both CAs and restarts its components on its new files.
In its turn it also restarts the workloads of chalkos-k8s's add-ons and of the
[`Addon`](../reference/kinds.md#addon) documents, the Deployments, DaemonSets and StatefulSets
among them, once `kube-root-ca.crt` in their namespaces holds both CAs, because a pod reads its
service account's CAs when it starts. Workers trust both CAs.

At the first pause:

1. Restart your own workloads that talk to the API server, so they trust both CAs. Pods started
   from now on do.
2. Issue a new kubeconfig for everyone who keeps access. A kubeconfig trusts every certificate the
   nodes accept for the Kubernetes CA, so one issued now carries both and keeps verifying the API
   server through the switch:

    ```sh
    chalkctl k8s kubeconfig --secrets=secrets.age --kubeconfig admin.kubeconfig --overwrite
    ```

Then resume:

```sh
chalkctl rotate lab/cas --resume --secrets=secrets.age
```

The switch makes the new CAs issue on each control plane in turn, which restarts its components on
certificates of the new CAs. From the switch on, a kubeconfig from before the rotation, which
trusts the old CA alone, no longer verifies the API server. Once every node applied the refresh,
every kubelet, the workers' included, requests a serving certificate that the new kubelet serving
CA signs, so the API server reaches the kubelets for `kubectl logs` and `exec` after the finish.

At the second pause, issue kubeconfigs for anyone who did not get one at the first. Then finish:

```sh
chalkctl rotate lab/cas --finish --secrets=secrets.age
```

The rotation notes at its pauses that a kubeconfig issued during it still trusts the old CA:

```text
Kubeconfigs issued during the rotation trust the old Kubernetes CA besides the new one; issue them again after the finish, with chalkctl k8s kubeconfig.
```

Issue every kubeconfig once more after the finish. Until then, whoever holds the old CA's key could
pose as the API server to a kubeconfig issued during the rotation.

## Rotate the service-account key

The API server signs service-account tokens with this key. The rotation runs accept, switch and
refresh in one command and pauses before the finish. In the refresh, a control plane restarts the
workloads of the add-ons and the `Addon` documents, which get tokens of the new key at once. The
rotation of the e2e test, on a cluster of one control plane, reads as follows, with its file
paths shortened:

```console
$ chalkctl rotate lab/serviceAccountKey --secrets=secrets.json
secrets.json records rotation lab/serviceAccountKey; the previous version is secrets.json.prev; secrets.pub.json holds the new public half
lab/serviceAccountKey: the accept phase
  cp1: gate components-current on cp1: RETRY "its control plane: kube-apiserver is not Ready"
  cp1: gate components-current on cp1: OK "its components are current"
  cp1 applied the accept phase
lab/serviceAccountKey: every node applied the accept phase
lab/serviceAccountKey: the switch phase
  cp1: gate components-current on cp1: RETRY "its Node is not Ready: unknown: Get \"https://192.168.100.11:6443/api/v1/nodes/cp1?timeout=5s\": context deadline exceeded"
  cp1: gate components-current on cp1: RETRY "its control plane: kube-apiserver is not Ready"
  cp1: gate components-current on cp1: OK "its components are current"
  cp1 applied the switch phase
lab/serviceAccountKey: every node applied the switch phase
lab/serviceAccountKey: the refresh phase
  cp1: gate components-current on cp1: OK "its components are current"
  cp1 applied the refresh phase
  refresh restart-addons on cp1: OK "restarted 3 workloads"
lab/serviceAccountKey: every node applied the refresh phase
Remove the old value with chalkctl rotate lab/serviceAccountKey --finish.
```

The RETRY lines are the control plane's API server restarting on its new files. When Secrets of
type `kubernetes.io/service-account-token` exist, the pause names them, because they hold tokens of
the old key that nothing signs again and that are refused after the finish:

```text
These Secrets of type kubernetes.io/service-account-token hold tokens of the old key, which nothing signs again and which are refused after the finish; recreate them: <namespace>/<name>
```

Delete and recreate them before you finish.

The finish waits for the cluster's longest token lifetime after the switch:
`serviceAccount.maxTokenExpirationSeconds` of the `Cluster` document, one hour by default. The API
server issues no token that lives longer, even to a pod that asks for a longer one, so every token
the old key signed has expired by then, and kubelets have renewed the tokens of running pods.
`--finish` refuses before that time; `--finish --now` finishes at once and refuses the tokens not
renewed yet, as the e2e test does:

```console
$ chalkctl rotate lab/serviceAccountKey --finish --now --secrets=secrets.json
lab/serviceAccountKey: the finish phase
  cp1: gate components-current on cp1: RETRY "its Node is not Ready: unknown: Get \"https://192.168.100.11:6443/api/v1/nodes/cp1?timeout=5s\": dial tcp 192.168.100.11:6443: connect: connection refused"
  cp1: gate components-current on cp1: OK "its components are current"
  cp1 applied the finish phase
lab/serviceAccountKey: every node applied the finish phase
rotation lab/serviceAccountKey is finished: every holder has the new value only; the version from before the rotation is secrets.json.prev; secrets.pub.json holds the new public half
```

A longer token lifetime makes the wait longer. Lowering the lifetime does not shorten the tokens
already issued: lower it at least the old lifetime before the rotation's switch, or wait the old
lifetime after the switch before you finish.

## Rotate the encryption key

The API server encrypts Secrets in etcd with this key, named `chalkos-<time>` after the time it was
generated. The rotation runs accept, switch and refresh in one command and pauses before the
finish:

```sh
chalkctl rotate lab/encryptionKey --secrets=secrets.age
```

In the refresh, a control plane rewrites every encrypted object, so the API server stores it under
the new key, and then counts the objects etcd holds under another key. While any remain, the step
answers RETRY with `rewrote <n> objects; etcd still holds <m> objects encrypted with another key
than <key>` and runs again; once none do, it answers `rewrote <n> objects, every one encrypted with
<key>`. The rewrite writes back unchanged the objects it rewrote already, so running it again does
no harm.

Then finish:

```sh
chalkctl rotate lab/encryptionKey --finish --secrets=secrets.age
```

Before the old key goes, a control plane checks once more that etcd holds no object under another
key than the new one, because removing the key would lose such objects. While some remain, such as
objects a control plane wrote before it ran on its new files, the check answers RETRY with
`etcd holds <n> objects encrypted with another key than <key>, which removing the old key would lose`.

On a large cluster the rewrite can take longer than `--timeout`, 10 minutes by default. Run the
command again with `--resume` and a longer `--timeout`.

## Revoke Kubernetes access

Neither chalkd nor the API server checks a revocation list for kubeconfigs or tokens. Access ends
when what the certificate or token chains to is no longer trusted:

- To revoke a kubeconfig, rotate the Kubernetes CAs and issue new kubeconfigs to everyone else. A
  short `--validity` on `chalkctl k8s kubeconfig`, 8 hours by default, limits how long a
  kubeconfig works without a rotation.
- To revoke a service-account token, delete its ServiceAccount or Secret in Kubernetes. To
  invalidate every token at once, rotate the service-account key.

A node's own access ends with its name: [`chalkctl node remove`](https://chalkos.dev/reference/cli/chalkctl_node_remove/)
retires it, and the cluster's admission policy refuses the kubelet of a retired name, as
[Troubleshoot Kubernetes](troubleshooting.md#a-nodes-writes-are-denied-as-retired) describes.

## Plan for certificate expiry

The four CAs live ten years, and a worker's kubelet client certificate a year, which the kubelet
renews itself. `chalkctl status` lists each material and certificate a node holds under
`certificates:` with its expiry, as in the e2e test's control plane:

```text
certificates:
  node                       expires 2027-12-07
  OS CA                      expires 2126-01-01
  material ca                expires 2036-12-04
  material etcdCA            expires 2036-12-04
  material frontProxyCA      expires 2036-12-04
  material kubeletServingCA  expires 2036-12-04
  material nodeCA            expires 2126-01-01
  apiserver                  expires 2027-12-07
  apiserver-etcd-client      expires 2027-12-07
  apiserver-kubelet-client   expires 2027-12-07
  etcd-peer                  expires 2027-12-07
  etcd-server                expires 2027-12-07
  front-proxy-client         expires 2027-12-07
```

`k8s-agent.service` renews the control plane's own certificates, from `apiserver` to
`front-proxy-client`. Rotate the CAs before they expire.
[Manage access and certificates](https://chalkos.dev/operate/access/) covers the OS CA, the node
CA and node certificates.

## Check that it worked

The finish ends with `rotation lab/<target> is finished: every holder has the new value only`.
Then check that a new kubeconfig reaches the API server:

```sh
kubectl --kubeconfig=admin.kubeconfig get nodes
```

## If something goes wrong

- A phase stopped at a node that did not confirm it within `--timeout`, or could not be reached:
  fix the node and run `chalkctl rotate lab/<target> --resume`. A phase applied again redoes
  nothing that is done.
- `its control plane: kube-apiserver is not Ready` for longer than a restart takes: the control
  plane's API server does not start on its new files. `chalkctl logs cp1 --unit kubelet.service`
  and `chalkctl status cp1` show why.
- `--finish` of the service-account key refuses: the cluster's token lifetime has not passed since
  the switch. Wait, or pass `--now` knowing that tokens not renewed yet are refused.
- `etcd holds <n> objects encrypted with another key than <key>, ...`: check with
  `chalkctl status` that etcd and every control plane are healthy, then run the same command
  again.
- A workload that talks to the API server fails with `certificate signed by unknown authority`
  after the switch: it was not restarted at the first pause, so it trusts the old CA alone. Restart
  it.

## What next

- [Manage access and certificates](https://chalkos.dev/operate/access/) rotates the OS CA and the
  node CA.
- [Upgrade Kubernetes](upgrade-kubernetes.md) rolls a new release through the cluster.
- [Certificates](../how-it-works/certificates.md) explains what each Kubernetes CA issues and how
  a rotation runs.
- [chalkctl rotate](https://chalkos.dev/reference/cli/chalkctl_rotate/) lists every flag.
