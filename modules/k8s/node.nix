# The node's part of the cluster: chalk8s-prepare picks the node's addresses and writes the
# kubelet's files and, on a control plane, the control plane's certificates and static pods, from
# the output chalk8s-cluster and the materials it is granted; the kubelet then runs from them. A
# node in no cluster, without a kubeconfig, runs no kubelet.
{
  chalk8s,
  chalkosLib,
  config,
  lib,
  pkgs,
  ...
}:
let
  kubelet = pkgs.chalkos.trimPackage {
    from = config.chalk8s.package;
    pname = "kubelet";
    keep = [ "kubelet" ];
  };
  run = "/run/chalk8s";
  units = [
    "chalk8s-prepare.service"
    "kubelet.service"
  ];
in
{
  assertions = [
    {
      assertion = toString (config.boot.kernel.sysctl."vm.memfd_noexec" or 0) != "2";
      message = "vm.memfd_noexec is ${
        toString config.boot.kernel.sysctl."vm.memfd_noexec"
      }; k8s images need it at most 1, as runc may run containers from a memfd";
    }
  ];

  boot.kernelModules = [
    "overlay"
    "br_netfilter"
    "vxlan"
  ];
  # The bridge's packets pass iptables, as kube-proxy needs; the rest are the values the kubelet's
  # protectKernelDefaults checks, beside chalkos's kernel.panic and kernel.panic_on_oops.
  boot.kernel.sysctl = {
    "net.bridge.bridge-nf-call-iptables" = 1;
    "net.bridge.bridge-nf-call-ip6tables" = 1;
    "vm.overcommit_memory" = 1;
    "vm.panic_on_oom" = 0;
    "kernel.keys.root_maxkeys" = 1000000;
    "kernel.keys.root_maxbytes" = 25000000;
  };

  # The materials the preparation reads: every one a control plane holds, and a worker's trust and
  # kubelet client certificate. A unit is granted those the node
  # holds of them.
  chalkos.secrets.grantTo."chalk8s-prepare.service" = [
    "ca"
    "frontProxyCA"
    "etcdCA"
    "kubeletServingCA"
    "serviceAccountKey"
    "encryptionKey"
    "kubeletClient"
  ];

  systemd.services.chalk8s-prepare = {
    description = "Prepare the node's Kubernetes certificates and configuration";
    wantedBy = [ "multi-user.target" ];
    wants = [ "chalkos-node-addresses.target" ];
    after = [
      "chalkos-config.service"
      "local-fs.target"
      "chalkos-node-addresses.target"
    ];
    before = [ "kubelet.service" ];
    # Without the output's files the node is in no cluster.
    unitConfig.ConditionPathExists = "/run/chalkos/outputs/chalk8s-cluster/cluster.json";
    serviceConfig = chalkosLib.sandbox.noExec // {
      Type = "oneshot";
      RemainAfterExit = true;
      ExecStart = "${lib.getExe chalk8s} prepare";
      StateDirectory = "chalk8s";
      RuntimeDirectory = "chalk8s";
      RuntimeDirectoryPreserve = true;
    };
  };

  chalkos.storage.execPaths."/var/lib/kubelet".dev = true;
  # The flavor's runtime files, which the preparation and the registry credentials write.
  systemd.tmpfiles.rules = [ "d ${run} 0755 root root -" ];

  systemd.services.kubelet = {
    description = "Kubernetes kubelet";
    wantedBy = [ "multi-user.target" ];
    wants = [
      "containerd.service"
      "network-online.target"
      "chalk8s-registry-credentials.service"
    ];
    requires = [ "chalk8s-prepare.service" ];
    after = [
      "containerd.service"
      "chalk8s-prepare.service"
      "chalk8s-registry-credentials.service"
      "network-online.target"
    ];
    unitConfig = {
      # A node that left its cluster keeps the prepared files; without the cluster output it runs no
      # kubelet, also when the kubelet restarts.
      ConditionPathExists = [
        "/run/chalkos/outputs/chalk8s-cluster/cluster.json"
        "${run}/kubelet/kubeconfig"
      ];
      RequiresMountsFor = [
        "/var/lib/etcd"
        "/var/lib/kubelet"
      ];
    };
    path = [
      pkgs.util-linux
      pkgs.iproute2
    ];
    serviceConfig = {
      EnvironmentFile = [
        "${run}/kubelet/flags"
        "-${run}/credential-provider/flags"
      ];
      ExecStart = lib.concatStringsSep " " [
        "${kubelet}/bin/kubelet"
        "--config=${run}/kubelet/config.json"
        "--kubeconfig=${run}/kubelet/kubeconfig"
        "--cert-dir=/var/lib/kubelet/pki"
        "$KUBELET_CREDENTIAL_PROVIDER_ARGS"
        "$KUBELET_ARGS"
      ];
      Restart = "always";
      RestartSec = 10;
    };
    startLimitIntervalSec = 0;
  };

  # A new cluster or new settings of the node, or new materials, prepare the node again and
  # restart its kubelet; the preparation's error says why a node runs no kubelet.
  chalkos.effects =
    let
      effect = {
        restart = units;
        start = true;
        hint = {
          text = "the node runs no kubelet: preparation failed";
          file = "${run}/prepare.error";
        };
      };
    in
    {
      k8s-node = effect // {
        outputs = [ "chalk8s-cluster" ];
        # The control plane's ports and etcd's directory are ready before the kubelet starts.
        after = [ "controlplane-ports" ];
      };
      k8s-materials = effect // {
        when = "facts.materials != oldFacts.materials";
      };
    };

  chalkos.upgrade.healthUnits = [ "chalk8s-prepare.service" ];
}
