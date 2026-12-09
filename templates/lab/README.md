# A chalkos-k8s lab

A Kubernetes cluster of one control plane, `cp1`, and one worker, `w1`, run by `chalklab` as QEMU
virtual machines on this machine, with Secure Boot and a TPM each. The quick start of the
chalkos-k8s documentation, https://k8s.chalkos.dev/get-started/quick-start/, walks through it.

You need an x86-64 Linux machine with Nix and flakes, about 4 GiB of free memory (2 GiB for each
node), and access to `/dev/kvm`, which on most distributions means being in the `kvm` group; not
root.

The files:

- `flake.nix` pins chalkos-k8s, whose chalkos provides the tools, and builds the image the nodes
  run, `k8s-kvm`, with `chalkos.lib.mkImages` and `chalkos-k8s.nixosModules.k8s`.
- `chalkos.yaml` holds the cluster files: the cluster `lab` of the flavor `k8s` with its image and
  secrets file, and its nodes with their addresses and config files. chalkctl and chalklab read
  the secrets file the Cluster names, so `chalkctl secrets sync` and `chalklab create` need no
  `--secrets`.
- `cluster/` holds the config every node gets, `nodes/` each node's own.
- `chalklab.yaml` names the nodes chalklab runs, the MAC address of each and the port it forwards to
  cp1's API server.

```sh
# The flake sees the files git tracks.
git init && git add .
# A shell with chalklab, chalkctl, kubectl and jq of the chalkos that chalkos-k8s pins.
nix develop
# The cluster's secrets: lab.json, which stays out of git, and lab.pub.json, their public part.
chalkctl gen secrets --cluster lab --plaintext
# The cluster CA, which the image carries as its Bootstrap CA.
jq -r '.ca[0]' lab.pub.json > bootstrap-ca.pem
git add lab.pub.json bootstrap-ca.pem
# The image where the cluster files point.
nix build .#k8s-kvm -o images/k8s-kvm
# The materials the image declares, such as the Kubernetes CAs, into lab.json.
chalkctl secrets sync --cluster lab
# Commit flake.lock with the rest, so the lab keeps the same versions.
git add . && git commit -m "A chalkos-k8s lab"
# Check the nodes' config against the image, start the VMs and install the nodes.
chalkctl validate
chalklab create
```

`chalklab create` prints the commands that follow, which export the lab's client file as
`CHALKOSCONFIG` and its cluster files as `CHALKOSFILE`. Bring the cluster up and write an admin
kubeconfig:

```sh
# cp1 bootstraps the cluster, then w1 joins it.
chalkctl config apply --cluster lab --secrets=lab.json
chalkctl k8s kubeconfig --secrets=lab.json
```

The kubeconfig names the API server at cp1's address on the lab network, `192.168.100.11`, which
this machine does not reach. `chalklab status` lists the port on 127.0.0.1 that it forwards to
cp1's port 6443, as `6443=127.0.0.1:<port>`. Point the kubeconfig there; the API server's
certificate names `kubernetes`:

```sh
kubectl --kubeconfig kubeconfig config set-cluster lab \
  --server=https://127.0.0.1:<port> --tls-server-name=kubernetes
export KUBECONFIG=$PWD/kubeconfig
kubectl get nodes
```

To change a node's config, edit the YAML of `cluster/` or `nodes/`, check it, and deliver it:

```sh
chalkctl validate
chalkctl config apply w1 --secrets=lab.json
```

To upgrade the lab after a change to `flake.nix`, commit, build the image again, sign a copy of it
with the lab's db key, and upgrade the nodes with the copy. The copy's directory must not exist
yet, so remove the copy of an earlier upgrade first:

```sh
nix build .#k8s-kvm -o images/k8s-kvm
rm -rf images/k8s-kvm-signed
chalklab sign images/k8s-kvm --out images/k8s-kvm-signed
chalkctl upgrade --image images/k8s-kvm-signed
```

The upgrade follows the flavor's descriptor: the control plane first, each node drained before its
reboot and uncordoned after it. The lab has a single control plane, so etcd and the API server are
down while cp1 reboots.
