# A chalkos-k8s cluster on real machines

A Kubernetes cluster of three control planes that also run workloads, on three amd64 machines with
one Ethernet port each on one network. The nodes have static IPv4 addresses, and the Kubernetes API
answers at a VIP that one control plane holds at a time. The guide
[Build a cluster on real machines](https://k8s.chalkos.dev/guides/cluster-on-machines/) walks
through it.

You need three machines with UEFI firmware and a TPM 2.0, four free IPv4 addresses on their
network, a USB stick of at least 1 GiB, and an x86-64 Linux workstation with Nix and flakes.

The files:

- `flake.nix` pins chalkos-k8s and builds the nodes' image, `node-metal`, and the installer.
- `chalkos.yaml` holds the cluster files: the cluster, its image and secrets file, and its nodes
  with the address chalkctl reaches each at and their config files.
- `cluster/cluster.yaml` holds the Kubernetes cluster with its VIP, and `cluster/endpoints.yaml`
  the Endpoint `api` of the API server.
- `nodes/cp1.yaml` to `nodes/cp3.yaml` hold each node's disk, MAC address and static address.

```sh
git init && git add .                  # the flake sees the files git tracks
nix develop                            # chalkctl, chalkbuild, kubectl and jq
chalkctl gen secrets --cluster cluster --plaintext
jq -r '.ca[0]' cluster.pub.json > bootstrap-ca.pem   # the image's Bootstrap CA
git add . && git commit -m "A chalkos-k8s cluster"
nix build .#node-metal -o images/node-metal
nix build .#installer -o installer
chalkctl secrets sync                  # the Kubernetes CAs the image declares
```

> [!NOTE]
> The template keeps the secrets file, `cluster.json`, in plain text for simplicity. The file holds
> the cluster's private keys, so a real deployment encrypts it with age or SOPS, as
> [Manage secrets](https://chalkos.dev/operate/secrets/) describes.

Then adapt the addresses, install each machine from the installer and bring the cluster up, as the
guide describes. The image carries the cluster CA as its Bootstrap CA, so a machine that waits for
its install accepts only the cluster's clients;
[The Bootstrap CA in the images](https://chalkos.dev/get-started/decisions/#the-bootstrap-ca-in-the-images)
explains the trade-off. A cluster that needs nothing of its own can run the published image
instead, as the guide's "Published image" tabs show.
