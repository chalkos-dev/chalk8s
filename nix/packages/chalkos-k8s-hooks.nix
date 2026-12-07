# chalkos-k8s-hooks, the k8s flavor's hook program, which chalkd runs in a transient unit per call:
# chalkos-k8s's Go module built for cmd/chalkos-k8s-hooks alone.
{ callPackage }:
(callPackage ./chalkos-k8s.nix { }).overrideAttrs (old: {
  pname = "chalkos-k8s-hooks";
  subPackages = [ "cmd/chalkos-k8s-hooks" ];
  meta = old.meta // {
    mainProgram = "chalkos-k8s-hooks";
  };
})
