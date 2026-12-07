# The Kubernetes releases an image's kubelet comes from, by minor: Kubernetes's support window of
# the three newest minors, each pinned to a patch release and the hash of its source, from which
# kubelet.nix builds the kubelet. chalkos-k8s builds an image of each minor. nixpkgs's own release
# has no part in it, so a change of nixpkgs leaves the kubelet as it is. After a change of a
# version, `nix run .#update-pins` sets the hashes, and `nix build .#kubelet-releases` builds every
# kubelet. The newest minor comes first: Renovate's configuration takes the first for the newest.
{
  "1.37" = {
    version = "1.37.3";
    hash = "sha256-XVsl1qAY7OGQUwvTVE5R8GkcucdAKANoJ293khEB/ow=";
  };
  "1.36" = {
    version = "1.36.7";
    hash = "sha256-eWoxr39jbYdfmXwWIHJ3NpUtJlZZkjECYnv8yc1NtHo=";
  };
  "1.35" = {
    version = "1.35.11";
    hash = "sha256-1/6ubbN06UoIfeGojiH9P21miFtYqpOAolRCFW9lNLs=";
  };
}
