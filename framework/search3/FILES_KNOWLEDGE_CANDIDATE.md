# Files RAG candidate image integration (not a release)

## Architecture change: no Authelia modifications

Authelia #78 and #79 are CLOSED, unmerged, at the user's request. This
candidate restores the unchanged baseline Authelia image. Do not deploy this
image set yet: the Files/Search3 candidates and the stacked platform wiring
still depend on the withdrawn `/api/knowledge/principal` interface. They must
be replaced and re-tested against existing platform authentication first.

The live test host has NOT been rolled back by this manifest change. The
previous passing tests below are historical, not acceptance of the new design.
Router/Lares application chart upgrades are deferred; do not merge this PR or
upgrade the host OS. The remaining text records the previous candidate only.

Stacked on Olares #4758. Merge the platform wiring first and retarget this PR
to the personal release-1.12.9 baseline. Do not merge or upgrade an entire OS
merely to test these three image substitutions. No Mesh platform upgrade is
included. Search3 monitor/validation and all unrelated images remain unchanged.

| Component | Source PR / commit | GitHub Actions run |
| --- | --- | --- |
| Authelia | beclab/authelia#78 / d300600dc61e446fbb7d9446bacacee3986a41ba | https://github.com/beclab/authelia/actions/runs/52412550103 |
| Search3 server | beclab/search#282 / be5f97a | https://github.com/beclab/search/actions/runs/52403771613 |
| Files server | beclab/files#451 / 14ed7527 | https://github.com/beclab/files/actions/runs/52404482126 |

All three Actions builds succeeded for amd64/arm64. Templates pin their
immutable multi-architecture manifest digests, not floating preview tags.
These exact manifests run on the authorized testip78 host. Principal API
verification passed 8/8; Router -> Files -> Search3 returned the dedicated
test KB's mission.txt evidence. This is API evidence, not completed Lares UI
acceptance. The paired Router/Lares app candidates require separate chart PRs.

Deploy narrowly in order: platform grants and Provider proxy configuration,
Authelia, Search3 server, Files server, Router, Lares. Existing user index
models and data directories must stay unchanged. Model dependencies need to
be ready before retrieval acceptance. Wait for readiness and verify actual
Pod imageIDs after each update.

Rollback app consumers first, then Files to beclab/files-server:v0.2.225,
Search3 server to beclab/search3:v0.4.20, and Auth to
beclab/auth:1.12.9-d9463fe8. Remove only additive knowledge wiring if rolling
back #4758 too. No deletion, schema downgrade or forced index rebuild.

Local gate: `python3 framework/search3/tests/test_knowledge_provider.py`.
The installation templates are platform framework inputs, not Market charts.
Real UI failure cases and the full Mesh chain remain separate acceptance gates.
