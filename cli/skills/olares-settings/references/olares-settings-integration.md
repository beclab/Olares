# settings integration

> **Prerequisite:** Read [`../../olares-shared/SKILL.md`](../../olares-shared/SKILL.md) and the parent [`../SKILL.md`](../SKILL.md) first.
> **Flags & examples:** `olares-cli settings integration accounts --help` and `olares-cli settings integration <group> <verb> --help`.

List external integration accounts, add S3 or Tencent COS accounts, and remove existing integrations. Manage Google Drive, Dropbox, Olares Space, and NFT cloud binding in Olares Settings > Integration.

## What's covered by the CLI

| Account type | CLI verb | Why |
|---|---|---|
| AWS S3 (or S3-compatible endpoint) | `accounts add awss3` | Direct credentials — no OAuth |
| Tencent COS | `accounts add tencent` | Direct credentials — no OAuth |
| Google Drive | (SPA only) | OAuth-bound browser session |
| Dropbox | (SPA only) | OAuth-bound browser session |
| Olares Space / NFT cloud binding | (SPA only) | Browser- and wallet-bound by design |

> **OAuth and wallet flows stay in the SPA.** The access tokens they produce are scoped to a browser session and have no useful one-shot CLI capture. If the user asks to add Google Drive / Dropbox / Olares Space / NFT integrations via CLI, direct them to the Settings → Integration page in the SPA.

## Sub-tree

| Verb | Floor | Notes |
|---|---|---|
| `accounts list` | normal | `accountMini` shape (no `raw_data`) |
| `accounts list-by-type <type>` | normal | Filter by account type |
| `accounts add awss3 [flags]` | normal | AWS S3 / S3-compatible |
| `accounts add tencent [flags]` | normal | Tencent COS |
| `accounts delete <type> [name]` | normal | `name` optional for single-tenant types |
| `credentials list [--kind] [--site]` | owner | Accounts and site cookies with their ids, never secret values |
| `credentials delete <id>` | owner | One account, or one cookie account of a site |
| `credentials set-default <id>` | owner | The cookie account used when a service names none |
| `credentials set-readers <id> [--only <service>]... [--none]` | owner | Which services may read one cookie account |
| `grants list` | owner | What each system service may read |
| `grants set <service> (--scope <scope>... \| --none)` | owner | Replaces the service's scopes |
| `grants reset <service>` | owner | Restores everything the service is allowed to read |

## Accounts, cookies and grants

- Needs an Olares release with the credential center. On an older one these verbs fail with 404; use `accounts` instead.
- `grants set` replaces the whole list. Run `grants list` first and pass every scope that should stay.
- Scopes: `provider:<name>`, `credential:<id>`, `cookie:*`, `cookie:<site>`. For a site with several cookie accounts, `credential:<id>` picks the one the service uses.
- Turning a service off breaks the feature behind it: cloud drives in Files, cloud drive search, backups, downloads that need a login, or changing how Olares is reached from the internet. Tell the user which one before running `--none`.
- A `needs_reauth` status means the user must add the account again in LarePass.
- Importing cookies stays in Settings and the browser extension.

## `accounts add awss3`

```bash
olares-cli settings integration accounts add awss3 \
  --access-key-id     "$AWS_ACCESS_KEY_ID" \
  --access-key-secret "$AWS_SECRET_ACCESS_KEY" \
  --endpoint          "https://s3.amazonaws.com" \
  --bucket            "my-bucket"
```

- `--bucket` is **optional** — omit for "any bucket the credentials can reach"; provide for "scope to this bucket".
- `--endpoint` accepts any S3-compatible endpoint (MinIO, Backblaze B2 via S3 API, etc.) — not just AWS.

## `accounts add tencent`

```bash
olares-cli settings integration accounts add tencent \
  --access-key-id     "$TENCENT_SECRET_ID" \
  --access-key-secret "$TENCENT_SECRET_KEY" \
  --endpoint          "https://cos.ap-shanghai.myqcloud.com"
```

- Region is encoded in the endpoint URL — e.g. `cos.ap-beijing.myqcloud.com`, `cos.ap-shanghai.myqcloud.com`.
- Tencent COS is **single-tenant**: no `--bucket` flag, no `<name>` argument on add. There is at most one Tencent account per profile.

## `accounts delete` — name handling

```bash
# Multi-tenant types (S3, Drive, Dropbox) — need a name.
olares-cli settings integration accounts delete awss3 my-bucket

# Single-tenant types (Tencent, Space, NFT) — name omitted.
olares-cli settings integration accounts delete tencent
```

The store key is composed as `integration-account:<type>:<name>` (or `integration-account:<type>` when no name is supplied), matching the SPA's `getStoreKey`.

## Secret handling — agent rules

**The single most important rule in this sub-tree: NEVER paste secret-key values into the agent transcript.**

- **Always recommend env vars or stdin pipes**: `--access-key-secret "$AWS_SECRET_ACCESS_KEY"`.
- Bash history retention is the user's responsibility, but the agent's default phrasing should make it easy to keep secrets out of the transcript / scrollback.
- For the agent's own suggestions: write `--access-key-secret "$AWS_SECRET_ACCESS_KEY"` (placeholder), NOT `--access-key-secret "AKIA..."` (real-looking).

## Agent best practices

- For "add my S3 credentials" → prompt the user to **set the secret in an env var FIRST**, then construct the command using `"$VAR"` interpolation.
- For "show me my integration accounts" → `accounts list` shows account names, types, and availability.
- For "delete my old S3 account" → `accounts list-by-type awss3` first to confirm the right name, then `accounts delete awss3 <name>`.
- If the user asks for Google Drive / Dropbox / Olares Space / NFT cloud binding, **redirect to the SPA** — explain that OAuth tokens are browser-scoped and can't be captured by one-shot CLI calls.

## Common errors

| Symptom | Cause | Fix |
|---|---|---|
| `account 'X' of type '<type>' not found` | Wrong name / never added | `accounts list-by-type <type>` to enumerate |
| `missing required flag: --access-key-id` (or `--access-key-secret` / `--endpoint`) | Mandatory flag omitted | Provide all three for S3 / Tencent |
| `account already exists` | Single-tenant type (Tencent / Space) already has one | `accounts delete <type>` first, then add |
| Secret value shows up in shell history | The user (or agent) embedded the secret on the command line directly | Re-issue from env var; clear shell history manually |
