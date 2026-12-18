# Verifying this EvidenceMesh evidence pack

This pack contains objective test results. It is not a statement that any method is valid and makes no claim about admissibility.

1. Obtain the publisher's public key **independently** (not only from `keys/`). Its key ID (SHA-256 of the raw Ed25519 key) is:

   `1c6c29b8e8b34fa1a671aea3dce8afc307ac362ddcb6620799b562afe1e9d006`

2. Run: `emverify . --key <publisher-key.pem> [--tsa-root <tsa-root.pem>]`
3. Or follow docs/methodology/VERIFYING_EVIDENCE.md to re-implement every check with standard tools.

Files: plan.* (pre-registered test plan, signed + RFC 3161 timestamped before collection), manifest.* (signed run record),
ground-truth.json, collection.json, captures/ (raw provider responses named by SHA-256), keys/, tsa/.
