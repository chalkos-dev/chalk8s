# The evaluation of the templates and examples: each flake's outputs with this flake as its
# chalkos-k8s, and the test secrets' OS CA in place of the secrets.pub.json its user generates. The
# check holds the derivations of every image the flakes build, so a template that no longer
# evaluates against this flake fails nix flake check; building the images stays the images' own
# checks.
{
  lib,
  pkgs,
  self,
  chalkos,
  flakes,
}:
let
  osCA = ../../test/fixtures/secrets/secrets.pub.json;
  # This flake, whose chalkos builds the images with the test secrets' OS CA.
  chalkos-k8s = self // {
    inputs = self.inputs // {
      chalkos = chalkos // {
        lib = chalkos.lib // {
          mkImages = args: chalkos.lib.mkImages (args // { inherit osCA; });
        };
      };
    };
  };
  outputsOf =
    dir:
    (import (dir + "/flake.nix")).outputs {
      self = {
        outPath = dir;
      };
      inherit chalkos-k8s;
    };
  images = lib.concatMap (
    dir:
    lib.mapAttrsToList (_: system: system.config.system.build.toplevel.drvPath)
      (outputsOf dir).nixosConfigurations
  ) flakes;
in
pkgs.writeText "chalkos-k8s-templates" (lib.concatLines images)
