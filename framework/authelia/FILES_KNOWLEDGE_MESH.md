# Knowledge verification: native Mesh capability prerequisite

This PR targets `feat/traffic-1129-platform-access`, not release-1.12.9.
It pairs with beclab/authelia#79. Only the two **receiving** services can
POST `/api/knowledge/principal`; Router's source credential is a separate
TokenReview input. Existing Files key-read capability remains unchanged.

This prerequisite is deliberately not a claim that the full Mesh retrieval
chain is ready. No shared `os-internal` or `default` identity is authorized.
The Search3 policy must remain unapplied until its live Deployment has the
dedicated `search3-server` ServiceAccount and the platform controller verifies
that workload binding. The present Search3 template still uses os-internal.

## Remaining Mesh activation gates

- Migrate Search3 to its dedicated identity while preserving its actual
  Kubernetes API requirements and existing incoming service contracts; test
  that migration on a Mesh host, not the release host.
- Router currently uses `router-shared/default`. The Mesh CRDs explicitly
  forbid default for an application request. It needs a dedicated identity,
  matching credential verifier allowlist, and an approved AppAccessRequest.
  `router-shared` cannot be represented as a fixed Platform namespace.
- Add narrow GET/POST Files and Search3 capabilities and discovery endpoints
  for their real listeners. The desktop Files assertion receiver is not a
  Router-to-Files listener. Do not grant broad Files paths.
- Verify denial on absent/revoked grants, deleted/recreated accounts and
  workloads, then repeat real Lares UI acceptance on that Mesh host.

This PR does not upgrade an OS, merge Mesh into release, invent an approval,
or enable access for a shared identity. The current release implementation
and its actual test evidence are reviewed independently in Olares#4758.

Validation: `python3 framework/authelia/tests/test_knowledge_access.py`.
This is a configuration contract test, not controller or data-plane acceptance.
