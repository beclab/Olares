# Files RAG candidate image integration (not a release)

## Architecture change: no Authelia modifications

Authelia #78 and #79 are CLOSED, unmerged, at the user's request. This
candidate restores the unchanged baseline Authelia image. Files 907696ff,
Search3 80f3b70 and platform 16460851a now use existing Kubernetes TokenReview
and per-user Authelia GET /api/verify. No custom principal endpoint is required.
The complete image set passed original-Authelia real Lares UI re-acceptance.

Manifest changes alone do not prove runtime acceptance. Previous passing
custom-principal tests are historical, not acceptance of the new design.
Router/Lares application chart upgrades are deferred; do not merge this PR or
upgrade the host OS.

Consolidated into Olares #4758 at the user's request: one PR per repository.
Former image PR #4760 is superseded; wiring and candidate image pins are
reviewed together against release-1.12.9. No Authelia manifest change, OS
upgrade or Mesh platform upgrade is included. Search3 server and monitor are
updated together for restored-root indexing; validation and unrelated images
remain unchanged.

| Component | Source PR / commit | GitHub Actions run |
| --- | --- | --- |
| Authelia | unchanged baseline 1.12.9-d9463fe8 | no new build or Authelia source changes |
| Search3 server + monitor | beclab/search#282 / 80f3b70 | https://github.com/beclab/search/actions/runs/52451384812 |
| Files server | beclab/files#451 / 907696ff | https://github.com/beclab/files/actions/runs/52432022351 |

Both receiver Actions builds succeeded for amd64/arm64. Templates pin their
immutable multi-architecture manifest digests, not floating preview tags.
Files digest is `sha256:e7076ec008f7c272b29c541dc37b13fcdcf74145f688430cc7ca9999111d4ece`;
Search3 server digest is `sha256:e5f959ff9af5bc12b98f2d94fbc918a9e6ed0673bb4b550b61d8c8599515059b`;
monitor digest is `sha256:13c8b517af224a5b73f42b5c8858032fd45a126757159927c26f441ef8bff75b`.
Both receiver rollouts and restored baseline Auth are Ready on testip78.
Real Lares UI passed normal answer/source, empty KB, partial roots,
all-invalid roots with actionable error, reload persistence, unavailable
picker and post-fixture-recovery answer. Receiver identity API: 10/10;
invalid request/credential API: 9/9. Local report and actual screenshots:
`2026-12-29-Lares-Files-RAG实施与实测记录.md` (existing-auth evidence).
The earlier fixture recovery required explicit registration of its original
roots. The follow-up 80f3b70 fixes event-driven root restoration and literal
hyphenated full-text queries. On testip78, both a single root and its ancestor
were moved away and restored: indexing recovered to ready 2/2 without root
registration or manual rebuilding. Actual Settings query/reload and Desktop
full-text search/reload passed. Local evidence: `root-restore-fixed-single.json`,
`root-restore-fixed-ancestor.json`, `legacy-search-ui-fixed-ready.json`, and
`runtime-root-restore-fixed.json` (actual Pod imageIDs).
Router/Lares use their
existing candidate images; no application chart upgrade is required or allowed.

Deploy narrowly: platform grants and Provider configuration, replace both
receiver images/environment, then restore baseline Auth once no receiver
depends on the withdrawn custom endpoint. Existing user index
models and data directories must stay unchanged. Model dependencies need to
be ready before retrieval acceptance. Wait for readiness and verify actual
Pod imageIDs after each update.

Rollback app consumers first, then Files to beclab/files-server:v0.2.225,
Search3 server and monitor to beclab/search3:v0.4.20 and
beclab/search3monitor:v0.4.20 respectively, and Auth to
beclab/auth:1.12.9-d9463fe8. Remove only additive knowledge wiring if rolling
back #4758 too. No deletion, schema downgrade or forced index rebuild. Do not
pair old custom-principal receiver images with baseline Auth as a working
rollback. Never downgrade Lares schema-3 workspaces to dsh 0.2.

For rollback of only the 80f3b70 follow-up, preserve Provider wiring and Files;
restore server to the previously tested existing-auth candidate
`docker.io/beclab/search3:preview-files-rag-existing-auth-20261229@sha256:23e8568579a9fd4cda8f0ba4e7554e9cc63a3116c56ca60405efb56c12536221`
and monitor to `beclab/search3monitor:v0.4.20`. This also restores their known
literal-query and natural-root-recovery limitations; it is not a bug fix.

Local gate: `python3 framework/search3/tests/test_knowledge_provider.py`.
The installation templates are platform framework inputs, not Market charts.
Full new-Mesh and real two-user checks remain separate uncompleted gates.
