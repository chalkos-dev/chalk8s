# The end-to-end checks, which boot the k8s image in chalklab VMs with chalkos.lib.e2eCheck: a
# check per test, built from test/e2e with chalkos-k8s's source and vendored modules. They need KVM,
# so they are no flake checks: CI builds them as the labels of a pull request name them, and
# nix build .#e2e.cluster runs one by hand.
{
  pkgs,
  chalkos,
  chalkos-k8s,
  image,
  kubernetesImages,
}:
let
  e2e =
    name: run:
    chalkos.lib.e2eCheck {
      inherit pkgs run;
      goPackage = chalkos-k8s;
      name = "chalkos-k8s-e2e-${name}";
      images.CHALKOS_K8S_IMAGE_DIR = image;
      # The container images the test's registry serves, each an OCI layout by its reference.
      vars.CHALKLAB_K8S_IMAGES = "${kubernetesImages}/images.json";
      secrets = ../test/fixtures/secrets/secrets.json;
      fixtures = ../test/fixtures/lab;
    };
in
{
  # A control plane and a worker: bring-up from nothing, pods across the two nodes, the status,
  # renewals, a rotation, the worker's removal and its name's revocation.
  cluster = e2e "cluster" "^TestKubernetesCluster$";
  # The same two nodes: bring-up, then a reboot of the worker and of the control plane.
  reboot = e2e "reboot" "^TestKubernetesReboot$";
}
