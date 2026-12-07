# The flavor's features, each on or off with its option chalkos.k8s.<feature>.enable: registry.nix
# the cluster registry, bgp.nix BGP with chalkos-router's FRR, ceph.nix, kubevirt.nix and
# longhorn.nix the host's part of their storage and virtual machines, nvidia.nix NVIDIA's GPUs. kernel.nix adds the kernel module groups
# every Kubernetes image and the features load, and host.nix the links below /usr that the features'
# host tools take.
{
  imports = [
    ./kernel.nix
    ./host.nix
    ./registry.nix
    ./bgp.nix
    ./ceph.nix
    ./kubevirt.nix
    ./longhorn.nix
    ./nvidia.nix
  ];
}
