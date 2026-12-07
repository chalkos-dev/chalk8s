# The flavor's operations, chalkctl k8s <operation> (or chalkctl kubernetes <operation>), which
# chalkctl reads from the images' descriptor:
#   - etcd-members lists the members of the cluster's etcd, as the first control plane by name
#     that answers sees them;
#   - etcd-leave takes the control plane --node out of etcd, as before it is removed for good;
#   - etcd-remove-member removes the member --member, by name or ID, through another control
#     plane, as for a control plane that is gone.
{
  chalkosLib,
  config,
  lib,
  ...
}:
let
  inherit (chalkosLib) cel on;
  inherit (config.chalkos) hooks;
  str =
    description:
    lib.mkOption {
      type = lib.types.str;
      default = "";
      inherit description;
    };
  bool =
    description:
    lib.mkOption {
      type = lib.types.bool;
      default = false;
      inherit description;
    };
  leader = str "The member to hand etcd's leadership to when the one removed leads; empty lets etcd choose.";
in
{
  chalkos.orchestration = {
    commands.names = [
      "k8s"
      "kubernetes"
    ];
    operations = {
      etcd-members = chalkosLib.operation {
        help = "List the members of the cluster's etcd";
        steps = [
          (hooks.etcd-members.on (on.anyOf (cel "role.coordinator")) {
            output = {
              name = "members";
              type = "table";
            };
          })
        ];
      };
      etcd-leave = chalkosLib.operation {
        help = "Take a control plane out of the cluster's etcd";
        args = {
          node = str "The control plane that leaves.";
          throughOthers = bool "Remove its member through the other members although it does not answer itself, as when the node lost its pinned address.";
          inherit leader;
        };
        steps = [
          (hooks.etcd-leave.on (on.anyOf (cel "role.coordinator && node.name == args.node")) {
            args = {
              throughOthers = cel "args.throughOthers";
              leader = cel "args.leader";
            };
            output = {
              name = "left";
              type = "text";
            };
          })
        ];
      };
      etcd-remove-member = chalkosLib.operation {
        help = "Remove a member from the cluster's etcd through another control plane";
        args = {
          member = str "The member to remove, by name or ID.";
          ignoreQuorum = bool "Remove it although the voters left would not keep a healthy quorum.";
          inherit leader;
        };
        steps = [
          (hooks.etcd-remove-member.on (on.anyOf (cel "role.coordinator && node.name != args.member")) {
            args = {
              member = cel "args.member";
              ignoreQuorum = cel "args.ignoreQuorum";
              leader = cel "args.leader";
            };
            output = {
              name = "removed";
              type = "text";
            };
          })
        ];
      };
    };
  };
}
