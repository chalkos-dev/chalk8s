# The flavor's hooks, which chalk8s-hooks serves. check-delivery is the node's delivery check: it
# refuses materials of another kind of node than the Node document gives, and a worker's kubelet
# certificate for another node, and keeps a delivery waiting while the agent adds the node's etcd
# member, which it asks on the agent's socket. The hooks run as root without capabilities, which
# reaches the socket, readable by root alone, and hardened's sandbox allows Unix sockets.
{
  chalkosLib,
  config,
  lib,
  pkgs,
  ...
}:
let
  chalk8s-hooks = pkgs.callPackage ../../nix/packages/chalk8s-hooks.nix { };
in
{
  chalkos.hooks.check-delivery = chalkosLib.hook {
    program = [ (lib.getExe chalk8s-hooks) ];
  };
  chalkos.nodeHooks.deliveryCheck = config.chalkos.hooks.check-delivery;
}
