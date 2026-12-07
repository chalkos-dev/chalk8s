# update-pins: after a change of a version in modules/k8s/releases.nix, sets the hash of each
# release's source there, which kubelet.nix builds the kubelet from. A second run changes nothing.
# It needs network access to GitHub.

releases=modules/k8s/releases.nix
if [[ ! -f $releases ]]; then
  echo "error: update-pins runs in the root of the chalkos-k8s repository" >&2
  exit 1
fi
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The source of each release, as fetchFromGitHub fetches it. A source whose hash is right and in
# the store needs no download.
nix eval --json --file "$releases" >"$work/releases.json"
for minor in $(jq -r 'keys[]' "$work/releases.json"); do
  version=$(jq -r --arg minor "$minor" '.[$minor].version' "$work/releases.json")
  hash=$(jq -r --arg minor "$minor" '.[$minor].hash' "$work/releases.json")
  url=https://github.com/kubernetes/kubernetes/archive/refs/tags/v$version.tar.gz
  if ! nix store prefetch-file --json --unpack --expected-hash "$hash" "$url" >"$work/source.json" 2>/dev/null; then
    nix store prefetch-file --json --unpack "$url" >"$work/source.json"
  fi
  fetched=$(jq -r .hash "$work/source.json")
  if [[ $fetched != "$hash" ]]; then
    # A hash is sha256- and base64: of its characters only /, which the | delimiter leaves
    # literal, is special to sed's basic regular expressions.
    sed -i "s|$hash|$fetched|" "$releases"
    echo "Kubernetes $version: source $fetched"
  fi
done
