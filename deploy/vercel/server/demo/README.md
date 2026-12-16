# Embedded demo data (filled by scripts/vercel-demo.sh, never committed)

`scripts/vercel-demo.sh` copies into this directory, in its staging copy only:

- `store/`: a run store produced by `emctl schedule` against the **simulated** provider. It holds
  the ledger, the run packs and the **public** keys only (`root-key.pub.pem`, `dev-tsa-root.pem`,
  `history.jsonl`). No private key, no tenant credential, no real data.
- `web/`: the built web app (`web/` → `npm run build`).

In the repository this directory holds only this file, so `go build` and `go vet` work without it.
