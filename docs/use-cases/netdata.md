---
outline: [2, 3]
description: Netdata reads system metrics on the Olares host. You can compare a spike in CPU or memory usage with alerts from the same period.
head:
  - - meta
    - name: keywords
      content: "Olares, Netdata, monitoring, alerts, SMTP"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Check resource usage and alerts in Netdata

Netdata reads system metrics on the Olares host. You can compare a spike in CPU or memory usage with alerts from the same period.

## Find a change in resource usage

1. Install Netdata from Market on Olares 1.12.7 or later. Open the local dashboard from Launchpad.
2. Open the CPU and memory charts. Select a time range that includes the slowdown. On a new installation, wait for samples to appear.

## Investigate an alert

1. Open the alerts view. Select an active alert or a past event in the same time range.
2. Check the metric, threshold, and event time. Open the associated chart to see whether the value has returned to normal.

## Plan email notifications

:::warning SMTP transport
The Olares package uses `msmtp` with TLS disabled. Avoid sending credentials over an unencrypted connection. Use the dashboard if your mail service requires TLS or you don't have a protected mail relay.
:::

The package reads the SMTP server and sender from [Olares mail settings](../manual/configure-smtp.md). The recipient is a separate Netdata setting. On a compatible relay, follow [Netdata's email configuration and test procedure](https://learn.netdata.cloud/docs/alerts-&-notifications/notifications/agent-dispatched-notifications/email) to set `DEFAULT_RECIPIENT_EMAIL` in `health_alarm_notify.conf` and send a test notification from the Netdata container. Confirm delivery in the intended inbox.

## Learn more

- [Explore Netdata charts](https://learn.netdata.cloud/docs/dashboards-and-charts/charts)
