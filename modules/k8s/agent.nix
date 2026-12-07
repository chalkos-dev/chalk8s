# The node's agent: chalk8s-agent runs the control plane's loop on a bootstrapped control plane,
# which applies chalkos's add-ons and the Addon documents and approves the kubelets' serving
# certificates, renews the control plane's certificates, and joins a control plane that is no
# etcd member yet to the cluster. chalk8s-vip runs the VIP election beside it, with the capability
# to add the VIPs. Both read the cluster from the output chalk8s-cluster and the materials chalkd
# grants them; chalkd restarts them when the materials change.
#
# Node certificates: chalkd renews a control plane's itself, from the node CA the control planes
# hold (secrets.nix), and a worker's through the chalkd of a control plane at the cluster's API
# Endpoint, which renewVia names.
{
  chalk8s,
  chalkosLib,
  pkgs,
  ...
}:
let
  run = "/run/chalk8s";
  pki = "${run}/pki";
  materials = [
    "ca"
    "frontProxyCA"
    "etcdCA"
    "kubeletServingCA"
    "serviceAccountKey"
    "encryptionKey"
    "kubeletClient"
  ];
  # A loop of its own per unit, in the sandbox of the preparation, which writes the same files.
  service = description: args: {
    inherit description;
    wantedBy = [ "multi-user.target" ];
    after = [
      "chalkos-config.service"
      "chalk8s-prepare.service"
      "network-online.target"
    ];
    wants = [ "network-online.target" ];
    serviceConfig = chalkosLib.sandbox.noExec // {
      Type = "notify";
      ExecStart = "${pkgs.lib.getExe chalk8s} ${args}";
      Restart = "on-failure";
      RestartSec = 5;
    };
  };
in
{
  systemd.services.chalk8s-agent =
    pkgs.lib.recursiveUpdate (service "chalk8s agent: control plane, add-ons and join" "agent")
      {
        # The Addon documents, which the image withholds, reach the agent alone, as its
        # credentials.
        chalkos.kinds = [ "Addon" ];
        serviceConfig.ExecReload = "${pkgs.coreutils}/bin/kill -HUP $MAINPID";
      };
  systemd.services.chalk8s-vip = service "chalk8s vip: the control plane's VIP election" "vip";

  chalkos.secrets.grantTo = {
    "chalk8s-agent.service" = materials;
    "chalk8s-vip.service" = materials;
  };

  # A new cluster restarts both, which read it when they start; new Addon documents apply the
  # control plane's objects again.
  chalkos.effects.k8s-agent = {
    outputs = [ "chalk8s-cluster" ];
    after = [ "k8s-node" ];
    restart = [
      "chalk8s-agent.service"
      "chalk8s-vip.service"
    ];
  };
  chalkos.effects.k8s-addons = {
    kinds = [ "Addon" ];
    reload = [ "chalk8s-agent.service" ];
  };

  chalkos.upgrade.healthUnits = [ "chalk8s-agent.service" ];

  # Workers renew their node certificates at the chalkd of a control plane at the API Endpoint.
  chalkos.nodeCertificate.renewVia = {
    endpoint = chalkosLib.cel ''config["k8s.chalkos.dev/v1alpha1"].Cluster.map(n, config["k8s.chalkos.dev/v1alpha1"].Cluster[n].spec.endpoint.endpointRef.name)[0]'';
    port = "chalkd";
  };

  # The control plane's certificates the agent renews, which the preparation writes first.
  chalkos.certificates = {
    apiserver = {
      file = "${pki}/apiserver.crt";
      optional = true;
    };
    apiserver-kubelet-client = {
      file = "${pki}/apiserver-kubelet-client.crt";
      optional = true;
    };
    apiserver-etcd-client = {
      file = "${pki}/apiserver-etcd-client.crt";
      optional = true;
    };
    front-proxy-client = {
      file = "${pki}/front-proxy-client.crt";
      optional = true;
    };
    etcd-server = {
      file = "${pki}/etcd/server.crt";
      optional = true;
    };
    etcd-peer = {
      file = "${pki}/etcd/peer.crt";
      optional = true;
    };
  };
}
