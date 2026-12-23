---
outline: [2, 3]
description: Cloudreve manages files through its own web interface. The default upload folder uses Olares app data, separate from Home in Files.
head:
  - - meta
    - name: keywords
      content: "Olares, Cloudreve, administrator, uploads, local storage"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Set up Cloudreve file storage

Cloudreve manages files through its own web interface. The default upload folder uses Olares app data, separate from Home in Files.

## Sign in as the first administrator

1. Install **Cloudreve** from Market on Olares 1.12.6 or later. Open it from Launchpad.
2. Save the administrator account and password generated on first startup. Sign in with those credentials and change the initial password.

The initial password appears only on first startup. If you missed it, check the Cloudreve container's [startup logs](../manual/olares/controlhub/manage-container.md#export-container-logs-for-troubleshooting) in Control Hub while they're still available. Keep these logs private.

## Verify an upload

1. Create a folder in Cloudreve and upload a small document from your computer.
2. Refresh the page, open the folder, and download the file. To change where future uploads go, configure a storage policy in Cloudreve.

## Learn more

- [Configure local storage in Cloudreve](https://docs.cloudreve.org/en/usage/storage/local)
