---
outline: [2, 3]
description: Connect an RTSP camera to Frigate NVR on Olares and check live video before setting up detection or recording.
head:
  - - meta
    - name: keywords
      content: "Olares, Frigate NVR, IP camera, RTSP, live view"
app_version: "1.0.15"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Connect a camera to Frigate NVR

Frigate NVR can display a network camera's live stream.

## Add the RTSP stream

Get the RTSP URL from the camera settings or manufacturer. Use a camera account with permission to view the stream.

1. Install **Frigate NVR** from Market on Olares 1.12.6 or later and open it from Launchpad.
2. Open the [configuration editor](https://docs.frigate.video/configuration/config/). For a new setup, replace the sample configuration with the example below. If you already have cameras, add only the `porch` entry under the existing `cameras` key.
3. Replace the URL with your camera's RTSP URL, including its stream path. Keep any embedded credentials private.

   ```yaml
   mqtt:
     enabled: false
   cameras:
     porch:
       ffmpeg:
         inputs:
           - path: "rtsp://camera-host:554/stream"
             roles:
               - detect
       detect:
         enabled: false
   ```

## Check the live video

1. Save the configuration and restart Frigate.
2. Open **Live** and select `porch`. If you don’t see video, check that Olares can reach the camera and that the stream path is correct.

This example uses the `detect` stream for live video with object detection turned off. To keep footage, enable recording separately. In Frigate, `/config` holds the configuration and `/media/frigate` holds media files.

## Learn more

- [Configure recording and retention in Frigate](https://docs.frigate.video/configuration/record/)
