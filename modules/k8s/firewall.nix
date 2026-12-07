# The firewall of images that run Kubernetes: the kubelet's and the NodePorts' ports, the control
# plane's ports, which only control planes open, and flannel's VXLAN, accepted only when sent to
# the node's addresses.
{
  chalkos-k8s,
  chalkosLib,
  config,
  lib,
  pkgs,
  ...
}:
let
  flannel = config.chalkos.k8s.cni.provider == "flannel";
  exe = lib.getExe chalkos-k8s;

  # flannel's VXLAN carries pod traffic unauthenticated, so it is accepted only when sent to the
  # node's addresses, which flanneld uses and other nodes send to: on the interface holding one,
  # or on any for one on a loopback or dummy interface. chalkos-k8s prepare picks them after the
  # firewall started, so a table of chalkos-k8s's own, which it fills (pkg/kubernetes/vxlan), marks
  # such packets, and the firewall accepts what carries the mark. The firewall's reloads leave that
  # table alone.
  vxlanFirewall = flannel && config.networking.firewall.enable;
  # The packet mark bit chalkos-k8s's table sets, vxlan.Mark; the vxlan-rule check fails when the
  # two differ.
  vxlanMark = "0x01000000";

  # A packet mark bit of the control plane's ports, which k8s-controlplane sets; kube-proxy
  # (0x4000, 0x8000), flannel and the VXLAN rule leave it alone. It is cleared on every packet
  # the node receives, so a network plugin of the cluster's own (cni.provider "none") must not
  # use it.
  controlPlaneMark = "0x02000000";
in
{
  config = {
    systemd.services.k8s-prepare = lib.mkIf vxlanFirewall {
      after = [ "nftables.service" ];
      path = [ pkgs.nftables ];
      serviceConfig = {
        # No VXLAN is accepted while the addresses are picked, nor when none are found.
        ExecStartPre = [ "${exe} vxlan-rule" ];
        # The preparation fills the table last, so the node is marked prepared only with the rules
        # in place, and a failure to fill it is the preparation's.
        ExecStart = lib.mkForce "${exe} prepare --vxlan-rule";
      };
    };

    # chalkos-k8s controlplane makes etcd's directory on a control plane, by the Node document's
    # type. The NixOS firewall drops what its own input chain does not accept, whatever other tables
    # do, so with the firewall it loads a table of its own, k8s-controlplane, that only marks TCP to
    # 6443, 2379 and 2380 on a control plane, and the firewall accepts what carries the mark. The
    # firewall's reloads leave the table alone. On a worker the table goes.
    systemd.services.k8s-controlplane = {
      description = "Open the control plane's ports and make etcd's directory by the node's type";
      chalkos.kinds = [ "Node" ];
      wantedBy = [ "multi-user.target" ];
      after = [
        "chalkos-config.service"
        "local-fs.target"
      ]
      ++ lib.optional config.networking.firewall.enable "nftables.service";
      unitConfig.RequiresMountsFor = "/var/lib/etcd";
      before = [
        "k8s-prepare.service"
        "kubelet.service"
      ];
      path = lib.optional config.networking.firewall.enable pkgs.nftables;
      serviceConfig = chalkosLib.sandbox.noExec // {
        Type = "oneshot";
        RemainAfterExit = true;
        ExecStart =
          "${exe} controlplane"
          + lib.optionalString config.networking.firewall.enable " --firewall-mark ${controlPlaneMark}";
      };
    };

    networking.firewall = {
      allowedTCPPorts = [ 10250 ];
      allowedTCPPortRanges = [
        {
          from = 30000;
          to = 32767;
        }
      ];
      # Accept what k8s-controlplane and k8s-vxlan marked. Their tables clear the marks
      # after this chain, so neither these packets nor those they carry keep them. etcd's
      # clients and peers on the other control-plane nodes need 2379 and 2380; etcd accepts only
      # certificates of its CA there. Known limitation: the ports are open to every source, not
      # only to the cluster's node addresses.
      extraInputRules = lib.concatStringsSep "\n" (
        [
          "tcp dport { 6443, 2379, 2380 } meta mark & ${controlPlaneMark} == ${controlPlaneMark} accept"
        ]
        ++ lib.optional flannel "udp dport 8472 meta mark & ${vxlanMark} == ${vxlanMark} accept"
      );
    };

    # The control plane's ports read the Node document when they start; it references no
    # Secret.
    chalkos.effects.controlplane-ports = {
      when = chalkosLib.cel.specsChanged "k8s.chalkos.dev/v1alpha1" "Node";
      restart = [ "k8s-controlplane.service" ];
    };
  };
}
