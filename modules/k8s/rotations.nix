# The rotations of the flavor's materials, chalkctl rotate lab/<target>, in the phases accept,
# switch, refresh and finish, which deliver every holder its materials:
#   - cas, the group of the cluster's four CAs: the control planes take each phase one at a time,
#     each counting once its components run on the new files; in its turn each renews its
#     kubelet's serving certificate and restarts the add-ons, whose pods read the CAs at start.
#     It pauses after the accept and the refresh, with a note on kubeconfigs.
#   - serviceAccountKey: the control planes in turn; once every one applied the refresh, the
#     add-ons restart, so their pods get tokens of the new key. It pauses after the refresh,
#     naming the Secrets of tokens of the old key, and finishes no earlier than the cluster's
#     longest token lifetime after the switch, unless --now.
#   - encryptionKey: the control planes in turn; once every one applied the refresh, the
#     encrypted objects are rewritten with the new key. It pauses after the refresh, and finishes
#     only once etcd holds no object of the old key.
{ chalkosLib, config, ... }:
let
  inherit (chalkosLib) cel on;
  inherit (config.chalkos) hooks;
  anyControlPlane = on.anyOf (cel "role.coordinator");
  inTurn = {
    each = cel "role.coordinator";
    gate = hooks.components-current.on on.target { };
  };
in
{
  chalkos.orchestration.rotations = {
    cas = inTurn // {
      hooks = [
        hooks.renew-kubelet-serving
        hooks.restart-addons
      ];
      pauseAfter = [
        "accept"
        "refresh"
      ];
      notes = hooks.rotation-notes.on anyControlPlane { args.target = "cas"; };
    };
    serviceAccountKey = inTurn // {
      refresh = hooks.restart-addons.on anyControlPlane { };
      # The longest token lifetime the API server issues, the Cluster document's, 3600 seconds
      # unless it names another.
      finishAfter = cel ''
        cel.bind(c, cluster.nodes.filter(n, n.role.coordinator)[0].config.documents.filter(d, d.kind == "Cluster")[0].spec,
          duration(string(has(c.serviceAccount) && has(c.serviceAccount.maxTokenExpirationSeconds)
            ? c.serviceAccount.maxTokenExpirationSeconds : 3600) + "s"))'';
      pauseAfter = [ "refresh" ];
      notes = hooks.rotation-notes.on anyControlPlane { args.target = "serviceAccountKey"; };
    };
    encryptionKey = inTurn // {
      refresh = hooks.reencrypt-secrets.on anyControlPlane { };
      finishGate = hooks.encrypted-current.on anyControlPlane { };
      pauseAfter = [ "refresh" ];
    };
  };
}
