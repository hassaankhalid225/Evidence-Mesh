# Public demo on Vercel (ADR-0015)

A read-only EvidenceMesh demo with **simulated data only**: the real API and web app over a run
store produced by the simulated provider. Not a way to host customer data: the server refuses to
start unless every ledger entry is a simulated stream and the store holds no private key, and it
has no authentication.

```
scripts/vercel-demo.sh --out /tmp/em-vercel              # stage only (what Vercel builds)
VERCEL_TOKEN=... scripts/vercel-demo.sh --out /tmp/em-vercel --deploy [--project evidencemesh-demo]
```

Run the staged project locally exactly as Vercel does:

```
cd /tmp/em-vercel && go build -o server ./cmd/server && PORT=8080 ./server
```

- `server/main.go`: the demo server (copied to `cmd/server/main.go` in the staging directory).
- `server/demo/`: filled in the staging copy only (store and built web app); see its README.
