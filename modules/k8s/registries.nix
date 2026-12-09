# The node's registries on images that run Kubernetes: containerd's mirrors, from the Mirror and
# Registry documents and, with the cluster registry, its ClusterRegistry and the node's static
# addresses, and the kubelet's registry credentials, from the Registry documents.
{
  chalkos-k8s,
  chalkosLib,
  config,
  lib,
  ...
}:
let
  inherit (chalkosLib) cel;
  oci = "oci.chalkos.dev/v1alpha1";
  k8s = "k8s.chalkos.dev/v1alpha1";
  clusterRegistry = config.chalkos.k8s.registry.enable;
in
{
  config = {
    # chalkos-k8s renders each registry's hosts.toml from the Mirror and Registry documents, so
    # containerd also reaches a registry over plain HTTP when its Registry allows it. It swaps the
    # files in for /run/containerd/certs.d in one rename, so containerd never reads a mix of two
    # configs nor finds none; a document it cannot read leaves them as they were. With the cluster
    # registry, its endpoints come first, the one the node serves first of them, by the node's
    # static addresses; containerd verifies them by the cluster CAs in /run/chalkos/node and
    # presents the node's certificate, which chalkd grants the unit and renews by restarting it.
    systemd.services.k8s-registry-mirrors = {
      description = "Write containerd's registry hosts from the config";
      chalkos.kinds = [
        "Mirror"
        "Registry"
      ]
      ++ lib.optionals clusterRegistry [
        "ClusterRegistry"
        "Network"
      ];
      wantedBy = [ "containerd.service" ];
      before = [ "containerd.service" ];
      after = [ "chalkos-config.service" ];
      # It reads the documents and writes below /run/containerd alone, which needs no capability:
      # the swap renames certs.d within it.
      serviceConfig = chalkosLib.sandbox.hardened // {
        ReadWritePaths = [ "/run/containerd" ];
        Type = "oneshot";
        RemainAfterExit = true;
        ExecStart = "${lib.getExe chalkos-k8s} registry-mirrors";
      };
    };

    # The kubelet's credential provider, which is chalkos-k8s, and the node's registry credentials,
    # from the Registry documents and the passwords chalkd grants the unit. It keeps the
    # credentials in a directory readable by root alone.
    systemd.services.k8s-registry-credentials = {
      description = "Write the kubelet's registry credentials from the config";
      chalkos.kinds = [ "Registry" ];
      wantedBy = [ "multi-user.target" ];
      before = [ "kubelet.service" ];
      after = [ "chalkos-config.service" ];
      # It reads the documents and its credentials and writes below /run/chalkos alone, which needs
      # no capability.
      serviceConfig = chalkosLib.sandbox.hardened // {
        ReadWritePaths = [ "/run/k8s" ];
        Type = "oneshot";
        RemainAfterExit = true;
        ExecStart = "${lib.getExe chalkos-k8s} registry-credentials";
      };
    };

    chalkos.secrets.grantTo."k8s-registry-mirrors.service" = lib.mkIf clusterRegistry [ "node" ];

    # The registry mirrors read the Mirror and Registry documents when they start, and the
    # ClusterRegistry and the Network documents, which give the node's static addresses; no
    # password reaches hosts.toml, so a changed Secret alone restarts nothing.
    chalkos.effects.registry-mirrors = {
      when = lib.concatStringsSep " || " (
        [
          (cel.specsChanged oci "Mirror")
          (cel.specsChanged oci "Registry")
        ]
        ++ lib.optionals clusterRegistry [
          (cel.specsChanged k8s "ClusterRegistry")
          "(size(${
            cel.documents "config" k8s "ClusterRegistry"
          }) > 0 && ${cel.specsChanged "networkd.chalkos.dev/v1alpha1" "Network"})"
        ]
      );
      restart = [ "k8s-registry-mirrors.service" ];
    };
    # The kubelet reads its credential provider's config when it starts and caches answers, so a
    # Registry change, or a change of a password it references, writes the files again and starts
    # the kubelet again, which empties the cache; its pods keep running.
    chalkos.effects.registry-credentials = {
      kinds = [ "Registry" ];
      restart = [
        "k8s-registry-credentials.service"
        "kubelet.service"
      ];
    };
  };
}
