---
outline: [2, 3]
description: Create a calendar or address book on Olares with Radicale and connect DAVx⁵ on Android over LarePass VPN.
head:
  - - meta
    - name: keywords
      content: "Olares, Radicale, CalDAV, CardDAV, calendar sync"
app_version: "1.0.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Sync calendars and contacts with Radicale

Radicale supports CalDAV for calendars and CardDAV for contacts. [DAVx⁵](https://radicale.org/v3.html#davx⁵) can discover both collections at the same server address.

:::warning Check access before adding data
The default Market installation accepts arbitrary usernames and passwords. The username selects a collection space. A password alone won't protect it. Only use this setup if you trust everyone who can reach the entrance. Keep the entrance off the public internet.
:::

Radicale requires Olares 1.12.7 or later.

## Create a collection

:::info Check sync after upgrading
Leave room for a copy of your calendars and address books. After upgrading, check that your clients can still edit and sync collections before deleting any `*.old-owner-backup` directories.
:::

1. Install **Radicale** from Market and open it from Launchpad.
2. Choose a username and a password used only for this test. Sign in and create a calendar or address book named `Test`.
3. In **Settings** > **Applications** > **Radicale**, select the **Radicale** entrance. Copy its HTTPS **Endpoint**.

## Connect an Android phone

1. Enable [LarePass VPN](../manual/larepass/private-network.md) on the phone. For background sync, the entrance needs to allow the client through without a browser sign-in. Review the [entrance access policy](../manual/olares/settings/manage-entrance.md). If the access scope is appropriate, set the authentication level to **Internal**.
2. In DAVx⁵, add an account using the base URL and username. Enter the endpoint and the same Radicale credentials. Select `Test` for synchronization.
3. Create a test event or contact in that collection on your phone. Sync a second client with the same account and check for the item. Edit it there and sync again on the phone.

## Learn more

- [Connect other calendar and contact apps to Radicale](https://radicale.org/v3.html#supported-clients)
- [Understand Radicale access rights](https://radicale.org/v3.html#authorization-and-rights)
