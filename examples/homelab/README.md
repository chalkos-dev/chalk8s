# A chalkos-k8s home lab

This example builds a chalkos-router router and up to three Kubernetes control planes behind it, on
an IPv6 fabric. Each node announces its address and the API's VIP over BGP on both of its ports, so
it stays reachable when one cable fails. The router gives the fabric its addresses, DNS64, NAT64,
time and a WireGuard tunnel for the workstation. The lab runs as libvirt VMs, which `vm.sh`
creates, or on amd64 machines with two Ethernet ports each.

The guide [Build a home lab](https://k8s.chalkos.dev/guides/home-lab/) walks through it, and
[Run the home lab without internet access](https://k8s.chalkos.dev/guides/home-lab-air-gap/)
switches it to the variant that `cluster/air-gapped.yaml` holds. In short:

```sh
cp -r chalkos-k8s/examples/homelab homelab && cd homelab
nix develop
./vm.sh help
```

The secrets in `router/secrets.yaml` and `bgp/secrets.yaml` are public example values. Replace them
before you use the files, as the guide describes.

[Write a BGP extension](https://k8s.chalkos.dev/extend/bgp-extension/) builds on this lab with the
[BGP extension example](../bgp-extension/).
