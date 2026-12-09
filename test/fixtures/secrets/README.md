# Test secrets

These keys and certificates are for chalkos-k8s's end-to-end tests alone. They are public: anyone
can read them here and in any Nix store that holds the e2e image. Never trust them, or anything they
sign, outside the test VMs.

- `lab.json`: a version 5 secrets file, as `chalkctl gen secrets --cluster lab --plaintext` writes
  it for the cluster files of `test/fixtures/lab`. It holds the cluster `lab`, of the flavor
  `k8s`: its cluster CA, its node issuer and its recovery secret. The tests copy it and generate
  the k8s flavor's materials into the copy with `chalkctl secrets sync`.
- `bootstrap-ca.pem`: the cluster CA's certificate, which the e2e images and the templates' check
  carry as their Bootstrap CA.

`generate.sh` writes both anew; run it with openssl and jq on the PATH to rotate them.
