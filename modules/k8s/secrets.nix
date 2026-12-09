# The k8s flavor's managed secrets: the cluster's four CAs, the service-account key and the
# encryption key, which chalkctl generates per cluster, and the kubelet client certificate issued
# for each worker. Control-plane nodes receive every material with its key and the node issuer,
# with which they renew node certificates; workers receive the certificates of the Kubernetes and
# kubelet serving CAs and their kubelet's certificate. node.nix grants them to k8s-prepare.
{ chalkosLib, ... }:
let
  inherit (chalkosLib) cel;
  ca = commonName: {
    type = "x509-ca";
    subject.commonName = commonName;
    lifetime = "10y";
    group = "cas";
  };
in
{
  config = {
    chalkos.secrets = {
      materials = {
        # A rotation cross-signs the new Kubernetes CA with the old one, which the API server
        # serves after its certificate from the switch to the finish: a client that trusts the
        # old CA alone keeps verifying it until it is refreshed.
        ca = ca "kubernetes" // {
          crossSign = true;
        };
        frontProxyCA = ca "front-proxy-ca";
        etcdCA = ca "etcd-ca";
        kubeletServingCA = ca "kubelet-serving-ca";
        serviceAccountKey = {
          type = "signing-key";
          algorithm = "ecdsa-p256";
        };
        encryptionKey = {
          type = "named-symmetric-key";
          bytes = 32;
          nameTemplate = "chalkos-{time}";
        };
      };
      leaves.kubeletClient = {
        from = "ca";
        subject = {
          commonName = cel "'system:node:' + node.name";
          organizations = [ "system:nodes" ];
        };
        usages = [ "client" ];
        lifetime = "1y";
      };
      shares = [
        {
          to = cel "role.coordinator";
          key = [
            "ca"
            "frontProxyCA"
            "etcdCA"
            "kubeletServingCA"
            "serviceAccountKey"
            "encryptionKey"
            "nodeIssuer"
          ];
        }
        {
          to = cel "!role.coordinator";
          trust = [
            "ca"
            "kubeletServingCA"
          ];
          leaves = [ "kubeletClient" ];
        }
      ];
    };
  };
}
