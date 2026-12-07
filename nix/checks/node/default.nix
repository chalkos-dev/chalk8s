# The VM check node: a control plane comes up from what chalkos-k8s prepares and its kubelet
# registers with it. The image's own renderer renders config.yaml, as the image's tests render an
# example, into the output k8s-cluster; test/nodecheck/materials cuts the materials of a new
# cluster's control plane as chalkd grants them to k8s-prepare. In one VM of 2 GiB, chalkos-k8s
# prepare writes the kubelet's files, the control plane's certificates and, the node being marked
# bootstrapped, the static pods of etcd, the API server, the controller manager and the scheduler;
# containerd runs them from images imported from nix/testing, without network access, and the
# kubelet registers the Node r1 with the API server, as kubectl, with the kubelet's own credentials,
# shows.
{
  pkgs,
  lib,
  nixos,
  chalkos-k8s,
  images,
}:
let
  # The image with a test of config.yaml, whose output k8s-cluster the check runs from.
  tested = nixos.extendModules {
    modules = [
      {
        chalkos.tests.node = {
          node = "r1";
          config = ./config.yaml;
        };
      }
    ];
  };
  cluster = "${tested.config.system.build.chalkosTestResults}/node/outputs/k8s-cluster";
  facts = tested.config.environment.etc."chalkos/flavor-facts.json".source;
  kubelet = tested.config.chalkos.k8s.package;
  materials = pkgs.runCommand "chalkos-k8s-node-check-materials" { } ''
    ${
      chalkos-k8s.overrideAttrs {
        pname = "chalkos-k8s-node-check-materials";
        subPackages = [ "test/nodecheck/materials" ];
        meta.mainProgram = "materials";
      }
    }/bin/materials r1 $out
  '';
  # The images the control plane's static pods and the pod sandbox run, by their pinned
  # references, as config.yaml names them.
  pinned = lib.filterAttrs (
    ref: _:
    lib.any (name: lib.hasPrefix name ref) [
      "registry.k8s.io/kube-apiserver:v1.37.3@"
      "registry.k8s.io/kube-controller-manager:v1.37.3@"
      "registry.k8s.io/kube-scheduler:v1.37.3@"
      "registry.k8s.io/etcd:"
      "registry.k8s.io/pause:"
    ]
  ) images.layouts;
  # Each as an OCI archive whose index names its manifest by the tag and by the digest, as
  # containerd's ctr import takes the names of an archive.
  archive =
    ref: layout:
    let
      named = lib.head (lib.splitString "@" ref);
      # The repository: the name without its tag; no registry of these names a port.
      repo = lib.head (lib.splitString ":" named);
      digest = lib.last (lib.splitString "@" ref);
    in
    pkgs.runCommand "image.tar" { nativeBuildInputs = [ pkgs.jq ]; } ''
      cp -r --no-preserve=mode ${layout} layout
      jq --arg tag ${lib.escapeShellArg named} --arg digest ${lib.escapeShellArg "${repo}@${digest}"} \
        '.manifests = [.manifests[0] + {annotations: {"io.containerd.image.name": $tag}},
                       .manifests[0] + {annotations: {"io.containerd.image.name": $digest}}]' \
        layout/index.json >index.json
      mv index.json layout/index.json
      tar -C layout -cf $out .
    '';
  archives = lib.mapAttrsToList archive pinned;
  pause = lib.findFirst (ref: lib.hasPrefix "registry.k8s.io/pause:" ref) null (lib.attrNames pinned);
  run = "/run/k8s";
in
pkgs.testers.runNixOSTest {
  name = "chalkos-k8s-node";
  nodes.machine = {
    virtualisation.memorySize = 2048;
    virtualisation.cores = 2;
    virtualisation.diskSize = 4096;
    boot.kernelModules = [
      "overlay"
      "br_netfilter"
    ];
    boot.kernel.sysctl = {
      "net.ipv4.ip_forward" = 1;
      "net.bridge.bridge-nf-call-iptables" = 1;
      # The values the kubelet's protectKernelDefaults checks, which node.nix and chalkos's
      # appliance set on the image.
      "vm.overcommit_memory" = 1;
      "vm.panic_on_oom" = 0;
      "kernel.panic" = 10;
      "kernel.panic_on_oops" = 1;
      "kernel.keys.root_maxkeys" = 1000000;
      "kernel.keys.root_maxbytes" = 25000000;
    };
    networking.firewall.enable = false;
    # The kubelet's config names resolved's resolv.conf, as chalkos's nodes run resolved.
    services.resolved.enable = true;
    environment.systemPackages = [
      pkgs.kubectl
      pkgs.containerd
    ];
    environment.etc."chalkos/flavor-facts.json".source = facts;
    virtualisation.containerd = {
      enable = true;
      # Its settings as containerd.nix gives the image's, without the CNI the static pods need not.
      settings = lib.mkForce {
        version = 4;
        plugins."io.containerd.cri.v1.images".pinned_images.sandbox = pause;
        plugins."io.containerd.cri.v1.runtime".containerd.runtimes.runc.options.SystemdCgroup = true;
      };
    };
    # The output k8s-cluster where chalkd keeps it, as the image's units read it.
    systemd.tmpfiles.rules = [
      "d /run/chalkos/outputs 0755 root root -"
      "L+ /run/chalkos/outputs/k8s-cluster - - - - ${cluster}"
      "d ${run} 0755 root root -"
      "d /var/lib/k8s 0755 root root -"
    ];
    # The kubelet as node.nix runs it, started by the test once the node is prepared.
    systemd.services.kubelet = {
      description = "Kubernetes kubelet";
      after = [ "containerd.service" ];
      path = [
        pkgs.util-linux
        pkgs.iproute2
      ];
      serviceConfig = {
        EnvironmentFile = [ "${run}/kubelet/flags" ];
        ExecStart = lib.concatStringsSep " " [
          "${kubelet}/bin/kubelet"
          "--config=${run}/kubelet/config.json"
          "--kubeconfig=${run}/kubelet/kubeconfig"
          "--cert-dir=/var/lib/kubelet/pki"
          "$KUBELET_ARGS"
        ];
        Restart = "always";
        RestartSec = 5;
      };
    };
  };
  testScript = ''
    machine.wait_for_unit("containerd.service")
    ${lib.concatMapStrings (a: ''
      machine.succeed("ctr -n k8s.io images import ${a}")
    '') archives}
    # A bootstrapped control plane, so the preparation writes its static pods; k8s-agent's
    # bootstrap marks it so.
    machine.succeed("touch /var/lib/k8s/bootstrapped")
    machine.succeed("CREDENTIALS_DIRECTORY=${materials} ${lib.getExe chalkos-k8s} prepare >&2")
    machine.succeed("test -f ${run}/manifests/kube-apiserver.json")
    machine.succeed("systemctl start kubelet.service")
    machine.wait_until_succeeds(
        "kubectl --kubeconfig ${run}/kubelet/kubeconfig get node r1 >&2", timeout=300
    )
  '';
}
