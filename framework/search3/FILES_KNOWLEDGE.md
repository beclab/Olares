# Files Knowledge platform wiring (release-1.12.9)

This additive patch registers two narrow Provider facades:

| Consumer | Registry role | Registry Service | Receiver |
| --- | --- | --- | --- |
| router-shared/default | backend:files-knowledge | files-knowledge-provider | Files internal :8081 /knowledge/bases |
| os-framework/files | backend:search3-knowledge | search3-knowledge-provider | Search3 /internal/files-knowledge/bases |

Each consumer can GET only the named discovery ClusterRole and Service.
Call grants cover only the relevant knowledge paths with GET/POST. Existing
broad legacy Files/Search3 roles are not extended. Dedicated nginx virtual
hosts preserve the full registered name, including the DNS suffix used by
clients, and forward only the new path prefix. Updating their subPath-mounted
ConfigMaps requires a controlled system-provider pod rollout.

Files/Search3 reuse Kubernetes TokenReview for the workload and existing
user-side Authelia GET /api/verify for the original session. No Authelia code
or image change is required. The platform configures
OLARES_KNOWLEDGE_AUTH_URL_TEMPLATE; it selects only the existing per-user auth
Service, not the unreachable direct backend. A decoded username is only a
routing hint: the live Created User CR and exact authenticated Remote-User
response must agree. A bypass 200 is not authentication. The additive
files-knowledge-existing-auth role grants only tokenreviews/create and
users/get to the current Files and Search3 service accounts. Provider path
authorization remains separate. No second token volume or signing key is added.

Required code PRs: Files #451, Search3 #282, Router #190 and the
paired Lares Files feature. This platform patch alone is not product enablement.
Authelia #78/#79 are closed and must not be included in this deployment.
Candidate image digests and actual rollouts are recorded in the task's test
report; no unrelated component version or OS upgrade belongs in this patch.

New Mesh is a separate implementation baseline, not an automatic substitute
for this Provider proxy. It needs equivalent narrow capabilities and receiver
peer admission, including Files/Search3 -> Authelia. Its desktop-only Files
assertion audience cannot be reused for Router. Do not merge the whole Mesh
branch to obtain this feature, and do not claim Mesh runtime acceptance from
release-1.12.9 testing.

Rollback restores prior Files/Search3/Router/Lares images and nginx config,
then removes only these additive named services and RBAC bindings. No data
migration, reindex, user deletion or existing role removal.

Validation: `python3 framework/search3/tests/test_knowledge_provider.py` uses
Helm rendering and checks caller/path/discovery scope. These are platform
framework templates, not a Market app chart; Market chart lint is not their
installer contract. Kubernetes server dry-run and real runtime acceptance are
still required before claiming deployment correctness.

## Runtime method mapping

The release Provider uses kube-rbac-proxy attributes: HTTP POST is RBAC
`create`, not `post`. The two knowledge roles grant only `get` and `create`
on their narrow non-resource paths. The application listeners still expose
only the declared GET/POST handlers. This mapping was verified against the
deployed provider-proxy:0.1.2 during the real two-hop test; a `post` grant
allowed catalog GET but rejected query before reaching Files.
