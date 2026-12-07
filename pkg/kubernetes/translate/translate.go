// Package translate translates a node's config on an image with Kubernetes: it builds the cluster
// from the Node, Cluster and Flannel documents and the node's Kubernetes settings from its Node,
// Host, Network and Volume documents, which the output chalk8s-cluster renders, and reads the
// Cluster's sandbox image and the Addon documents' objects.
package translate

// API is the apiVersion of the Kubernetes flavor's kinds.
const API = "k8s.chalkos.dev/v1alpha1"

// deref is the string s points to, or "" for nil.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
