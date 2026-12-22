---
outline: [2, 3]
description: Ghost serves your public site and its editor on the same domain. Olares protects the admin path with a separate sign-in check. Open /ghost on that domain to manage the publication.
head:
  - - meta
    - name: keywords
      content: "Olares, Ghost, publishing, MySQL, SMTP"
app_version: "1.0.23"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Set up a Ghost publication

Ghost serves your public site and its editor on the same domain. Olares protects the admin path with a separate sign-in check. Open `/ghost` on that domain to manage the publication.

## Create the owner account

1. On Olares 1.12.7 or later, make sure **MySQL** 8.0 or later is running. Install it from Market if needed, then install **Ghost**.
2. Open Ghost from Launchpad and go to `/ghost` on the site. Complete Olares authentication if prompted. Set the site title, owner name, email, and password.
3. Create a draft in the editor and preview it before publishing.

## Enable email verification for staff devices

The Olares package leaves this option off by default. To require verification when staff sign in from a new device, set up mail first.

1. [Configure SMTP in Olares](../manual/configure-smtp.md) and confirm you can receive a test message.
2. In [Ghost's application variables](../manual/olares/settings/manage-app-env.md#edit-an-application-specific-variable), set `STAFF_DEVICE_VERIFICATION` to `true` and save.
3. Keep your current session open and sign in from another browser to check delivery.

## Learn more

- [Write and preview posts in the Ghost editor](https://ghost.org/help/using-the-editor/)
