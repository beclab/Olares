---
name: olares-agent-migration
description: Move legacy OpenClaw or Hermes Agent data to a separately installed Olares app, check migration status or roll back. Use for 龙虾迁移、迁移旧版 OpenClaw、Hermes 数据导入、迁移回退. Only the original installation pair is supported.
---

# Transfer an Olares agent profile

Use only the bundled Python 3 script in the scripts directory next to this file. Never copy files by hand or use cluster access. Use the signed-in user's olares-cli. Never ask for credentials.

- openclaw selects clawdbot → openclaw. hermes selects hermesagent → hermesagent2.
- If the pair or intent is unclear, ask. For read-only checks run `python3 scripts/migrate.py APP status`.
- For migration, require an explicit request confirming backup, downtime and replacement of the destination profile. Explain that this does not merge histories, stops both apps and leaves the old app stopped. If already confirmed in the prompt, proceed without asking again.
- For rollback require explicit permission to stop and restore the destination. The imported profile is archived. Never restart the original while the new app is running.
- Change to the directory containing this SKILL.md or use an absolute script path. Replace APP with openclaw or hermes. Run exactly one command with a long timeout (up to 20 minutes).

```bash
python3 scripts/migrate.py APP migrate --confirm
python3 scripts/migrate.py APP rollback --confirm
```

Only report success on exit 0 and final IMPORTED or ROLLED_BACK. An unchanged result means no second copy. On timeout check status before retrying the same operation. Never issue parallel commands. Leave failures intact and report the status without disclosing personal data. Review migration/result.json, history, credentials, channels, jobs and custom skills before use. Compatible automations can start immediately.
