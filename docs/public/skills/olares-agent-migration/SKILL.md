---
name: olares-agent-migration
description: Move legacy OpenClaw or Hermes Agent data to a separately installed Olares app, check migration status or roll back. Use for 龙虾迁移、迁移旧版 OpenClaw、Hermes 数据导入、迁移回退. Only the original installation pair is supported.
---

# Transfer an Olares agent profile

Only use the installed original pair. For openclaw, use clawdbot to openclaw. For hermes, use hermesagent to hermesagent2. The old and new apps can have identical titles. Use the installed IDs, even across Market sources. Never infer direction from version numbers. Use separate single-select cards with exact app IDs if ambiguous. Never copy files manually, use cluster access or expose secrets.

1. Follow the destination's Market guide and verify the script SHA-256 before execution. In Lares, run the verified preview in its current session. Keep the same conversation and workspace for the confirmation. If verification or the session check fails, stop. In other environments ask the user to run the signed-in interactive CLI personally.
2. Explain profile replacement without merging histories, downtime, model and channel credentials, and possible immediate activation of scheduled jobs. Ask the user to back up both apps themselves. There is no automatic independent backup.
3. AWAITING_USER_CONFIRMATION means no execution yet. End the turn. Only repeat the verified command after a separate direct confirmation within ten minutes. Never treat a selection as consent or simulate terminal input.
4. Use the extracted scripts directory. Replace APP with openclaw or hermes, and run only one action at a time.

```bash
python3 migrate.py APP status
python3 migrate.py APP migrate
python3 migrate.py APP rollback
```

Report success only after verified IMPORTED or ROLLED_BACK, with no pending request and a running destination. A status query alone cannot confirm successful cleanup. The old app stays stopped with its data intact to prevent duplicate replies and jobs. To switch back, stop the new app before starting the original. No changes sync back. Rollback restores the prior target and archives imported changes.

On failure give the failed step and suggested action. Preserve both apps, check status and wait for prior operations to exit before retrying a transient error. Stop on REJECTED or a receipt mismatch. Contact support with status and step only.
