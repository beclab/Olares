---
outline: [2, 3]
description: FreshRSS collects articles in a web reader. On Olares, you set separate passwords for the web interface and reader apps during installation.
head:
  - - meta
    - name: keywords
      content: "Olares, FreshRSS, RSS reader, API password"
app_version: "1.0.20"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Subscribe to feeds in FreshRSS

FreshRSS collects articles in a web reader. On Olares, you set separate passwords for the web interface and reader apps during installation.

FreshRSS requires Olares 1.12.7 or later.

## Set up the administrator account

:::warning Back up your feeds and extensions
Before upgrading, back up the `data` and `extensions` directories and leave room for a copy of each. FreshRSS uses the copies after the upgrade. If you roll back, the older version cannot see changes made to those copies.
:::

1. Install **FreshRSS** from Market. Enter an email address and an administrator username.
2. Set a login password (`ADMIN_PASSWORD`) and a different API password (`ADMIN_API_PASSWORD`). Use at least seven characters for each.
3. Open FreshRSS from Launchpad and sign in with your administrator username and login password.

## Add a feed

1. Add a subscription and paste a feed URL. To follow FreshRSS releases, use `https://github.com/FreshRSS/FreshRSS/releases.atom`.
2. Save the subscription and open it to check for articles.

When connecting a reader app, use the API password. The reader must also be able to reach the [Olares entrance](../manual/olares/settings/manage-entrance.md) without an interactive sign-in prompt.

## Learn more

- [Manage feeds in FreshRSS](https://freshrss.github.io/FreshRSS/en/users/02_First_steps.html#add-feeds)
- [Choose a compatible reader and API](https://freshrss.github.io/FreshRSS/en/users/06_Mobile_access.html)
