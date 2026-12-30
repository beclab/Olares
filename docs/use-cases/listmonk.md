---
outline: [2, 3]
description: Listmonk manages subscribers, lists, and campaigns. Set up mail delivery in Listmonk before preparing your first campaign.
head:
  - - meta
    - name: keywords
      content: "Olares, Listmonk, newsletter, SMTP, campaigns"
app_version: "1.0.21"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Prepare a newsletter in Listmonk

Listmonk manages subscribers, lists, and campaigns. Set up mail delivery in Listmonk before preparing your first campaign.

## Set up mail delivery

:::details Before you upgrade
Before upgrading, leave room for a copy of the affected files. If Listmonk fails to start after the upgrade, keep it installed and follow the [recovery guide](https://github.com/beclab/apps/blob/main/listmonk/RECOVERY.md).
:::

1. Install Listmonk from Market on Olares 1.12.7 or later. Open the application from Launchpad and follow the first-run prompts to create the administrator login.
2. Open the SMTP settings in Listmonk. This package does not import the Olares SMTP variables. Enter the server, port, encryption method, username, and password supplied by your mail provider.
3. Set a sender address allowed by your provider. Save the settings and send a test email to yourself.

## Preview a campaign

1. Create a private list and add your own email address as a subscriber.
2. Create a draft campaign for that list. Preview the message and check the sender, subject, and target list before scheduling delivery.

## Learn more

- [Understand lists and campaigns in listmonk](https://listmonk.app/docs/concepts/)
- [Configure SMTP delivery](https://listmonk.app/docs/configuration/#smtp)
