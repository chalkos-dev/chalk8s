# BIRD BGP extension

This example accompanies [Write a BGP extension](https://k8s.chalkos.dev/extend/bgp-extension/).
It builds a chalkos-k8s node image, `node-bird-metal`, that leaves out chalkos-k8s's FRR
(`chalkos.k8s.bgp.enable = false`) and adds BIRD with chalkos's extension API: the
`Speaker` and `Peer` config kinds, an output that renders and checks `bird.conf`, an
effect that reloads BIRD on config changes, the sessions' password as a credential, a
diagnostic that shows the session state, and the image's tests.

From this directory, run the tests and build the example image.

```sh
nix flake check
nix build .#node-bird-metal
```

The guide shows how to build the extension from an empty module and try it on a node
of the home lab.
