# Files RAG candidate image integration (not a release)

## Architecture change: no Authelia modifications

Authelia #78 and #79 are CLOSED, unmerged, at the user's request. This
candidate restores the unchanged baseline Authelia image. Files 907696ff,
Search3 a703504 and platform 16460851a now use existing Kubernetes TokenReview
and per-user Authelia GET /api/verify. No custom principal endpoint is required.
The complete image set still requires original-Authelia UI re-acceptance.

Manifest changes alone do not prove runtime acceptance. Previous passing
custom-principal tests are historical, not acceptance of the new design.
Router/Lares application chart upgrades are deferred; do not merge this PR or
upgrade the host OS.

Stacked on Olares #4758. Merge the platform wiring first and retarget this PR
to the personal release-1.12.9 baseline. Do not merge or upgrade an entire OS
merely to test these three image substitutions. No Mesh platform upgrade is
included. Search3 monitor/validation and all unrelated images remain unchanged.

| Component | Source PR / commit | GitHub Actions run |
| --- | --- | --- |
| Authelia | unchanged baseline 1.12.9-d9463fe8 | no new build or Authelia source changes |
| Search3 server | beclab/search#282 / a703504 | https://github.com/beclab/search/actions/runs/52432357385 |
| Files server | beclab/files#451 / 907696ff | https://github.com/beclab/files/actions/runs/52432022351 |

Both receiver Actions builds succeeded for amd64/arm64. Templates pin their
immutable multi-architecture manifest digests, not floating preview tags.
Files digest is `sha256:e7076ec008f7c272b29c541dc37b13fcdcf74145f688430cc7ca9999111d4ece`;
Search3 digest is `sha256:23e8568579a9fd4cda8f0ba4e7554e9cc63a3116c56ca60405efb56c12536221`.
Both receiver rollouts are Ready on authorized testip78. Original-Authelia
runtime/UI acceptance is pending until recorded. Router/Lares use their
existing candidate images; no application chart upgrade is required or allowed.

Deploy narrowly: platform grants and Provider configuration, replace both
receiver images/environment, then restore baseline Auth once no receiver
depends on the withdrawn custom endpoint. Existing user index
models and data directories must stay unchanged. Model dependencies need to
be ready before retrieval acceptance. Wait for readiness and verify actual
Pod imageIDs after each update.

Rollback app consumers first, then Files to beclab/files-server:v0.2.225,
Search3 server to beclab/search3:v0.4.20, and Auth to
beclab/auth:1.12.9-d9463fe8. Remove only additive knowledge wiring if rolling
back #4758 too. No deletion, schema downgrade or forced index rebuild. Do not
pair old custom-principal receiver images with baseline Auth as a working
rollback. Never downgrade Lares schema-3 workspaces to dsh 0.2.

Local gate: `python3 framework/search3/tests/test_knowledge_provider.py`.
The installation templates are platform framework inputs, not Market charts.
Full new-Mesh and real two-user checks remain separate uncompleted gates.
