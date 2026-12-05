# FastDB Studio

Studio is a React and TypeScript browser client for FastDB. The initial
workspace shows actual server readiness and the database registrations
visible to the current API credential.

## Run locally

Start `fastdb-server` on `127.0.0.1:8080`, then run these commands from
`studio` with Node.js 24 or later.

```sh
npm ci
npm test
npm run dev
```

Open the loopback URL printed by Vite. The development proxy forwards
API, readiness and documentation requests to FastDB. Set
`FASTDB_DEV_BACKEND` before starting Vite to use another server origin.
Enter a bearer key with database access in authenticated mode. Explicit
loopback development mode accepts an empty key. Connect and disconnect
update the current browser session. Reloading clears the bearer key.
Only the appearance preference is saved.

`npm run build` type-checks the source and builds the static bundle in
`dist`. Serve the bundle and the FastDB HTTP API on the same origin.
