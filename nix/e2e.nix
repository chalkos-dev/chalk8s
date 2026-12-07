# The end-to-end checks, which boot the k8s image in chalklab VMs with chalkos.lib.e2eCheck: a
# check per test, built from test/e2e with chalk8s's source and vendored modules. They need KVM,
# so they are no flake checks: CI builds them as the labels of a pull request name them, and
# nix build .#e2e.cluster runs one by hand.
{
  pkgs,
  chalkos,
  chalk8s,
  image,
  kubernetesImages,
}:
let
  e2e =
    name: run:
    chalkos.lib.e2eCheck {
      inherit pkgs run;
      goPackage = chalk8s;
      name = "chalk8s-e2e-${name}";
      images.CHALK8S_IMAGE_DIR = image;
      # The container images the test's registry serves, each an OCI layout by its reference.
      vars.CHALKLAB_K8S_IMAGES = "${kubernetesImages}/images.json";
      secrets = ../test/fixtures/secrets/secrets.json;
      fixtures = ../test/fixtures/lab;
    };
in
{
  # A control plane and a worker: bring-up from nothing, then pods across the two nodes.
  cluster = e2e "cluster" "^TestKubernetesCluster$";
}
