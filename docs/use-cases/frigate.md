---
outline: [2, 3]
description: Connect an RTSP camera to Frigate NVR on Olares and check live video before setting up detection or recording.
head:
  - - meta
    - name: keywords
      content: "Olares, Frigate NVR, IP camera, RTSP, live view"
app_version: "1.0.15"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Connect a camera to Frigate NVR

Frigate NVR can display a network camera's live stream. Get the RTSP URL from the camera settings or manufacturer. Use a camera account with permission to view the stream.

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

4. Save and restart Frigate. Open **Live** and select `porch`. If the picture is missing, check that Olares can reach the camera and that the stream path is correct.

The `detect` role supplies the video feed. Object detection stays off in this example. Olares keeps Frigate's configuration in `/config` and media in `/media/frigate` inside the app. Set up [recording](https://docs.frigate.video/configuration/record/) separately if you want to keep footage.
