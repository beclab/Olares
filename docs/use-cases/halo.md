---
outline: [2, 3]
description: Halo serves your blog and its management console on one Olares domain. Visitors can read published posts at the public site address.
head:
  - - meta
    - name: keywords
      content: "Olares, Halo, blog, admin console, email notifications"
app_version: "1.1.32"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Set up a Halo blog

Halo serves your blog and its management console on one Olares domain. Visitors can read published posts at the public site address.

## Initialize the site

1. Install Halo from Market on Olares 1.12.7 or later. Open it from Launchpad and complete Olares authentication for `/system/setup` if prompted.
2. Check that the external URL matches the full HTTPS address visitors will use, without the setup path. Set the site title and create an administrator account with your email address.
3. Open `/console` on the same domain and sign in with that account.

## Preview a post

1. Create a post, enter a title and body, and save a draft.
2. Preview the draft and check the page layout. Publish when you're ready for visitors to read it.

For comment notifications, enable email in Halo's notification settings and enter your provider's SMTP details there. This package does not import Olares SMTP settings.

## Learn more

- [Write your first post in Halo](https://docs.halo.run/guide/first-post)
- [Configure site notifications](https://docs.halo.run/guide/use/settings)
