# chalkos-k8s

chalkos-k8s is the Kubernetes flavor of [chalkos](https://github.com/chalkos-dev/chalkos): a network
OS built from NixOS modules, configured through chalkd's API. It runs on a stock chalkd and the
stock modules of chalkos, as an out-of-tree flavor. Its kinds are in the API group
`k8s.chalkos.dev/v1alpha1`, and its images carry the flavor `k8s`. Its documentation is at
[k8s.chalkos.dev](https://k8s.chalkos.dev/), built from `docs/` with `nix build .#docs`.

## Status

The flavor is being rebuilt, one feature per pull request. This is what the repository holds now:

| Part | State |
| --- | --- |
| The kinds `Node`, `Cluster`, `Addon` and `Flannel`, with the rules that keep settings once a node holds Kubernetes materials | rebuilt |
| The Kubernetes releases 1.35, 1.36 and 1.37 and their kubelet builds | rebuilt |
| The images `k8s-<minor>-kvm` and `k8s-<minor>-metal` of each release, and their tests | rebuilt |
| The cluster model: the output `k8s-cluster`, the cluster and the node's settings its documents give, rendered by `chalkos-k8s render cluster` | rebuilt |
| Storage and GPU features: `chalkos.k8s.ceph`, `kubevirt` and `longhorn`, `chalkos.k8s.nvidia` with containerd's `nvidia` handler, the kernel module groups `kubernetes`, `kubevirt` and `gpu`, and `chalkos.k8s.hostTools` | rebuilt |
| Node preparation: `chalkos-k8s prepare` in `k8s-prepare.service` from the cluster output and the granted materials, the kubelet, the materials' declarations and shares | rebuilt |
| containerd and the CNI (flannel or none), the control plane's ports and the VXLAN rule, the registry mirrors, and the kubelet's registry credentials and credential provider | rebuilt |
| The agent: `chalkos-k8s agent` (the control plane's loop with the add-ons and the serving-certificate approver, the control-plane certificates' renewal, the join and the bootstrap) and `chalkos-k8s vip`, their units and grants, node certificate renewal through `renewVia` | rebuilt |
| The delivery check: `check-delivery` of `chalkos-k8s-hooks`, which refuses materials meant for another kind of node or another node, and waits while the agent joins etcd | rebuilt |
| Bring-up: `chalkctl config apply` bootstraps the first control plane and joins the other nodes through the descriptor's `bootstrap` and `join` | rebuilt |
| Status and etcd operations: the `status` hook's section of `chalkctl status`, and `chalkctl k8s etcd-members`, `etcd-leave` and `etcd-remove-member` | rebuilt |
| The `kubeconfig` operation: `chalkctl k8s kubeconfig` writes an admin kubeconfig, issued from the cluster's Kubernetes CA in the secrets file | rebuilt |
| The rollout: upgrades, reboots and deliveries through the descriptor, control planes first behind etcd's quorum, drain and uncordon, the VIP handed to another control plane before its holder reboots, the plan of an API server change under the version skew policy, with `--set k8s.allowDowngrade=true` to undo an upgrade some control planes have not reached, and the cluster's health | rebuilt |
| Removal and revocation: `chalkctl node remove` drains a node through a control plane, and a control plane leaves etcd, before its name is retired; a retired name is refused by the API server's admission policy and its Node deleted, and the status lists the retired names | rebuilt |
| Rotations: `chalkctl rotate lab/cas`, `lab/serviceAccountKey` and `lab/encryptionKey`, the control planes in turn, with the kubelets' serving certificates, the add-ons' restart and the encrypted objects' rewrite | rebuilt |
| The cluster registry: the kind `ClusterRegistry` of `chalkos.k8s.registry`, `chalkos-k8s-registry` in `k8s-registry.service` on the nodes its endpoints name, the output `k8s-registry`, the diagnostic `k8s-registry`, and the registry mirrors that pull from it first; `chalkctl k8s registry-list`, `registry-delete` and `registry-gc`, and pushing with skopeo and an admin client file, as [docs/k8s/cluster-registry.md](docs/k8s/cluster-registry.md) describes | rebuilt |
| BGP: the kinds `BGPSpeaker` and `BGPPeer` of `chalkos.k8s.bgp`, FRR from chalkos-router's `nixosModules.frr` with the outputs `k8s-frr` and `k8s-bfd`, and the BGP block of `chalkctl status`, as [docs/k8s/bgp.md](docs/k8s/bgp.md) describes | rebuilt |

`frozen/` holds the flavor as it was inside chalkos, at trevex/chalkos `c6cc34db`. It has a
`go.mod` of its own, so the root module leaves it out, and it does not build. Each port moves the
files it rebuilds out of `frozen/` with `git mv`, so `git log --follow` keeps their history. The
last port deletes what is left.

## Build and test

```text
nix build .#k8s-1-37-kvm       # the image of Kubernetes 1.37 for KVM
nix build .#kubelet-1-37       # the kubelet of Kubernetes 1.37, built from source
nix flake check                # the image's tests, the Go tests and the lint
nix run .#update-pins          # after a change of releases.nix: the hashes of the releases' sources
```

`flake.nix` pins chalkos to a commit of its main branch and chalkos-router, the router flavor, to a
release, whose FRR module chalkos-k8s's BGP uses. `go.mod` requires the same versions once a package
of chalkos-k8s imports them, and the `lint` check fails when they differ.

## Licence

chalkos-k8s is licensed under the [Apache License 2.0](LICENSE). Its images also contain third-party
software, each component under its own licence; [NOTICE](NOTICE) says where to get their source.

## Releases

release-please cuts the releases from the Conventional Commits on main. On each push to main, the
`release` workflow opens or updates a draft release pull request with the next version and its
changelog. A maintainer marks it ready for review and merges it, and release-please then tags the
release, `vX.Y.Z`, and creates its GitHub release. `version.nix` holds the version, which
release-please sets. Publishing images and assets with a release is not set up yet.
