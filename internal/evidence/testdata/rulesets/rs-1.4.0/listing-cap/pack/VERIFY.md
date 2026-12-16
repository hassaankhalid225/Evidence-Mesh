# Verifying this EvidenceMesh evidence pack

This pack contains objective test results. It is not a statement that any method is valid and makes no claim about admissibility.

1. Obtain the publisher's public key **independently** (not only from `keys/`). Its key ID (SHA-256 of the raw Ed25519 key) is:

   `f99bea166a81fb881e36f88ddbdaf8a429991df696aad522779a79c9a89adbe5`

2. Run: `emverify . --key <publisher-key.pem> [--tsa-root <tsa-root.pem>]`
3. Or follow docs/methodology/VERIFYING_EVIDENCE.md to re-implement every check with standard tools.

Files: plan.* (pre-registered test plan, signed + RFC 3161 timestamped before collection), manifest.* (signed run record),
ground-truth.json, collection.json, captures/ (raw provider responses named by SHA-256), keys/, tsa/.
