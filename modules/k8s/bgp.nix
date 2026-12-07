# BGP, while chalkos.k8s.bgp.enable is true: FRR, as chalkos-router's nixosModules.frr runs it, runs
# the sessions of the node's BGPSpeaker with its BGPPeers, whose config the output k8s-frr renders
# with chalkos-k8s render frr. FRR announces the addresses of the speaker's export interfaces, the
# node's own and the VIP while the node holds it on one of them, and installs the default routes its
# peers send. A node whose config holds no BGPSpeaker runs no FRR.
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
  inherit (chalkosLib) cel;
  inherit (k8sTypes) group;
  kinds = import ./bgp-kinds.nix { inherit chalkosLib group lib; };
  exe = lib.getExe chalkos-k8s;
  nft = lib.getExe pkgs.nftables;
  firewall = config.networking.firewall.enable;
  # The packet mark bit of BFD's port, which the table of the output k8s-bfd sets; see firewall.nix
  # and registry.nix for the other marks.
  mark = "0x08000000";
  bfdTable = "${config.chalkos.outputs.k8s-bfd.dir}/bfd.nft";
  # Whether the config c holds a BGPSpeaker.
  speaker = c: "size(${cel.documents c "${group.group}/${group.version}" "BGPSpeaker"}) > 0";
in
{
  options.chalkos.k8s.bgp.enable = lib.mkOption {
    type = lib.types.bool;
    default = true;
    description = "Whether the image runs BGP: the kinds `BGPSpeaker` and `BGPPeer`, and FRR, which runs BGP and BFD on the nodes whose config holds a `BGPSpeaker`.";
  };

  config = lib.mkIf config.chalkos.k8s.bgp.enable (
    lib.mkMerge [
      {
        chalkos.kinds = kinds;
        chalkos.tests = import ./bgp-tests.nix { inherit firewall; };

        chalkos.router.frr = {
          enable = true;
          rendered = "${config.chalkos.outputs.k8s-frr.dir}/frr.conf";
          # The config of a node without a rendered one, as in maintenance mode: FRR runs no BGP.
          fallback = pkgs.runCommand "frr-fallback.conf" { } ''
            mkdir out
            echo '{"node": {"name": ""}, "documents": {}}' | OUT=$PWD/out ${exe} render frr
            cp out/frr.conf $out
          '';
          # The output k8s-frr holds it with a BGPSpeaker alone.
          marker = "${config.chalkos.outputs.k8s-frr.dir}/speaker";
        };

        # The speaker and its peers, and the Node, whose IPv4 address is the router ID of a speaker
        # that gives none.
        chalkos.outputs.k8s-frr = {
          inputs = lib.attrNames kinds ++ [ "Node" ];
          render = [
            exe
            "render"
            "frr"
          ];
          inherit (config.chalkos.router.frr) check;
        };
        # A reload of a failed frr.service restarts it, which fills the config in as a reload does.
        chalkos.effects.k8s-frr = {
          outputs = [ "k8s-frr" ] ++ lib.optional firewall "k8s-bfd";
          reload = [ "frr.service" ];
          after = [
            "networkd"
            "links"
          ];
        };
        # A delivery that adds the first BGPSpeaker starts FRR, and one that removes the last stops
        # it: the restart finds the marker, or not.
        chalkos.effects.k8s-bgp-speaker = {
          when = "(${speaker "config"}) != (${speaker "oldConfig"})";
          restart = [ "frr.service" ];
          start = true;
          after = [
            "networkd"
            "links"
          ];
        };
        # chalkd loads the values the peers' password fields name as frr.service's credentials.
        systemd.services.frr.chalkos.kinds = [ "BGPPeer" ];
      }
      (lib.mkIf firewall {
        # BFD's control packets arrive on UDP port 3784, from a source port of the neighbour's
        # choosing, so no connection the firewall tracks covers them. The NixOS firewall drops
        # what its own input chain does not accept, so the table of the output k8s-bfd marks them
        # from the BGPPeers with bfd alone, and the firewall accepts what carries the mark.
        chalkos.outputs.k8s-bfd = {
          inputs = [
            "BGPPeer"
            "BGPSpeaker"
          ];
          render = [
            exe
            "render"
            "bfd"
            mark
          ];
          # nft checks a table with the kernel, which takes CAP_NET_ADMIN; the check has it in a
          # user and network namespace of its own. A node without a BGPSpeaker gets no table.
          check = chalkosLib.check.each "bfd.nft" [
            "${pkgs.util-linux}/bin/unshare"
            "--map-root-user"
            "--net"
            nft
            "--check"
            "--file"
            "$FILE"
          ];
        };
        # frr.service loads the table before FRR starts and on each reload, before FRR takes new
        # peers, and deletes it when it stops; + runs the commands as root with every capability.
        systemd.services.frr = {
          after = [ "nftables.service" ];
          serviceConfig = {
            ExecStartPre = "+${nft} -f ${bfdTable}";
            ExecReload = lib.mkBefore [ "+${nft} -f ${bfdTable}" ];
            ExecStopPost = "-+${nft} delete table inet k8s-bfd";
          };
        };
        networking.firewall.extraInputRules = "udp dport 3784 meta mark & ${mark} == ${mark} accept";
      })
    ]
  );
}
