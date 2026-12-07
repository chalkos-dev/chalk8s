package kubernetes

// Directories and files of Kubernetes on a node.
const (
	// RunDir holds the files the preparation writes at boot: the kubelet's files, the control
	// plane's certificates and static pods, and the credential provider's files.
	RunDir = "/run/chalk8s"
	// ClusterDir is the output chalk8s-cluster's directory, which holds ClusterFile and NodeFile.
	ClusterDir = "/run/chalkos/outputs/chalk8s-cluster"
	// ClusterFile is the cluster the output chalk8s-cluster renders from the node's documents and
	// image.
	ClusterFile = ClusterDir + "/cluster.json"
	// NodeFile is the node's Kubernetes settings the output chalk8s-cluster renders beside it.
	NodeFile = ClusterDir + "/node.json"
	// PKIDir holds the control plane's certificates, which its static pods mount.
	PKIDir = RunDir + "/pki"
	// CredentialProviderDir holds the kubelet's image credential provider's files. The Nix module
	// names the same directory.
	CredentialProviderDir = RunDir + "/credential-provider"
	// ImageFile is the image's flavor facts, which name its Kubernetes release and CNI.
	ImageFile = "/etc/chalkos/flavor-facts.json"
	// EtcdDataDir is etcd's data directory on VAR.
	EtcdDataDir = "/var/lib/etcd"
)
