# The repository's checks beside the image's tests: the Go tests and vet, the schemas the Go tests
# read against the image's, the format of the Go and Nix code, and that go.mod and flake.lock pin
# the same chalkos and chalkos-router once go.mod requires them. The frozen reference tree is left
# out of all of them.
{
  pkgs,
  chalkos-k8s,
  outPath,
  # The schemas of the newest release's KVM image.
  schemas,
}:
{
  go-test = chalkos-k8s.overrideAttrs (old: {
    pname = "chalkos-k8s-go-test";
    # The node address picker's tests add links and addresses with ip in a network namespace.
    nativeBuildInputs = old.nativeBuildInputs ++ [ pkgs.iproute2 ];
    buildPhase = ''
      runHook preBuild
      go vet ./...
      go test ./...
      runHook postBuild
    '';
    installPhase = "touch $out";
    doCheck = false;
  });

  # The Go tests read the image's schemas from test/fixtures/schemas; copy them there again with
  # nix build .#nixosConfigurations.k8s-<minor>-kvm.config.system.build.chalkosSchemas.
  schemas-fixture =
    pkgs.runCommand "chalkos-k8s-schemas-fixture" { nativeBuildInputs = [ pkgs.diffutils ]; }
      ''
        diff -ru ${schemas} ${outPath}/test/fixtures/schemas || {
          echo "error: test/fixtures/schemas differs from the image's schemas; copy them again" >&2
          exit 1
        }
        touch $out
      '';

  lint =
    pkgs.runCommand "chalkos-k8s-lint"
      {
        nativeBuildInputs = [
          pkgs.chalkos.go
          pkgs.nixfmt
          pkgs.deadnix
          pkgs.jq
        ];
      }
      ''
        cd ${outPath}
        go=$(find . -path ./frozen -prune -o -name '*.go' -print)
        if [ -n "$go" ]; then
          unformatted=$(gofmt -l $go)
          if [ -n "$unformatted" ]; then
            echo "error: gofmt would change these files:" >&2
            echo "$unformatted" >&2
            exit 1
          fi
        fi
        # go.mod requires the chalkos and the chalkos-router that flake.lock pins: the commit of a
        # pseudo-version, or the tag the flake's input names.
        for input in chalkos chalkos-router; do
          want=$(grep -oP "github.com/chalkos-dev/$input \Kv\S+" go.mod || true)
          [ -n "$want" ] || continue
          rev=$(jq -r --arg i "$input" '.nodes[$i].locked.rev' flake.lock)
          ref=$(jq -r --arg i "$input" '.nodes[$i].original.ref // .nodes[$i].original.rev' flake.lock)
          case $want in
            *-*-*) [ "''${rev:0:12}" = "''${want##*-}" ] ;;
            *) [ "$ref" = "$want" ] ;;
          esac || {
            echo "error: go.mod requires $input $want, but flake.lock pins $rev ($ref); move both together" >&2
            exit 1
          }
        done
        nix=$(find . -path ./frozen -prune -o -name '*.nix' -print)
        nixfmt --check $nix
        deadnix --fail $nix
        touch $out
      '';
}
