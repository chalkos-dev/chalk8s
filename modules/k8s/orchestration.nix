# The flavor's part of the orchestration descriptor. A control plane, a Node of type controlplane,
# coordinates the cluster: it receives every material with its key, as secrets.nix shares them.
#
# Bring-up: chalkctl config apply of a cluster the secrets file does not record as initialized
# gives the first control plane by name its materials and runs bootstrap there, which initialises
# etcd and starts the control plane; the etcd cluster's ID it answers is recorded as the cluster's.
# The other nodes then get their materials, the control planes one at a time, each once the one
# before became an etcd voter, as etcd adds one learner at a time, and the workers five at a time,
# each joined once its Node is Ready. The join names no endpoints for chalkctl to check first: a
# joining node's agent waits for the API server itself, and chalkctl need not reach the API's
# address, which a lab's host or an operator behind NAT does not.
{ chalkosLib, config, ... }:
let
  inherit (chalkosLib) cel on;
  inherit (config.chalkos) hooks;
in
{
  chalkos.orchestration = {
    facts = hooks.facts;
    status.hook = hooks.status;
    roles.coordinator = cel ''node.config.documents.exists(d, d.kind == "Node" && d.spec.type == "controlplane")'';
    health.node = [ hooks.node-health ];
    bootstrap = {
      select = cel "role.coordinator";
      actions = [ (hooks.bootstrap.on on.target { }) ];
      clusterId = cel "steps.bootstrap.facts.clusterId";
      clusterIdOf = cel "node.status.k8s.etcd.clusterId";
    };
    join = {
      order = [
        {
          select = cel "role.coordinator";
          maxParallel = 1;
        }
        {
          select = cel "!role.coordinator";
          maxParallel = 5;
        }
      ];
      joined = cel ''role.coordinator ? node.status.k8s.etcd.voter : node.status.k8s.nodeReady == "True"'';
      countsForQuorum = cel "node.status.k8s.etcd.voter";
    };
  };
  # The scenarios under sim run through the descriptor and hook table in virtual time.
  chalkos.tests.bring-up = chalkosLib.simulation { scenarios = ./sim; };
}
