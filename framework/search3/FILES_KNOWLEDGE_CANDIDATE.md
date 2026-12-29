# Files RAG candidate image integration (not a release)

## Architecture change: no Authelia modifications

Authelia #78 and #79 are CLOSED, unmerged, at the user's request. This
candidate restores the unchanged baseline Authelia image. Files 907696ff,
Search3 a703504 and platform 16460851a now use existing Kubernetes TokenReview
and per-user Authelia GET /api/verify. No custom principal endpoint is required.
The complete image set passed original-Authelia real Lares UI re-acceptance.

Manifest changes alone do not prove runtime acceptance. Previous passing
custom-principal tests are historical, not acceptance of the new design.
Router/Lares application chart upgrades are deferred; do not merge this PR or
upgrade the host OS.

Consolidated into Olares #4758 at the user's request: one PR per repository.
Former image PR #4760 is superseded; wiring and these two image pins are
reviewed together against release-1.12.9. No Authelia manifest change, OS
upgrade or Mesh platform upgrade is included. Search3 monitor/validation and
all unrelated images remain unchanged.

| Component | Source PR / commit | GitHub Actions run |
| --- | --- | --- |
| Authelia | unchanged baseline 1.12.9-d9463fe8 | no new build or Authelia source changes |
| Search3 server | beclab/search#282 / a703504 | https://github.com/beclab/search/actions/runs/52432357385 |
| Files server | beclab/files#451 / 907696ff | https://github.com/beclab/files/actions/runs/52432022351 |

Both receiver Actions builds succeeded for amd64/arm64. Templates pin their
immutable multi-architecture manifest digests, not floating preview tags.
Files digest is `sha256:e7076ec008f7c272b29c541dc37b13fcdcf74145f688430cc7ca9999111d4ece`;
Search3 digest is `sha256:23e8568579a9fd4cda8f0ba4e7554e9cc63a3116c56ca60405efb56c12536221`.
Both receiver rollouts and restored baseline Auth are Ready on testip78.
Real Lares UI passed normal answer/source, empty KB, partial roots,
all-invalid roots with actionable error, reload persistence, unavailable
picker and post-fixture-recovery answer. Receiver identity API: 10/10;
invalid request/credential API: 9/9. Local report and actual screenshots:
`2026-12-29-Lares-Files-RAG实施与实测记录.md` (existing-auth evidence).
Fixture recovery required explicit registration of only its original roots;
natural watcher recovery is NOT claimed. Router/Lares use their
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
