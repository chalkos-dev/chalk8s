# A chalkos-k8s cluster on real machines

A Kubernetes cluster of three control planes that also run workloads, on three amd64 machines with
one Ethernet port each on one network. The nodes have static IPv4 addresses, and the Kubernetes API
answers at a VIP that one control plane holds at a time. The guide "Build a cluster on real
machines" of the chalkos-k8s documentation,
https://k8s.chalkos.dev/guides/cluster-on-machines/, walks through it.

You need three machines with UEFI firmware and a TPM 2.0, four free IPv4 addresses on their
network, a USB stick of at least 1 GiB, and an x86-64 Linux workstation with Nix and flakes.

The files:

- `flake.nix` pins chalkos-k8s and builds the image the nodes run, `node-metal`, and the installer,
  with `chalkos.lib.mkImages` and `chalkos-k8s.nixosModules.k8s`.
- `chalkos.yaml` holds the cluster files: the cluster of the flavor `k8s` with the image its nodes
  run and its secrets file, and its nodes, the address chalkctl reaches each at and their config
  files. chalkctl reads the secrets file the Cluster names, so its commands need no `--secrets`.
- `cluster/cluster.yaml` holds the Kubernetes cluster every node shares, with its VIP, and the
  network flannel takes its VXLAN from.
- `cluster/endpoints.yaml` holds the Endpoint `api`: the address of the API server, which is the
  VIP, and its ports.
- `nodes/cp1.yaml` to `nodes/cp3.yaml` hold each node's disk, MAC address and static address.

```sh
# The flake sees the files git tracks.
git init && git add .
# A shell with chalkctl, chalkbuild, kubectl and jq of the chalkos that flake.lock pins.
nix develop
# The cluster's secrets, encrypted to your SSH key: cluster.age and cluster.pub.json.
chalkctl gen secrets --cluster cluster --recipient "$(cat ~/.ssh/id_ed25519.pub)"
# The cluster CA, which the image and the installer carry as their Bootstrap CA.
jq -r '.ca[0]' cluster.pub.json > bootstrap-ca.pem
git add . && git commit -m "A chalkos-k8s cluster"
# Build the image where the cluster files point, and the installer for the USB stick.
nix build .#node-metal -o images/node-metal
nix build .#installer -o installer
# Generate the materials the image declares, such as the Kubernetes CAs, into cluster.age.
chalkctl secrets sync
```

Replace the addresses of `chalkos.yaml`, `cluster/endpoints.yaml` and `nodes/` with free ones of
your network. Boot each machine from the installer, put each node's disk and MAC address into its
file, and check the files with `chalkctl validate`. Install each node with `chalkctl install`, with
`--address` set to the installer's address and the `--fingerprint` its console shows. Then bring
the cluster up with `chalkctl config apply --cluster cluster`, which bootstraps one control plane
and joins the others, and write an admin kubeconfig with `chalkctl k8s kubeconfig`.

The template builds its own image, which carries the cluster CA as its Bootstrap CA, so in
maintenance mode the nodes accept only the cluster's clients. A rotation of the cluster CA then
needs the image and the installer built again; a Bootstrap CA of the images' own, from
`chalkbuild bootstrap-ca new`, survives it. A cluster that needs nothing of its own can run the image
a chalkos-k8s release publishes for physical machines instead. Name it in `chalkos.yaml` by its
digest, `node-metal: {source: {oci: "ghcr.io/chalkos-dev/chalkos-k8s/k8s-1-37-metal:<tag>@sha256:<digest>"}}`.
The published image carries no Bootstrap CA.
