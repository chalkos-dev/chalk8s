# chalkos-k8s-registry, the cluster registry: distribution's registry handlers with the
# filesystem storage driver alone, behind the node's TLS and the roles of client certificates.
# chalkos-k8s's Go module built for cmd/chalkos-k8s-registry alone, so distribution's dependencies
# stay out of chalkos-k8s.
{ callPackage }:
(callPackage ./chalkos-k8s.nix { }).overrideAttrs (old: {
  pname = "chalkos-k8s-registry";
  subPackages = [ "cmd/chalkos-k8s-registry" ];
  meta = old.meta // {
    mainProgram = "chalkos-k8s-registry";
  };
})
