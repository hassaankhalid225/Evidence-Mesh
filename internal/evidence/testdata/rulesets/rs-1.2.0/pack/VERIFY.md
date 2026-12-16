# Verifying this EvidenceMesh evidence pack

This pack contains objective test results. It is not a statement that any method is valid and makes no claim about admissibility.

1. Obtain the publisher's public key **independently** (not only from `keys/`). Its key ID (SHA-256 of the raw Ed25519 key) is:

   `1adb43bc36c8a9b4d50e687e98bccb799a9c3fa1f007fced7d7b17e9abb3e563`

2. Run: `emverify . --key <publisher-key.pem> [--tsa-root <tsa-root.pem>]`
3. Or follow docs/methodology/VERIFYING_EVIDENCE.md to re-implement every check with standard tools.

Files: plan.* (pre-registered test plan, signed + RFC 3161 timestamped before collection), manifest.* (signed run record),
ground-truth.json, collection.json, captures/ (raw provider responses named by SHA-256), keys/, tsa/.
