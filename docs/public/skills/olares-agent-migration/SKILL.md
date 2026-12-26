---
name: olares-agent-migration
description: Move legacy OpenClaw or Hermes Agent data to a separately installed Olares app, check migration status or roll back. Use for 龙虾迁移、迁移旧版 OpenClaw、Hermes 数据导入、迁移回退. Only the original installation pair is supported.
---

# Transfer an Olares agent profile

Only use the installed original pair. For openclaw, use clawdbot to openclaw. For hermes, use hermesagent to hermesagent2. The old and new apps can have identical titles. Use the installed IDs, even across Market sources. Never infer direction from version numbers. Use separate single-select cards with exact app IDs if ambiguous. Never copy files manually, use cluster access or expose secrets.

1. In Lares, follow the installed destination's Market guide. Read its migration/README.md and repeat the entire verified Bash block for each call. Check the script SHA-256 against that Market source every time. Stop if verification fails. Use `preview` for migration or `preview --action rollback` for rollback. Use `status` for a read-only check.
2. Require AWAITING_USER_CONFIRMATION. Review the exact action, source and destination IDs. Explain downtime, backup of both profiles, credentials, jobs, channels and the effect of replacement or rollback. The tool makes no independent backup. Call `ask_user_question` immediately with one single-select card in the user's language. Include both IDs and the operation. Offer Cancel first, then Confirm migration or Confirm rollback. Wait for the result.
3. Only an explicit selection of the matching confirm option on this card authorizes `execute --plan-id ID`. For Cancel, use `cancel --plan-id ID`. Repeat the verified block with the returned plan_id. A text reply, app selection or initial request does not authorize execution. For a missing, closed, expired or ambiguous card, never execute. Cancel if possible and offer a fresh preview or interactive CLI. Lares handles the choice. The script cannot independently verify the click. Plans expire after 10 minutes and work once. A new preview replaces the earlier plan for this account and app pair. After interruption or changes, check status, preview again and ask again.
4. Outside Lares, have the signed-in user run the interactive CLI personally from the extracted scripts directory. Replace APP with openclaw or hermes. Never simulate user input. Run one command at a time.

```bash
python3 migrate.py APP status
python3 migrate.py APP migrate
python3 migrate.py APP rollback
```

Report success only after verified IMPORTED or ROLLED_BACK, with no pending request and a running destination. A status query alone cannot confirm successful cleanup. The old app stays stopped with its data intact to prevent duplicate replies and jobs. To switch back, stop the new app before starting the original. No changes sync back. Rollback restores the prior target and archives imported changes.

On failure give the failed step and suggested action. Preserve both apps, check status and wait for prior operations to exit before retrying a transient error. Stop on REJECTED or a receipt mismatch. Contact support with status and step only.
