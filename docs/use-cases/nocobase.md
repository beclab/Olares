---
outline: [2, 3]
description: NocoBase separates the structure of your data from the pages people use to edit it. Start with a collection and a table block.
head:
  - - meta
    - name: keywords
      content: "Olares, NocoBase, collections, table block"
app_version: "1.0.19"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Display records in NocoBase

NocoBase separates the structure of your data from the pages people use to edit it. Start with a collection and a table block.

NocoBase requires Olares 1.12.7 or later.

## Secure the administrator account

:::info Disk space for upgrades
If the upgrade needs to copy your files, check any symbolic links first. Leave enough space for one full copy plus 10% of its size and another 64 MiB.
:::

1. Install NocoBase from Market. Open the app from Launchpad and sign in with the initial credentials in the [NocoBase listing](https://www.olares.com/market/app/market.olares/nocobase).
2. Change the default administrator email and password before inviting users.

## Show data on a page

1. Open the main data source, create a collection for projects, and add a text field for the project name.
2. In the interface designer, add a page and a table block. Select the project collection and display its name field.
3. Enable the action for adding records, include the name field in its form, and save a project. Check that it appears in the table.

## Learn more

- [Manage NocoBase data sources](https://nocode.docs.nocobase.com/data-sources)
