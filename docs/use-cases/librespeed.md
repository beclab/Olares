---
outline: [2, 3]
description: LibreSpeed measures the path between your browser and the selected server. Choosing your Olares device measures that connection, which can differ from your internet access speed.
head:
  - - meta
    - name: keywords
      content: "Olares, LibreSpeed, bandwidth, latency, telemetry"
app_version: "1.0.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Measure network speed with LibreSpeed

LibreSpeed measures the path between your browser and the selected server. Choosing your Olares device measures that connection, which can differ from your internet access speed.

## Choose the test mode and history settings

1. Install LibreSpeed from Market on Olares 1.12.7 or later. Keep `MODE` set to `dual` to choose between local and configured remote servers. Choose `standalone` to use only the local server.
2. Decide whether to save results. `TELEMETRY` is enabled by default. Set `PASSWORD` to protect `/results/stats.php` or turn telemetry off. With a blank password, anyone who can reach the history page can view the results.

## Run a test

1. Open LibreSpeed from Launchpad on the device you want to test. Select the local test point if a server list appears.
2. Start the test and wait for download speed, upload speed, and latency. To compare networks, repeat the test against the same server.

## Learn more

- [Explore LibreSpeed test and telemetry options](https://github.com/librespeed/speedtest#features)
