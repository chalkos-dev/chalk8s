# The flavor's part of the orchestration descriptor. A control plane, a Node of type controlplane,
# coordinates the cluster: it receives every material with its key, as secrets.nix shares them.
{ chalkosLib, ... }:
let
  inherit (chalkosLib) cel;
in
{
  chalkos.orchestration.roles.coordinator = cel ''node.config.documents.exists(d, d.kind == "Node" && d.spec.type == "controlplane")'';
}
