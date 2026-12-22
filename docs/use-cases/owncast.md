---
outline: [2, 3]
description: Configure Owncast on Olares, protect your stream key, and send a test broadcast from OBS Studio over your local network.
head:
  - - meta
    - name: keywords
      content: "Olares, Owncast, RTMP, OBS Studio, live streaming"
app_version: "1.0.24"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Stream from OBS Studio to Owncast

Open **Owncast** from Launchpad to watch your channel. You manage the channel at `/admin` and send video from OBS Studio over RTMP.

## Secure the channel

1. Install **Owncast** from Market on Olares 1.12.7 or later. Open it and append `/admin` to the site address.
2. On a fresh installation, sign in with `admin` and `abc123`. In the [Owncast admin dashboard](https://owncast.online/docs/installation/), change the administrator password and set a separate, unique stream key.
3. In Olares **Settings** > **Applications** > **Owncast**, select the **Owncast** entrance. Copy just the hostname from **Endpoint**, excluding `https://` and any path.

## Test the stream

1. On a computer on the same LAN, open OBS Studio. In **Settings** > **Stream**, set **Service** to **Custom**.
2. For **Server**, enter `rtmp://<owncast-host>:1935/live` using the hostname you copied. Paste the new key into **Stream Key** and apply the settings.
3. Choose a test image as the source. Anyone with access to the channel can see the broadcast. Click **Start Streaming**.
4. Open the channel in Launchpad and check for the image. Click **Stop Streaming** in OBS when you're done.

If OBS can't connect, check that the hostname resolves locally and TCP port `1935` is reachable from the computer.

## Learn more

- [Connect broadcasting software to Owncast](https://owncast.online/docs/broadcasting/#pointing-your-software-to-owncast)
