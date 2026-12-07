# The cluster the node belongs to, as the units of the flavor read it: the output chalk8s-cluster
# renders cluster.json, the cluster its Node, Cluster and Flannel documents give on the image, and
# node.json, the node's Kubernetes settings from its Node, Host, Network and Volume documents.
# A document that gives no cluster, or settings the kubelet would not start with, fails the render,
# so the node refuses the delivery. The files are below /run/chalkos/outputs/chalk8s-cluster,
# where chalk8s's units find them.
{
  chalk8s,
  chalkosLib,
  config,
  ...
}:
let
  facts = config.environment.etc."chalkos/flavor-facts.json".source;
in
{
  chalkos.outputs.chalk8s-cluster = {
    inputs = [
      "Node"
      "Cluster"
      "Flannel"
      "Endpoint"
      "Host"
      "Network"
      "Volume"
    ];
    render = [
      "${chalk8s}/bin/chalk8s"
      "render"
      "cluster"
      "${facts}"
    ];
    check = chalkosLib.check.run [
      "${chalk8s}/bin/chalk8s"
      "check"
      "cluster"
      "$OUT"
    ];
  };
}
