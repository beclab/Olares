---
outline: [2, 3]
description: Uptime Kuma checks websites from your Olares device. Choose an address that the application can reach without using your browser session.
head:
  - - meta
    - name: keywords
      content: "Olares, Uptime Kuma, uptime, HTTP, notifications"
app_version: "1.0.12"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Monitor a website with Uptime Kuma

Uptime Kuma checks websites from your Olares device. Choose an address that the application can reach without using your browser session.

## Add a monitor

1. Install Uptime Kuma from Market on Olares 1.12.6 or later. Open it from Launchpad and create an administrator account.
2. Add an HTTP(S) monitor. Enter a name and the full HTTPS URL of a page you manage. Keep the default interval for the first check and save.

## Check what the monitor sees

1. Open the monitor and review its first status and response time. A sign-in page can return a successful HTTP status even when the requested content is unavailable.
2. To check actual content, choose the HTTP(S) keyword monitor and enter a phrase unique to the target page. If you need alerts, configure a notification channel, test it, and attach it to the monitor.

## Learn more

- [Compare Uptime Kuma monitor and notification types](https://github.com/louislam/uptime-kuma#-features)
