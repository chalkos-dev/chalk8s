#!/usr/bin/env bash
# Writes the test-only secrets of this directory anew: lab.json and net.json, version 5 secrets
# files as `chalkctl gen secrets --cluster lab --plaintext` and `--cluster net` write them for the
# cluster files of test/fixtures/lab, and bootstrap-ca.pem, both cluster CAs' certificates, which
# the test images carry as their Bootstrap CA. Run it with openssl and jq on the PATH to rotate
# them; the test images and the VMs then change with them. Every certificate is valid from 2026-01-01 to
# 2126-01-01, so no VM clock sees it outside its validity.
set -euo pipefail
cd "$(dirname "$0")"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

validity=(-not_before 20260101000000Z -not_after 21260101000000Z)
key() { openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 -out "$work/$1"; }
# ca <name> <common name> <path length>
ca() {
  key "$1.key"
  openssl req -x509 -new -key "$work/$1.key" -sha256 "${validity[@]}" -subj "/CN=$2" \
    -addext "basicConstraints=critical,CA:TRUE,pathlen:$3" \
    -addext "keyUsage=critical,keyCertSign,cRLSign" -out "$work/$1.crt"
}

# lists <cluster> <cluster CA key>: adds trustGeneration, revocations and retired to
# <cluster>.json.
lists() {
  local rev='{"version":1,"entries":[]}' ret='{"version":1,"names":[]}'
  sig() { printf '%s' "$1" | openssl dgst -sha256 -sign "$2" -binary | base64 -w0; }
  jq --arg rev "$(printf '%s' "$rev" | base64 -w0)" --arg revSig "$(sig "$rev" "$2")" \
    --arg ret "$(printf '%s' "$ret" | base64 -w0)" --arg retSig "$(sig "$ret" "$2")" \
    '.trustGeneration = 1
      | .revocations = {version: 1, list: $rev, signature: $revSig}
      | .retired = {version: 1, list: $ret, signature: $retSig}' \
    "$1.json" >"$work/$1.json"
  mv "$work/$1.json" "$1.json"
}

# cluster <cluster> <flavor>: writes <cluster>.json and leaves the cluster CA's certificate in
# $work/<cluster>-ca.crt.
cluster() {
  local c=$1
  # The cluster CA issues the cluster's node issuer, which issues the certificates of the
  # cluster's nodes for TLS servers and clients only. Subjects name the cluster and the month, as
  # chalkctl's do.
  ca "$c-ca" "chalkos cluster CA $c 2026-01" 2
  printf '%s\n' "basicConstraints=critical,CA:TRUE,pathlen:0" "keyUsage=critical,keyCertSign,cRLSign" \
    "extendedKeyUsage=serverAuth,clientAuth" "subjectKeyIdentifier=hash" "authorityKeyIdentifier=keyid" \
    >"$work/node-issuer.ext"
  key "$c-node-issuer.key"
  openssl req -new -key "$work/$c-node-issuer.key" -subj "/CN=chalkos node issuer $c 2026-01" \
    -out "$work/$c-node-issuer.csr"
  openssl x509 -req -in "$work/$c-node-issuer.csr" -CA "$work/$c-ca.crt" -CAkey "$work/$c-ca.key" \
    -set_serial 2 -sha256 "${validity[@]}" -extfile "$work/node-issuer.ext" -out "$work/$c-node-issuer.crt"

  # Version 5: the cluster, of its flavor, with its cluster CA, its node issuer and its recovery
  # secret; chalkctl secrets sync adds the flavor's materials when a test brings the cluster up.
  jq -n --arg cluster "$c" --arg flavor "$2" \
    --rawfile caCert "$work/$c-ca.crt" --rawfile caKey "$work/$c-ca.key" \
    --rawfile niCert "$work/$c-node-issuer.crt" --rawfile niKey "$work/$c-node-issuer.key" \
    --arg recovery "$(openssl rand -base64 32)" \
    '{version: 5, cluster: $cluster, flavor: $flavor, storeVersion: 1,
      ca: {type: "x509-ca", current: {certificate: $caCert, key: $caKey}},
      nodeIssuer: {type: "x509-ca", current: {certificate: $niCert, key: $niKey}},
      recoverySecret: $recovery}' \
    >"$c.json"

  # Trust generation 1 and the two lists, empty at version 1, each signed with the cluster CA key
  # over the list's exact bytes (ECDSA with SHA-256, DER), as chalkctl gen secrets writes them.
  lists "$c" "$work/$c-ca.key"
}

# The cluster lab, of the flavor k8s, which every lab of test/fixtures/lab holds, and the cluster
# net, of the flavor router, which holds TestKubernetesBGP's router r1.
cluster lab k8s
cluster net router

# The Bootstrap CA of the test images: both cluster CAs, as jq -r '.ca[0]' lab.pub.json
# net.pub.json extracts them from the public halves chalkctl writes. The k8s image and the router
# image carry the same bundle, so each node accepts its cluster's CA.
cat "$work/lab-ca.crt" "$work/net-ca.crt" >bootstrap-ca.pem
