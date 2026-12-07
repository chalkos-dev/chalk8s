# The pod network the image ships. flannel connects pods across nodes with VXLAN; none leaves the
# choice to the cluster's Addon documents. chalkos-k8s renders flannel's objects from the node's
# config.
{
  config,
  lib,
  pkgs,
  ...
}:
let
  cfg = config.chalkos.k8s.cni;
  # The reference plugins nixpkgs builds, such as bridge and portmap.
  referencePlugins = map baseNameOf pkgs.cni-plugins.subPackages;
  # What flannel's network runs: flannel delegates to bridge with host-local addresses, portmap
  # serves host ports, and containerd sets up each pod's loopback with loopback.
  flannelPlugins = [
    "bridge"
    "host-local"
    "loopback"
    "portmap"
  ];
in
{
  options.chalkos.k8s.cni = {
    plugins = lib.mkOption {
      type = lib.types.listOf (lib.types.enum referencePlugins);
      example = [ "bandwidth" ];
      description = ''
        CNI reference plugins the image ships, in containerd's plugin directory. With
        `flannel` they are bridge, host-local, loopback and portmap, which its network runs,
        besides flannel's own plugin; with `none` every reference plugin nixpkgs builds, since
        the cluster's own network may use any. Definitions add to these; `lib.mkForce`
        replaces them. containerd searches `/opt/cni/bin`, where CNI DaemonSets install their
        plugins, before this directory, so a DaemonSet's plugin of the same name wins.
      '';
    };
  };

  # A definition rather than the option's default, so an image's definitions add to it.
  config.chalkos.k8s.cni.plugins =
    if cfg.provider == "flannel" then flannelPlugins else referencePlugins;
}
