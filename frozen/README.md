# chalk8s

This repository holds the code of chalkos's Kubernetes flavor as it was in
[github.com/trevex/chalkos](https://github.com/trevex/chalkos) at commit
`c6cc34db269f326537716b59de0513544d133b51`. It was split out with its git history and is kept as
a reference.

The Kubernetes flavor is being rebuilt in this repository as an out-of-tree flavor, against the
flavor contract that chalkos defines.

The code here does not build on its own. It imports packages of `github.com/trevex/chalkos`, and
the files that the flavor shared with the rest of chalkos are not part of this repository.

## Branches

- `main`: the flavor's files and their history, up to the commit above.
- `reference/pr22-descriptor` and `reference/pr22b-switch`: the unmerged work of chalkos pull
  request 22, from the chalkos branches `flavor/22-kubernetes-descriptor` and
  `flavor/22b-kubernetes-switch`, filtered to the same paths. It moves the Kubernetes rollout
  into an orchestration descriptor and hooks.
