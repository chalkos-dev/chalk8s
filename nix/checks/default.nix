# The repository's checks beside the image's tests: the format of the Go and Nix code, and that
# go.mod and flake.lock pin the same chalkos and chalknos once go.mod requires them. The frozen
# reference tree is left out of all of them.
{ pkgs, outPath }:
{
  lint =
    pkgs.runCommand "chalk8s-lint"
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
        # go.mod requires the chalkos and the chalknos that flake.lock pins: the commit of a
        # pseudo-version, or the tag the flake's input names.
        for input in chalkos chalknos; do
          want=$(grep -oP "github.com/chalkos-dev/$input \Kv\S+" go.mod || true)
          [ -n "$want" ] || continue
          rev=$(jq -r ".nodes.$input.locked.rev" flake.lock)
          ref=$(jq -r ".nodes.$input.original.ref // .nodes.$input.original.rev" flake.lock)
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
