# Image tests of refusals from a JSON file of cases: base holds the documents of every case's
# config, and cases, by name, the documents each case adds to it, replacing a document of the same
# kind and name, and the refusals its config gets, as chalkos.tests takes them. A case with before
# is a change: from base with the documents of before, an empty list for base alone, to its
# config. A case's facts, such as the materials the node holds, are those the rules read, the same
# before and after the change. A test is named <prefix>-<case>, and each config holds its case
# alone, as the schemas stop at the first document they refuse and the rules skip a config whose
# references or uniqueness fail.
{ lib, pkgs }:
prefix: file:
let
  inherit (lib.importJSON file) base cases;
  key = d: "${d.kind}/${d.metadata.name}";
  config =
    name: documents:
    let
      kept = lib.filter (b: !lib.any (d: key d == key b) documents) base;
    in
    # JSON is YAML, one document per line.
    pkgs.writeText "${prefix}-${name}.yaml" (
      lib.concatMapStringsSep "---\n" (d: builtins.toJSON d + "\n") (kept ++ documents)
    );
in
lib.mapAttrs' (
  name: c:
  lib.nameValuePair "${prefix}-${name}" (
    {
      node = "r1";
      config = config name c.documents;
      inherit (c) refusals;
    }
    // lib.optionalAttrs (c ? before) { before = config "${name}-before" c.before; }
    // lib.optionalAttrs (c ? facts) {
      inherit (c) facts;
      oldFacts = c.facts;
    }
  )
) cases
