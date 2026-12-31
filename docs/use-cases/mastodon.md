---
outline: [2, 3]
description: Set up storage and outgoing mail for Mastodon on Olares, then sign in as the instance owner and check your account domain.
head:
  - - meta
    - name: keywords
      content: "Olares, Mastodon, MinIO, SMTP, instance domain"
app_version: "1.0.33"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Set up a Mastodon instance on Olares

Your Mastodon address includes the instance domain. Olares uses the Mastodon web entrance hostname for this domain. [Changing it after setup](https://docs.joinmastodon.org/admin/config/#local_domain) can break account identities and federation.

Mastodon requires Olares 1.12.7 or later.

## Prepare storage and email

:::warning Stop Mastodon before upgrading
Stop Mastodon before upgrading. Leave room for a second copy of local media and Redis data. After the upgrade, Mastodon writes to the new directories and keeps the originals.
:::

1. Check that **MinIO** is installed for media storage. Ask your Olares administrator to install it from Market if needed.
2. [Configure outgoing mail](/manual/configure-smtp) for your Olares account. Mastodon uses these SMTP settings for confirmation and password reset emails.

## Sign in as the owner

1. Install **Mastodon** from Market. Set `USER_EMAIL` to an email address you control and choose a strong `USER_PASSWORD`.
2. Open Mastodon from Launchpad and sign in with the email address and password you set. The app creates the `mastodon` account with the **Owner** role during initial setup.
3. Open your profile. Check that the domain in `@mastodon@<instance-domain>` matches the Mastodon entrance in **Settings** > **Applications** > **Mastodon**. Confirm that you can open **Preferences** > **Administration**.

Before inviting others, check who can reach the [Olares entrance](../manual/olares/settings/manage-entrance.md). A successful local sign-in only confirms access to your own instance.

## Learn more

- [Add server information to a new Mastodon instance](https://docs.joinmastodon.org/admin/setup/#info)
