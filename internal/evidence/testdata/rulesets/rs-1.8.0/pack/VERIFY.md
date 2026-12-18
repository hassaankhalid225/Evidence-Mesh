# Verifying this EvidenceMesh evidence pack

This pack contains objective test results. It is not a statement that any method is valid and makes no claim about admissibility.

1. Obtain the publisher's public key **independently** (not only from `keys/`). Its key ID (SHA-256 of the raw Ed25519 key) is:

   `66ba3bc78aac8064f56eb1ff643d5fecdf48da3eefc991d9ebc9f6e6033dca07`

2. Run: `emverify . --key <publisher-key.pem> [--tsa-root <tsa-root.pem>]`
3. Or follow docs/methodology/VERIFYING_EVIDENCE.md to re-implement every check with standard tools.

Files: plan.* (pre-registered test plan, signed + RFC 3161 timestamped before collection), manifest.* (signed run record),
ground-truth.json, collection.json, captures/ (raw provider responses named by SHA-256), keys/, tsa/.
