# The documentation site, built with Zensical from zensical.toml and docs/. The build is strict, so
# a broken link or a page the navigation leaves out fails it; nav.py fails first when the
# navigation names a page docs/ lacks. The flake's source holds tracked files alone.
{ pkgs }:
let
  inherit (pkgs) lib;
  src = lib.fileset.toSource {
    root = ../../.;
    fileset = lib.fileset.unions [
      ../../zensical.toml
      ../../docs
    ];
  };
in
pkgs.runCommand "chalkos-k8s-docs"
  {
    nativeBuildInputs = [
      pkgs.zensical
      pkgs.python3
    ];
  }
  ''
    export HOME=$TMPDIR
    cp -r ${src} work
    chmod -R u+w work
    cd work
    python3 ${./nav.py} zensical.toml
    zensical build --strict --clean
    cp -r site $out
  ''
