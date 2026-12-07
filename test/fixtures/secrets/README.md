# Test secrets

These keys and certificates are for chalkos-k8s's end-to-end tests alone. They are public: anyone
can read them here and in any Nix store that holds the e2e image. Never trust them, or anything they
sign, outside the test VMs.

- `secrets.json`: a version 4 secrets file, as `chalkctl gen secrets --plaintext` and
  `chalkctl secrets sync` write it for the fleet documents of `test/fixtures/lab`. It holds the
  OS CA, the recovery secret and the node CA of the cluster `lab`. The tests copy it and
  generate the k8s flavor's materials into the copy with `chalkctl secrets sync`.
- `secrets.pub.json`: its public half, which the e2e image carries as its OS CA.

`generate.sh` writes both anew; run it with openssl and jq on the PATH to rotate them.
