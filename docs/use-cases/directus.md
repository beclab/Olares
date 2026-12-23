---
outline: [2, 3]
description: Directus organizes records into collections. You can model the data and add records from the same web interface.
head:
  - - meta
    - name: keywords
      content: "Olares, Directus, data model, collections, permissions"
app_version: "1.0.28"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Create a collection in Directus

Directus organizes records into collections. You can model the data and add records from the same web interface.

## Set the administrator credentials

1. Install Directus from Market on Olares 1.12.7 or later. Replace the `SECRET` placeholder with a long random value from a password manager. Keep it private and stable across restarts.
2. Set an administrator email and a separate login password of at least six characters. Open Directus from Launchpad and sign in with that email and password.

## Create a collection

1. In the data model settings, create a collection named `books`. Keep the generated primary key and add a string field named `title`.
2. Open the collection in the content area. Create and save an item, then open it from the list to see its title.

## Learn more

- [Manage Directus collections](https://directus.com/docs/guides/data-model/collections)
