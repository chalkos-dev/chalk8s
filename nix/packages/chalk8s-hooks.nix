# chalk8s-hooks, the k8s flavor's hook program, which chalkd runs in a transient unit per call:
# chalk8s's Go module built for cmd/chalk8s-hooks alone.
{ callPackage }:
(callPackage ./chalk8s.nix { }).overrideAttrs (old: {
  pname = "chalk8s-hooks";
  subPackages = [ "cmd/chalk8s-hooks" ];
  meta = old.meta // {
    mainProgram = "chalk8s-hooks";
  };
})
