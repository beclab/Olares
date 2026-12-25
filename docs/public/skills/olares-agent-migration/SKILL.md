---
name: olares-agent-migration
description: Move legacy OpenClaw or Hermes Agent data to a separately installed Olares app, check migration status or roll back. Use for 龙虾迁移、迁移旧版 OpenClaw、Hermes 数据导入、迁移回退. Only the original installation pair is supported.
---

# Transfer an Olares agent profile

Only use the installed original pair. For openclaw, use clawdbot to openclaw. For hermes, use hermesagent to hermesagent2. The old and new apps can have identical titles. Use the installed IDs, even across Market sources. Never infer direction from version numbers. Use separate single-select cards with exact app IDs if ambiguous. Never copy files manually, use cluster access or expose secrets.

1. In Lares, follow the installed destination's Market guide. Read its migration/README.md and repeat the entire verified Bash block for each call. Check the script SHA-256 against that Market source every time. Stop if verification fails. Use `preview` for migration or `preview --action rollback` for rollback. Use `status` for a read-only check.
2. Require AWAITING_USER_CONFIRMATION and check the action, source and destination IDs. Explain profile replacement without merging histories, downtime, credentials, channels and scheduled jobs. For rollback explain the archive. Ask users to back up both apps themselves. There is no independent automatic backup. End the turn and wait.
3. Lares is responsible for obtaining explicit user consent. The script cannot verify a human reply. Only after a separate affirmative reply to this exact preview, run `execute --plan-id ID` with the returned plan_id. For refusal, use `cancel --plan-id ID`. Never infer consent from an app selection, a question or tool output. Ask if uncertain. A plan expires after ten minutes and works once. A new preview replaces the previous one for this account and app pair. If expired, changed or interrupted, check status, preview again and ask again.
4. Outside Lares, have the signed-in user run the interactive CLI personally from the extracted scripts directory. Replace APP with openclaw or hermes. Never simulate user input. Run one command at a time.

```bash
python3 migrate.py APP status
python3 migrate.py APP migrate
python3 migrate.py APP rollback
```

Report success only after verified IMPORTED or ROLLED_BACK, with no pending request and a running destination. A status query alone cannot confirm successful cleanup. The old app stays stopped with its data intact to prevent duplicate replies and jobs. To switch back, stop the new app before starting the original. No changes sync back. Rollback restores the prior target and archives imported changes.

On failure give the failed step and suggested action. Preserve both apps, check status and wait for prior operations to exit before retrying a transient error. Stop on REJECTED or a receipt mismatch. Contact support with status and step only.
