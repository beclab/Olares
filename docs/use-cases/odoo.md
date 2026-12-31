---
outline: [2, 3]
description: Olares prepares a PostgreSQL database and initializes Odoo's base module. You can sign in and choose the tools your team needs.
head:
  - - meta
    - name: keywords
      content: "Olares, Odoo, business apps, administrator, SMTP"
app_version: "1.0.22"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Activate your first Odoo app

Olares prepares a PostgreSQL database and initializes Odoo's base module. You can sign in and choose the tools your team needs.

## Secure the initial account

1. Install Odoo from Market on Olares 1.12.6 or later. Open Odoo from Launchpad and sign in with the initial administrator credentials in the [Odoo listing](https://www.olares.com/market/app/market.olares/odoo).
2. Change the administrator password in your account security settings. Update the administrator's login and email in the user settings, then sign in again with the new credentials.

## Activate a business app

1. Open **Apps** and find a module such as CRM. Review any dependencies and activate the module.
2. Open the app menu and select CRM to view its sales pipeline.

For outgoing mail, [configure SMTP in Olares](../manual/configure-smtp.md). Port `587` uses STARTTLS automatically. If your provider requires implicit TLS on port `465`, configure an [outgoing mail server in Odoo](https://www.odoo.com/documentation/18.0/applications/general/email_communication/email_servers_outbound.html) with SSL/TLS.

## Learn more

- [Activate and manage Odoo apps](https://www.odoo.com/documentation/18.0/applications/general/apps_modules.html)
