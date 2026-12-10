# A chalkos-k8s lab

A Kubernetes cluster of one control plane, `cp1`, and one worker, `w1`, which `chalklab` runs as
QEMU virtual machines on this machine, each with Secure Boot and a TPM. The
[quick start](https://k8s.chalkos.dev/get-started/quick-start/) walks through it.

You need an x86-64 Linux machine with Nix and flakes, about 4 GiB of free memory, and access to
`/dev/kvm`; not root.

The files:

- `flake.nix` pins chalkos-k8s and builds the nodes' image, `k8s-kvm`.
- `chalkos.yaml` holds the cluster files: the cluster `lab`, its image and secrets file, and its
  nodes with their addresses and config files.
- `cluster/` holds the config every node gets, `nodes/` each node's own.
- `chalklab.yaml` names the VMs, their MAC addresses and the port forwarded to cp1's API server.

```sh
git init && git add .                  # the flake sees the files git tracks
nix develop                            # chalklab, chalkctl, kubectl and jq
chalkctl gen secrets --cluster lab --plaintext
jq -r '.ca[0]' lab.pub.json > bootstrap-ca.pem   # the image's Bootstrap CA
git add lab.pub.json bootstrap-ca.pem
nix build .#k8s-kvm -o images/k8s-kvm
chalkctl secrets sync --cluster lab    # the Kubernetes CAs the image declares
git add . && git commit -m "A chalkos-k8s lab"
chalkctl validate
chalklab create                        # start the VMs and install the nodes
chalkctl config apply --cluster lab --secrets=lab.json   # cp1 bootstraps, w1 joins
chalkctl k8s kubeconfig --secrets=lab.json
```

> [!NOTE]
> The lab keeps the secrets file, `lab.json`, in plain text for simplicity. The file holds the
> cluster's private keys, so a real deployment encrypts it with age or SOPS, as
> [Manage secrets](https://chalkos.dev/operate/secrets/) describes.

The kubeconfig names cp1's address on the lab network, which this machine does not reach. The quick
start's [Use the cluster with kubectl](https://k8s.chalkos.dev/get-started/quick-start/#use-the-cluster-with-kubectl)
points it at the port chalklab forwards, and its later steps change the lab.

To upgrade the lab after a change to `flake.nix`, build the image again, sign a copy with the lab's
db key, and upgrade the nodes with the copy. Remove the copy of an earlier upgrade first:

```sh
nix build .#k8s-kvm -o images/k8s-kvm
rm -rf images/k8s-kvm-signed
chalklab sign images/k8s-kvm --out images/k8s-kvm-signed
chalkctl upgrade --image images/k8s-kvm-signed
```
