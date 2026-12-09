# chalkos-k8s

chalkos-k8s is the Kubernetes flavor of [chalkos](https://chalkos.dev/), which builds API-driven,
immutable Linux distributions from NixOS modules. It runs on a stock chalkd and the stock modules of
chalkos, as an out-of-tree flavor. Its kinds are in the API group `k8s.chalkos.dev/v1alpha1`, and
its images carry the flavor `k8s`. Its documentation is at
[k8s.chalkos.dev](https://k8s.chalkos.dev/), built from `docs/` with `nix build .#docs`.

## What the flavor holds

- The kinds `Node`, `Cluster`, `Addon` and `Flannel`, with the rules that keep settings once a node holds Kubernetes materials
- The Kubernetes releases 1.35, 1.36 and 1.37 and their kubelet builds
- The images `k8s-<minor>-kvm` and `k8s-<minor>-metal` of each release, and their tests
- The cluster model: the output `k8s-cluster`, the cluster and the node's settings its documents give, rendered by `chalkos-k8s render cluster`
- Storage and GPU features: `chalkos.k8s.ceph`, `kubevirt` and `longhorn`, `chalkos.k8s.nvidia` with containerd's `nvidia` handler, the kernel module groups `kubernetes`, `kubevirt` and `gpu`, and `chalkos.k8s.hostTools`
- Node preparation: `chalkos-k8s prepare` in `k8s-prepare.service` from the cluster output and the granted materials, the kubelet, the materials' declarations and shares
- containerd and the CNI (flannel or none), the control plane's ports and the VXLAN rule, the registry mirrors, and the kubelet's registry credentials and credential provider
- The agent: `chalkos-k8s agent` (the control plane's loop with the add-ons and the serving-certificate approver, the control-plane certificates' renewal, the join and the bootstrap) and `chalkos-k8s vip`, their units and grants, node certificate renewal through `renewVia`
- The delivery check: `check-delivery` of `chalkos-k8s-hooks`, which refuses materials meant for another kind of node or another node, and waits while the agent joins etcd
- Bring-up: `chalkctl config apply` bootstraps the first control plane and joins the other nodes through the descriptor's `bootstrap` and `join`
- Status and etcd operations: the `status` hook's section of `chalkctl status`, and `chalkctl k8s etcd-members`, `etcd-leave` and `etcd-remove-member`
- The `kubeconfig` operation: `chalkctl k8s kubeconfig` writes an admin kubeconfig, issued from the cluster's Kubernetes CA in the secrets file
- The rollout: upgrades, reboots and deliveries through the descriptor, control planes first behind etcd's quorum, drain and uncordon, the VIP handed to another control plane before its holder reboots, the plan of an API server change under the version skew policy, with `--set k8s.allowDowngrade=true` to undo an upgrade some control planes have not reached, and the cluster's health
- Removal and revocation: `chalkctl node remove` drains a node through a control plane, and a control plane leaves etcd, before its name is retired; a retired name is refused by the API server's admission policy and its Node deleted, and the status lists the retired names
- Rotations: `chalkctl rotate lab/cas`, `lab/serviceAccountKey` and `lab/encryptionKey`, the control planes in turn, with the kubelets' serving certificates, the add-ons' restart and the encrypted objects' rewrite
- The cluster registry: the kind `ClusterRegistry` of `chalkos.k8s.registry`, `chalkos-k8s-registry` in `k8s-registry.service` on the nodes its endpoints name, the output `k8s-registry`, the diagnostic `k8s-registry`, and the registry mirrors that pull from it first; `chalkctl k8s registry-list`, `registry-delete` and `registry-gc`, and pushing with skopeo and an admin client file, as [Run an air-gapped cluster with the cluster registry](https://k8s.chalkos.dev/k8s/cluster-registry/) describes
- BGP: the kinds `BGPSpeaker` and `BGPPeer` of `chalkos.k8s.bgp`, FRR from chalkos-router's `nixosModules.frr` with the outputs `k8s-frr` and `k8s-bfd`, and the BGP block of `chalkctl status`, as [Announce addresses with BGP](https://k8s.chalkos.dev/k8s/bgp/) describes
- Templates `lab` and `cluster-metal` (`nix flake init -t github:chalkos-dev/chalkos-k8s#lab`), and the examples `homelab` and `bgp-extension`

## Build and test

```text
nix build .#k8s-1-37-kvm       # the image of Kubernetes 1.37 for KVM
nix build .#kubelet-1-37       # the kubelet of Kubernetes 1.37, built from source
nix flake check                # the image's tests, the Go tests and the lint
nix run .#update-pins          # after a change of releases.nix: the hashes of the releases' sources
```

`flake.nix` pins chalkos and chalkos-router, the router flavor whose FRR module chalkos-k8s's BGP
uses, each to a release. `go.mod` requires the same versions once a package of chalkos-k8s imports
them, and the `lint` check fails when they differ.

## Licence

chalkos-k8s is licensed under the [Apache License 2.0](LICENSE). Its images also contain third-party
software, each component under its own licence; [NOTICE](NOTICE) says where to get their source.

## Releases

release-please cuts the releases from the Conventional Commits on main. On each push to main, the
`release` workflow opens or updates a draft release pull request with the next version and its
changelog. A maintainer marks it ready for review and merges it, and release-please then tags the
release, `vX.Y.Z`, and creates its GitHub release. `version.nix` holds the version, which
release-please sets. The `release` workflow then pushes each image to
`ghcr.io/chalkos-dev/chalkos-k8s`, with a KubeVirt containerDisk of each KVM image, and signs it
with cosign. It uploads the images' SPDX SBOMs and their checksums as the release's assets, signed
and with provenance attestations, and adds the image digests and the commands that verify them to
the release notes.
