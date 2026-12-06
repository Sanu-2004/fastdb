# FastDB HTTP security

The development listener requires explicit `-dev-local` and a numeric
loopback bind. Use bootstrap bearer authentication for authenticated
local clients. A non-loopback bind requires authenticated mode and an
operator-supplied PEM certificate chain and private key. FastDB uses TLS
1.2 or later. Configure DNS or IP SANs for the address used by clients
and validate the server certificate through the client trust store.
HTTPS termination is inside FastDB. Forwarded host and scheme headers
carry no authorization weight.

The bootstrap credential is a randomly generated 32-byte key provisioned
by the operator. FastDB receives the SHA-256 digest of its bytes through
configuration. Named service credentials are generated from the operating
system random source and their SHA-256 digests live in the private registry.
Digest comparisons use the standard library's constant-time comparison.
These credentials use random keys and a bearer header for every request.
Keep the clear key in the caller's secret store or in memory during an
interactive browser session. [Provisioning and permission reference](../server/httpapi/README.md#bootstrap-administrator-access)

The HTTP API accepts a single Origin header when it exactly matches the
request's scheme and authority. It rejects opaque or repeated origins.
Cleartext requests also require a loopback authority. `Forwarded`,
`X-Forwarded-Host` and `X-Forwarded-Proto` cannot change these decisions.
Browser clients send one explicit bearer header. Authentication uses no
ambient cookie credentials. Responses set no-store cache control, avoid
referrers and disallow framing. Health and readiness expose status alone
and are public on the configured listener. All versioned routes
authenticate before dispatch and scoped routes also check the
corresponding grant.

Only the service account and trusted operators should be able to write
the registry root, its ancestors or the TLS private key files. FastDB
stores data, schema and registry metadata on the local filesystem.
Use volume encryption when at-rest encryption is required. Transport
encryption covers data in transit. A compromised service account can
access its data and keys. Protect TLS private keys and registry backups
with the same ownership rules as the data root.

Revocation removes the key digest and grants in one durable registry
publication. An authorized request already in progress may complete.
If issuing or revoking a key returns an uncertain commit outcome, reopen
the registry and reconcile the current key list. The issuance response
contains the only copy of the clear key held by the service.
