# Signing with a key in AWS KMS

_PRD FR-EVD-10, FR-EVD-11. ADR-0020 (design and sources), ADR-0008 (digest statements), ADR-0007
(key history). Commands: `emctl keys add-kms`, `emctl demo|bundle|heads --kms-key`._

**Status:** built and tested against a local contract fake of AWS KMS only. It has not been run
against a real AWS account yet; ADR-0020 "Not verified" lists what a first live run must check.

With a KMS key, the publisher's private signing key never leaves AWS KMS. `emctl` sends KMS the
bytes to sign, checks the answer, and writes the signature into the pack. Packs signed this way
are ordinary EvidenceMesh packs: the signature is Ed25519, and verifiers use `emverify` with the
same root key as before. They need nothing from AWS.

## 1. Create the key (in AWS)

Create an asymmetric KMS key with:

- key spec **`ECC_NIST_EDWARDS25519`** (Ed25519);
- key usage **`SIGN_VERIFY`**;
- in the region you host in (ADR-0006: London, `eu-west-2`, is the plan; whether that region
  offers this key spec is `UNVERIFIED`).

Give it an alias, for example `alias/evidencemesh-signing`. EvidenceMesh refuses any other key
spec, including ECDSA P-256 and RSA keys.

## 2. Give the signing identity exactly two permissions

The role or user that runs `emctl` needs `kms:Sign` and `kms:GetPublicKey` on this one key, and
nothing else. Replace `REGION`, `ACCOUNT` and `KEY-ID`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "EvidenceMeshSignEd25519Raw",
      "Effect": "Allow",
      "Action": "kms:Sign",
      "Resource": "arn:aws:kms:REGION:ACCOUNT:key/KEY-ID",
      "Condition": {
        "StringEquals": {
          "kms:SigningAlgorithm": "ED25519_SHA_512",
          "kms:MessageType": "RAW"
        }
      }
    },
    {
      "Sid": "EvidenceMeshReadPublicKey",
      "Effect": "Allow",
      "Action": "kms:GetPublicKey",
      "Resource": "arn:aws:kms:REGION:ACCOUNT:key/KEY-ID"
    }
  ]
}
```

- `kms:Sign` is limited to pure Ed25519 over a raw message, the only call `emctl` makes.
- `kms:GetPublicKey` lets `emctl` read and check the public key.
- No `kms:Verify` (verification is local), no key management, no `*` resource.
- The key's key policy must allow IAM policies to grant access (the default key policy does);
  see ADR-0020 for the sources.

## 3. Credentials: the standard AWS chain only

`emctl` never takes an AWS credential from a flag, a file in the repository or its own
configuration, and never logs one. It uses the AWS SDK's default credential chain, for example:

- an IAM role for EC2 or ECS (preferred on a server);
- `AWS_PROFILE` with the shared `~/.aws/config` (for example AWS IAM Identity Center);
- `AWS_ACCESS_KEY_ID` / `AWS_SECRET_ACCESS_KEY` / `AWS_SESSION_TOKEN` in the environment.

The region is taken from the key reference when you give a key ARN; otherwise set `AWS_REGION`
(or a region in the AWS config file).

## 4. Add the KMS key to the key history

A KMS key is trusted only through the publisher's signed key history, like a file key. On the
machine that holds the store's current file key:

```
emctl keys add-kms --dir <store>/keys --kms-key alias/evidencemesh-signing
```

This reads the KMS public key, checks that it is an Ed25519 signing key, and appends an `add`
event to `<store>/keys/history.jsonl`, signed by the current key and time-stamped. Verifiers
keep pinning the same root key (`root-key.pub.pem`).

## 5. Sign with it

Add `--kms-key` to the commands that sign:

```
emctl demo   --store <store> --kms-key alias/evidencemesh-signing
emctl bundle --store <store> --out <pack> --kms-key alias/evidencemesh-signing
emctl heads  --store <store> --kms-key alias/evidencemesh-signing
```

`--kms-key` accepts a key ID, key ARN, alias name (`alias/…`) or alias ARN. `emctl`:

- refuses to sign if the store has no key history, or if the history does not allow this KMS key
  to sign now (not added, retired or revoked). This also catches an alias that now points at
  another key;
- pins the key ARN for the whole command, so the alias cannot switch keys half-way;
- signs a short digest statement instead of a payload over 4096 bytes, the KMS limit (ADR-0008);
- checks every signature against the KMS public key before writing it;
- stops with the KMS error (for example `ThrottlingException`, `AccessDeniedException`) after at
  most 3 attempts per call. Nothing is written when a signature fails.

`--key` and `--kms-key` cannot be combined. `emctl schedule` still signs with the store's file key.

## 6. The file key afterwards

`emctl keys add-kms` leaves the file key valid: it still signs when `--kms-key` is not given, and
`emctl keys revoke` and `emctl keys rotate` still sign with it. There is no command yet that
retires the file key with a retire event signed by the KMS key (a follow-up, ADR-0020 §8). Until
then, keep the file key directory offline once the KMS key signs everything.

## Verifying

Nothing changes for verifiers:

```
emverify --key root-key.pub.pem --tsa-root tsa-root.pem [--key-history history.jsonl] <pack>
```

A pack can hold runs signed by the file key and runs signed by the KMS key; both verify against
the root key through the history.
