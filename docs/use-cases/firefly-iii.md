---
outline: [2, 3]
description: Firefly III groups your transactions by account and category. You can start with a manual entry without connecting a bank.
head:
  - - meta
    - name: keywords
      content: "Olares, Firefly III, personal finance, transactions"
app_version: "1.0.25"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Record an expense in Firefly III

Firefly III groups your transactions by account and category. You can start with a manual entry without connecting a bank.

Firefly III requires Olares 1.12.7 or later.

## Set up your account

1. Install Firefly III from Market. The optional `SITE_OWNER` field sets the site contact email. Keep `USE_SYSTEM_SMTP_SETTINGS` enabled to use [Olares mail settings](../manual/configure-smtp.md).
2. Open Firefly III from Launchpad and register your login email and password. Choose the currency you use for tracking expenses.

## Add a transaction

1. Create an asset account, such as cash, and enter the opening balance and date.
2. Create a withdrawal. Select the asset account as the source, enter the payee, amount, and date, then save.
3. Open the account ledger to review the entry and the updated balance.

## Learn more

- [Manage accounts in Firefly III](https://docs.firefly-iii.org/how-to/firefly-iii/finances/accounts/)
- [Record different transaction types](https://docs.firefly-iii.org/how-to/firefly-iii/finances/transactions/)
- [Recover Firefly III if it fails to start after an upgrade](https://github.com/beclab/apps/blob/main/fireflyiii/RECOVERY.md)
