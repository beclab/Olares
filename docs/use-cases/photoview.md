---
outline: [2, 3]
description: Photoview indexes photos in place. It sees the Home folder in Olares Files as /data, so you can scan existing pictures without uploading another copy.
head:
  - - meta
    - name: keywords
      content: "Olares, Photoview, photo path, albums, scan"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Scan your photos with Photoview

Photoview indexes photos in place. It sees the Home folder in Olares Files as `/data`, so you can scan existing pictures without uploading another copy.

## Set the photo path

1. Install **Photoview** from Market on Olares 1.12.7 or later. In Files, locate the folder you want to scan, such as `Home/Pictures/Trips`.
2. Open Photoview from Launchpad. In the setup wizard, choose an administrator username and password.
3. For the photo path, replace `Home` with `/data`. For this example, enter `/data/Pictures/Trips`. The `/photos` path in the upstream Docker example points to a separate directory on Olares.

## Check the first scan

1. Complete setup. Under **Settings**, click **Scan All** to start a scan.
2. Open an album and check for a familiar photo. If the album is empty, compare the path and capitalization with the folder in Files.

## Learn more

- [Use the Photoview setup wizard](https://photoview.github.io/en/docs/getting-started/#setup-wizard)
