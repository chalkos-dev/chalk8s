# The cluster registry, while chalkos.k8s.registry.enable is true: the ClusterRegistry kind, one
# per cluster, whose endpoints name the nodes that serve it. On those nodes alone the output
# k8s-registry renders the port, and chalkos-k8s-registry serves on it in k8s-registry.service, as
# a user of its own, behind a firewall table that opens the port. The unit is ready once the port
# listens, so the effects after its restart, the kubelet's among them, find it answering. chalkd
# grants it the node's certificate and key, and it reads the node's trust from /run/chalkos/node
# at each request: its port serves reads to a certificate of the cluster CA, a node's or a client
# file's, or of one of the readerCAs, other clusters' CAs, and writes to an admin's client file
# alone. Its socket serves reads to its group, as the diagnostic k8s-registry lists its
# repositories. The hooks registry-catalog, registry-delete and registry-gc reach the socket as
# members of its group, and the operations registry-list, registry-delete and registry-gc run them
# on every node: an image is pushed to every endpoint, as nothing copies images between them.
{
  chalkos-k8s,
  chalkosLib,
  config,
  k8sTypes,
  lib,
  pkgs,
  ...
}:
let
  inherit (lib) mkOption types;
  inherit (chalkosLib) cel on;
  inherit (chalkosLib.sandbox) hardened;
  inherit (chalkosLib.types) address;
  inherit (k8sTypes) group;
  cfg = config.chalkos.k8s.registry;
  # The Node documents of the delivered config, by name.
  nodes = cel.documents "config" "${group.group}/${group.version}" "Node";

  chalkos-k8s-registry = pkgs.callPackage ../../nix/packages/chalkos-k8s-registry.nix { };
  chalkos-k8s-hooks = pkgs.callPackage ../../nix/packages/chalkos-k8s-hooks.nix { };
  inherit (config.chalkos) hooks;
  # A hook of the cluster registry: chalkos-k8s-hooks as a member of the registry's group, which
  # reaches its socket.
  registryHook =
    role:
    chalkosLib.hook {
      program = [ (lib.getExe chalkos-k8s-hooks) ];
      inherit role;
      sandbox = hardened // {
        SupplementaryGroups = [ "k8s-registry" ];
      };
    };
  # Every node of the cluster, each of which answers for the registry it serves, or that it serves
  # none.
  everyNode = on.each (cel "true");
  registry = lib.getExe chalkos-k8s-registry;
  nft = lib.getExe pkgs.nftables;
  dir = config.chalkos.outputs.k8s-registry.dir;
  firewall = config.networking.firewall.enable;
  # The packet mark bit of the cluster registry's port, which the unit's table sets; beside the
  # control plane's 0x02000000 and VXLAN's 0x01000000 of firewall.nix. kube-proxy and flannel
  # leave it alone, and every packet the node receives has it cleared, so a network plugin of
  # the cluster's own (cni.provider "none") must not use it.
  mark = "0x04000000";
  storage = "/var/lib/k8s-registry";
  # The socket that serves reads without a certificate, to the registry's group alone.
  socket = "/run/k8s-registry/registry.sock";
  # The specs of the Volume documents of the config c mounted at the storage or above it, in the
  # order of their names.
  storageMounts =
    c:
    ''${
      cel.specs c "storage.chalkos.dev/v1alpha1" "Volume"
    }.filter(s, s.mountPoint != null && (s.mountPoint == "${storage}" || "${storage}".startsWith(s.mountPoint + "/")))'';
in
{
  options.chalkos.k8s.registry.enable = mkOption {
    type = types.bool;
    default = true;
    description = "Whether the image carries the cluster registry: the kind `ClusterRegistry` and `chalkos-k8s-registry`, which the nodes its endpoints name serve and every node's containerd pulls the mirrored hosts' images from first.";
  };

  config = lib.mkIf cfg.enable {
    chalkos.tests = import ./registry-tests.nix { inherit pkgs; };

    chalkos.kinds.ClusterRegistry = group // {
      description = "The cluster registry: chalkos-k8s-registry on the nodes whose static addresses its endpoints name, every control plane among them. containerd on every node pulls the images of the mirrored hosts from it first, before their Mirror endpoints and the hosts themselves.";
      spec = {
        mirrors = chalkosLib.mkOption {
          # A host is the first component of the repository paths below which the cluster registry
          # holds its images, as the distribution spec takes it in any case (Go lower-cases it):
          # neither a port nor an IPv6 address, and no two separators in a row.
          type = types.nonEmptyListOf (types.strMatching "[A-Za-z0-9]+(([._]|__|-+)[A-Za-z0-9]+)*");
          unique = {
            across = "list";
            as = "host";
            hint = "name each host once";
          };
          example = [
            "docker.io"
            "ghcr.io"
            "registry.k8s.io"
          ];
          description = "Registry hosts whose images containerd pulls from the cluster registry first, as image references name them, without a port; docker.io is Docker Hub. The cluster registry holds an image below its host's name, in lower case: docker.io/library/nginx is <endpoint>/docker.io/library/nginx.";
        };
        endpoints = chalkosLib.mkOption {
          type = types.nonEmptyListOf address;
          unique = {
            across = "list";
            as = "ip";
            hint = "name each address once";
          };
          example = [
            "fdc8:a1b2:c3d4:ff::11"
            "fdc8:a1b2:c3d4:ff::12"
          ];
          description = "IP addresses of the nodes that serve the cluster registry, in the order nodes pull from them; a node that serves it pulls from itself first. A node serves it when one of these is one of its static addresses, the Address= values of its Network documents, and every control plane serves it. An image pushed to the cluster registry goes to each, and nothing copies images between them.";
          # node.addresses are the node's static addresses, as its node certificate names them;
          # ip() compares every spelling of an address alike.
          rules = [
            {
              description = "Every control plane serves the cluster registry: one of its static addresses is an endpoint.";
              rule = ''cel.bind(nodes, ${nodes}, !nodes.exists(n, nodes[n].spec.type == "controlplane")) || node.addresses.exists(a, self.exists(e, ip(e) == ip(a)))'';
              messageExpression = ''"the control plane " + node.name + " serves the cluster registry, but the ClusterRegistry's endpoints name none of its static addresses (" + (size(node.addresses) == 0 ? "none" : node.addresses.join(", ")) + "); add one of them to the endpoints and apply the config to every node"'';
            }
          ];
        };
        port = mkOption {
          type = types.ints.between 1024 65535;
          default = 5000;
          description = "TCP port the cluster registry serves on, over HTTPS with the node certificate: 1024 or above, as chalkos-k8s-registry runs without privileges.";
        };
        readerCAs = mkOption {
          type = types.listOf types.nonEmptyStr;
          default = [ ];
          description = "PEM certificates of other clusters' CAs whose node and client certificates may read from the cluster registry, but never write, delete or collect garbage. The cluster's revocation lists and retired names do not apply to them. A node of another cluster pulls with a Registry document for each endpoint that sets ca to this cluster's CA and clientCertificate to cluster. While the other cluster's CA rotates, list both of its CAs.";
        };
      };
    };

    # The unit's port and firewall table on the nodes that serve the cluster registry, nothing
    # elsewhere.
    chalkos.outputs.k8s-registry = {
      inputs = [
        "ClusterRegistry"
        "Network"
      ];
      render = [
        "${chalkos-k8s}/bin/chalkos-k8s"
        "render"
        "registry"
        mark
      ];
      # nft checks a table with the kernel, which takes CAP_NET_ADMIN; the check has it in a user
      # and network namespace of its own. A node that serves no registry gets no table.
      check = chalkosLib.check.each "registry.nft" [
        "${pkgs.util-linux}/bin/unshare"
        "--map-root-user"
        "--net"
        nft
        "--check"
        "--file"
        "$FILE"
      ];
    };
    # A node that starts or stops serving starts or stops the registry. A Volume mounted at or
    # above the storage starts it again too: systemd hands the new file system to the registry's
    # user, and the registry stores on it, only as the unit starts. The unit is Type=notify, so
    # the restart returns once the registry listens, and the effects after this one, such as the
    # kubelet's, find it answering.
    chalkos.effects.k8s-registry = {
      outputs = [ "k8s-registry" ];
      when = "${storageMounts "config"} != ${storageMounts "oldConfig"}";
      restart = [ "k8s-registry.service" ];
      start = true;
    };

    # Pinned IDs: an image that adds or drops the feature moves no other user's ID, nor the owner
    # of the registry's files. 333 is free in NixOS's ids.nix.
    users.users.k8s-registry = {
      isSystemUser = true;
      uid = 333;
      group = "k8s-registry";
      description = "The cluster registry";
    };
    users.groups.k8s-registry.gid = 333;

    # The registry serves the TLS of the node's certificate, which chalkd grants the unit and
    # renews by restarting it.
    chalkos.secrets.grantTo."k8s-registry.service" = [ "node" ];

    # The registry serves on the nodes with a rendered port alone, as a user of its own without
    # capabilities, and keeps its images in its state directory. Its runtime directory holds the
    # socket of reads, which its group may reach. A Volume may be mounted there: the unit starts
    # after the mount, and systemd gives the directory, and everything below it when its owner
    # differs, to the unit's user before it starts, so a fresh file system is the registry's too.
    # Nothing it stores runs as a program, even where an exec path or a Volume would allow it.
    systemd.services.k8s-registry = {
      description = "Serve the cluster registry";
      wantedBy = [ "multi-user.target" ];
      after = [
        "chalkos-config.service"
        "network.target"
      ]
      ++ lib.optional firewall "nftables.service";
      # containerd's first pulls of the control plane's images find it serving.
      before = [ "kubelet.service" ];
      unitConfig = {
        ConditionPathExists = "${dir}/registry.env";
        RequiresMountsFor = [ storage ];
      };
      serviceConfig =
        hardened
        // {
          # chalkos-k8s-registry tells systemd once its port is open.
          Type = "notify";
          User = "k8s-registry";
          Group = "k8s-registry";
          EnvironmentFile = "${dir}/registry.env";
          # The reader CAs, empty without any, as a credential: the registry's user cannot read the
          # output's directory.
          LoadCredential = [ "reader-cas.pem:${dir}/reader-cas.pem" ];
          ExecStart = "${registry} serve --port \${PORT} --socket ${socket} --storage ${storage} --reader-cas \${CREDENTIALS_DIRECTORY}/reader-cas.pem";
          StateDirectory = "k8s-registry";
          StateDirectoryMode = "0700";
          RuntimeDirectory = "k8s-registry";
          RuntimeDirectoryMode = "0750";
          Restart = "on-failure";
          RestartSec = 5;
          RestrictAddressFamilies = [
            "AF_INET"
            "AF_INET6"
            "AF_UNIX"
          ];
        }
        # The table goes with the registry, so a node that stops serving closes the port; +
        # runs the commands as root with every capability.
        // lib.optionalAttrs firewall {
          ExecStartPre = "+${nft} -f ${dir}/registry.nft";
          ExecStopPost = "-+${nft} delete table inet k8s-registry";
        };
    };

    # What the registry's table marks, TCP to its port alone; see firewall.nix for the other
    # marks.
    networking.firewall.extraInputRules = lib.mkIf firewall "meta mark & ${mark} == ${mark} accept";

    chalkos.hooks = {
      registry-catalog = registryHook "reader";
      # They change what the registry holds, which an admin does.
      registry-delete = registryHook "admin";
      registry-gc = registryHook "admin";
    };

    chalkos.orchestration.operations = {
      registry-list = chalkosLib.operation {
        help = "List the images of the cluster registry on every node that serves it";
        steps = [
          (hooks.registry-catalog.on everyNode { })
          (on.engine.render {
            name = "list";
            template = ./registry-list.tmpl;
            values.catalog = cel ''steps["registry-catalog"]'';
            output = {
              name = "images";
              type = "text";
            };
          })
        ];
      };
      registry-delete = chalkosLib.operation {
        help = "Delete an image, with every tag of its manifest, from the cluster registry on every node that serves it";
        args.image = mkOption {
          type = types.str;
          default = "";
          description = "The image, <repository>:<tag> or <repository>@<digest>, its repository below the registry's root, such as docker.io/library/busybox:1.37.0.";
        };
        steps = [
          (hooks.registry-delete.on everyNode {
            args.image = cel "args.image";
            output = {
              name = "deleted";
              type = "text";
            };
          })
        ];
      };
      registry-gc = chalkosLib.operation {
        help = "Free the space of the blobs no image of the cluster registry references, on every node that serves it";
        steps = [
          (hooks.registry-gc.on everyNode {
            output = {
              name = "freed";
              type = "text";
            };
          })
        ];
      };
    };

    chalkos.diagnostics.k8s-registry = {
      description = "Lists the repositories of the cluster registry the node serves, as its catalog does, or says why it does not answer.";
      command = [
        registry
        "catalog"
        socket
      ];
      role = "reader";
      timeout = "10s";
      groups = [ "k8s-registry" ];
    };
  };
}
