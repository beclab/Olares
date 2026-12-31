---
outline: [2, 3]
description: Chromium runs on your Olares device. Your local browser displays the remote browser window, so downloads and browsing data belong to the remote session.
head:
  - - meta
    - name: keywords
      content: "Olares, Chromium, browser, homepage, downloads"
app_version: "1.0.18"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Browse from Olares with Chromium

Chromium runs on your Olares device. Your local browser displays the remote browser window, so downloads and browsing data belong to the remote session.

## Set the start page

1. Install Chromium from Market on Olares 1.12.6 or later. To open a particular page on launch, set `CHROME_HOMEPAGE` to a full URL such as `https://example.com/`.
2. Open Chromium from Launchpad. Use the address bar inside the remote window to visit another site.

## Find a download

1. Download a small file in the remote browser. Open its downloads list and choose the option to show the file in its folder.
2. Check the folder in the remote window. This package stores the browser profile in app data and does not mount the Home folder from Olares Files. Copy files you want to keep before removing app data.

## Learn more

- [Manage downloads in a Chromium-based browser](https://support.google.com/chrome/answer/95759)
- [Review the container's browser controls](https://docs.linuxserver.io/images/docker-chromium/)
