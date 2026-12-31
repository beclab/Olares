---
outline: [2, 3]
description: Subscribe to a topic on your Olares ntfy server from Android and send a test notification from the web app.
head:
  - - meta
    - name: keywords
      content: "Olares, ntfy, push notifications, topics"
app_version: "1.0.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Receive notifications from ntfy on Olares

ntfy delivers messages to everyone subscribed to a topic on the same server. Choose a long, random topic name and keep it private. Anyone who can reach this server and knows the topic may be able to read or send messages.

ntfy requires Olares 1.12.7 or later.

## Get the ntfy server address

:::warning Pause publishers before upgrading
Resume ntfy if paused, then pause all publishers until the upgrade finishes. Leave room for a second copy of the database and unexpired attachments. If the upgrade stops, keep publishers paused while you retry.
:::

1. Install **ntfy** from Market.
2. In **Settings** > **Applications** > **ntfy**, open the entrance and copy the HTTPS **Endpoint**.
3. On your Android phone, enable [LarePass VPN](../manual/larepass/private-network.md) and allow notifications for the [ntfy app](https://docs.ntfy.sh/subscribe/phone/).

## Subscribe and send a message

1. In the Android app, add a subscription. Enter your topic, choose the option to use another server, and paste the endpoint as the server URL. Leave the topic out of this URL.
2. Open ntfy from Launchpad. In the [web app](https://docs.ntfy.sh/subscribe/web/), subscribe to the same topic and open it.
3. Send a short test message. Check for it in the Android app.

If only the browser receives the message, compare the server hostname and topic on both devices. The phone may still be using the default `ntfy.sh` server.

## Learn more

- [Publish messages to ntfy from scripts and apps](https://docs.ntfy.sh/publish/)
