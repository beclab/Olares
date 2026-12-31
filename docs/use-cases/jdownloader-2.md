---
outline: [2, 3]
description: JDownloader 2 saves downloads to /output by default. In Olares Files, the same folder is Home/Downloads/jdownloader2.
head:
  - - meta
    - name: keywords
      content: "Olares, JDownloader 2, download folder, external storage"
app_version: "1.0.14"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Save JDownloader 2 downloads in Olares Files

JDownloader 2 saves downloads to `/output` by default. In Olares Files, the same folder is `Home/Downloads/jdownloader2`.

JDownloader 2 requires Olares 1.12.7 or later.

## Check the download location

1. Install **JDownloader 2** from Market. Open it from Launchpad.
2. Add a direct link to a small file you have permission to download. In **LinkGrabber**, check the destination and start the download.
3. Once the transfer finishes, look in `Home/Downloads/jdownloader2`, including any subfolder named after the package.

## Choose another folder

1. Open the download settings in JDownloader 2. Choose a folder under `/downloads/home` for Home or `/downloads/external` for external storage.
2. Check the destination of the next package before starting it. Previously added packages can have their own paths.

## Learn more

- [Understand JDownloader 2 container volumes](https://github.com/jlesage/docker-jdownloader-2#data-volumes)
- [Check compatibility with Sonarr and Radarr](arrs.md#why-can-i-not-connect-certain-apps-like-jdownloader-to-my-media-managers)
