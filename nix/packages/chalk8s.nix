# chalk8s's programs, built with the Go toolchain of the pinned chalkos, which names the Go
# release of chalkos's go.mod: `chalk8s`, which renders the outputs and runs the commands of the
# flavor's units. Its Go tests run in the check go-test, which builds the same source.
{
  lib,
  buildGoModule,
  chalkos,
}:
(buildGoModule.override { inherit (chalkos) go; }) {
  pname = "chalk8s";
  version = import ../../version.nix;
  src = lib.fileset.toSource {
    root = ../..;
    fileset = lib.fileset.unions [
      ../../go.mod
      ../../go.sum
      ../../cmd
      ../../pkg
      # The documents and schemas the Go tests read, and the VM checks' programs.
      ../../test/fixtures
      ../../test/nodecheck
    ];
  };
  vendorHash = "sha256-981uJ3uKqyl7h5fxiMxfUENpipJEpcBFQAuWiMnKJV0=";
  subPackages = [ "cmd/chalk8s" ];
  doCheck = false;
  env.CGO_ENABLED = 0;
  ldflags = [ "-s" ];
  meta.mainProgram = "chalk8s";
}
