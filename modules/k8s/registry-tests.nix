# The tests of the cluster registry: the refusals of a ClusterRegistry's fields, of a reader CA
# that is no PEM certificate and of a control plane that serves no endpoint, the files the output
# renders on a node that serves an endpoint spelled otherwise, with reader CAs or without, and
# nothing on one that serves none, and the effects of a new port, of new reader CAs, of a moved
# address and of a Volume at the registry's storage. Each config adds the documents of its
# case to the cluster of tests/registry/cluster.yaml.
{ pkgs }:
let
  inherit (pkgs) lib;
  # The config of the case file, with the cluster's documents.
  config =
    file:
    builtins.toFile "k8s-registry-${baseNameOf file}" (
      builtins.readFile ./tests/registry/cluster.yaml + "---\n" + builtins.readFile file
    );
  # The config of file with the node's IPv6 address moved.
  moved =
    file:
    builtins.toFile "moved-${baseNameOf file}" (
      builtins.replaceStrings [ "fd00::13/64" ] [ "fd00::14/64" ] (builtins.readFile (config file))
    );
  # The config of file with a Volume mounted at mountPoint added.
  withVolume =
    name: file: mountPoint:
    builtins.toFile "${name}-${baseNameOf file}" (
      builtins.readFile (config file)
      + ''
        ---
        apiVersion: storage.chalkos.dev/v1alpha1
        kind: Volume
        metadata: {name: ${name}}
        spec: {size: 10G, mountPoint: ${mountPoint}}
      ''
    );
  # The schema's pattern of a mirrored host.
  host = "^(?:[A-Za-z0-9]+(([._]|__|-+)[A-Za-z0-9]+)*)$";
  tests = {
    # A Volume mounted at the registry's storage starts the registry again, so that it stores on
    # the volume; one mounted elsewhere does not.
    volume = {
      before = config ./tests/registry/spelled.yaml;
      config = withVolume "registry" ./tests/registry/spelled.yaml "/var/lib/k8s-registry";
      effects = [ "k8s-registry" ];
    };
    volume-elsewhere = {
      before = config ./tests/registry/spelled.yaml;
      config = withVolume "scratch" ./tests/registry/spelled.yaml "/var/lib/scratch";
      effects = [ ];
    };
    # A moved address rewrites containerd's hosts.toml when a ClusterRegistry orders the node's
    # endpoints, and not without one; the node's network and its cluster output change either way.
    moved = {
      before = config ./tests/registry/worker.yaml;
      config = moved ./tests/registry/worker.yaml;
      effects = [
        "k8s-agent"
        "k8s-node"
        "networkd"
        "registry-mirrors"
      ];
    };
    moved-unregistered = {
      before = config ./tests/registry/unregistered.yaml;
      config = moved ./tests/registry/unregistered.yaml;
      effects = [
        "k8s-agent"
        "k8s-node"
        "networkd"
      ];
    };
    # A worker of no endpoint is accepted and runs no registry.
    worker = {
      config = config ./tests/registry/worker.yaml;
      outputs.k8s-registry = pkgs.emptyDirectory;
    };
    # A control plane serves an endpoint spelled otherwise than its address: the output renders
    # the registry's port and firewall table.
    spelled = {
      config = config ./tests/registry/spelled.yaml;
      outputs.k8s-registry = ./tests/registry/spelled/k8s-registry;
    };
    # Reader CAs render reader-cas.pem and start the registry again, which reads them once; the
    # registry mirrors follow any change of the ClusterRegistry and write the same hosts.toml.
    reader-cas = {
      before = config ./tests/registry/spelled.yaml;
      config = config ./tests/registry/reader-cas.yaml;
      outputs.k8s-registry = ./tests/registry/reader-cas/k8s-registry;
      effects = [
        "k8s-registry"
        "registry-mirrors"
      ];
    };
    # A new port starts the registry again and rewrites containerd's hosts.toml.
    port = {
      before = config ./tests/registry/spelled.yaml;
      config = config ./tests/registry/port.yaml;
      effects = [
        "k8s-registry"
        "registry-mirrors"
      ];
    };
    # Hosts with two separators in a row and a port below 1024 are refused.
    bad-fields = {
      config = config ./tests/registry/bad-fields.yaml;
      refusals = [
        {
          message =
            "ClusterRegistry \"cluster\": - at '/spec/mirrors/1': 'a..b' does not match pattern '${host}'\n"
            + "- at '/spec/mirrors/2': 'foo-.bar' does not match pattern '${host}'\n"
            + "- at '/spec/port': minimum: got 443, want 1,024";
        }
      ];
    };
    # A reader CA that is no PEM certificate is refused.
    bad-reader-cas = {
      config = config ./tests/registry/bad-reader-cas.yaml;
      refusals = [
        {
          kind = "ClusterRegistry";
          name = "cluster";
          path = "spec";
          message = "readerCAs[0]: the bundle holds data that is not PEM";
        }
      ];
    };
    # A control plane of no endpoint is refused. node.addresses come from the test's Network.
    elsewhere = {
      config = config ./tests/registry/elsewhere.yaml;
      refusals = [
        {
          kind = "ClusterRegistry";
          name = "cluster";
          path = "spec.endpoints";
          message = "the control plane r1 serves the cluster registry, but the ClusterRegistry's endpoints name none of its static addresses (192.0.2.13, fd00::13); add one of them to the endpoints and apply the config to every node";
        }
      ];
    };
  };
in
lib.mapAttrs' (name: t: lib.nameValuePair "k8s-registry-${name}" (t // { node = "r1"; })) tests
