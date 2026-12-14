---
outline: [2, 3]
description: Run Whisper-WebUI on Olares for speech-to-text, recording, subtitles, translation, and vocal separation across 96 languages.
head:
  - - meta
    - name: keywords
      content: Olares, Whisper-WebUI, speech to text, transcription, subtitles, AI, self-hosted, vocal separation
app_version: "1.1.24"
doc_version: "1.2"
doc_updated: "2026-12-14"
---

# Transcribe audio and video with Whisper-WebUI

Use Whisper-WebUI on Olares to turn audio and video into transcripts or timed subtitles. You can upload a file, paste a YouTube link, or record directly in your browser.

## Learning objectives

- [Install and set up Whisper-WebUI](#install-and-set-up-whisper-webui).
- [Transcribe audio and video](#transcribe-audio-and-video) and [label different speakers](#identify-speakers-in-multi-speaker-audio).
- [Translate existing subtitles](#translate-subtitles) or [separate vocals from background music](#separate-vocals-from-background-music).
- [Check model downloads](#check-downloaded-models) if a model takes longer than expected to load.

## Prerequisites

Whisper-WebUI V3 downloads both models below during initialization, even if you don’t use speaker diarization.

1. Sign in to Hugging Face with the account you’ll use for the token and accept the terms for both models.
   - [pyannote/speaker-diarization-3.1](https://huggingface.co/pyannote/speaker-diarization-3.1)
   - [pyannote/segmentation-3.0](https://huggingface.co/pyannote/segmentation-3.0)
2. <!--@include: ../reusables/hugging-face-token.md#system-token-prerequisite-->

## Install and set up Whisper-WebUI

1. Open Market and search for "Whisper-WebUI".

   ![Whisper-WebUI in Market](/images/manual/use-cases/whisper-webui.png#bordered){width=80%}

2. Click **Get** if it appears, then click **Install** and wait for installation to complete.

3. Open **Whisper WebUI** from Launchpad.

   During initialization, Whisper-WebUI automatically downloads the default transcription model (`large-v2`) and both pyannote models.

Once the **File** tab appears, you’re ready to [transcribe a local file](#transcribe-local-files).

![Whisper-WebUI transcription tabs](/images/manual/use-cases/whisper-webui-interface.png#bordered)

If the **Status** page shows **Failed** during initialization, [check the download error](#resolve-a-gated-model-error-on-startup).

## Transcribe audio and video

For your first transcript, use `large-v2` and **Automatic Detection**. Choose **TXT** for plain text or **SRT** for subtitles with timestamps.

### Transcribe local files

1. On the **File** tab, upload an audio or video file up to 500 MB.
2. Select a [model](#choose-a-transcription-model), **Language**, and [file format](#choose-an-output-format). For short clips, selecting the language yourself can improve accuracy.
3. If needed, [adjust the transcription filters](#optional-transcription-filters) before you start.
4. Click **GENERATE SUBTITLE FILE** and download the result below the transcript.

![File transcription result](/images/manual/use-cases/whisper-webui-file-result.png#bordered){width=90%}

### Transcribe YouTube videos

1. Open the **Youtube** tab and paste the video URL. When available, Whisper-WebUI shows the thumbnail, title, and description.

   ![YouTube URL input](/images/manual/use-cases/whisper-webui-youtube-input.png#bordered){width=90%}

2. Choose the **Model**, **Language**, and **File Format**. You can also [adjust the transcription filters](#optional-transcription-filters).
3. Click **GENERATE SUBTITLE FILE**.

![YouTube transcription result](/images/manual/use-cases/whisper-webui-youtube-result.png#bordered){width=90%}

If Whisper-WebUI cannot access the video, check your network connection. YouTube may also block automated downloads.

### Record and transcribe with a microphone {#record-and-transcribe-with-microphone}

1. Open the **Mic** tab and allow microphone access in your browser. Recording requires HTTPS or localhost.
2. Click the record button. You can pause and resume as needed.

   ![Recording from the microphone](/images/manual/use-cases/whisper-webui-mic-recording.png#bordered){width=90%}

3. Click **Stop**, then preview or trim the recording.

   ![Previewing a microphone recording](/images/manual/use-cases/whisper-webui-mic-recorded.png#bordered){width=90%}

4. Choose the **Model**, **Language**, and **File Format**. You can also [adjust the transcription filters](#optional-transcription-filters).
5. Click **GENERATE SUBTITLE FILE**.

### Find your files

Download the result from the tab you used. If you have access to the app’s data in Files, open **Application** > **Data** and look for the `outputs` folder under `whisperwebuiv3`. In [Whisper Terminal](#check-downloaded-models), the same folder is `/Whisper-WebUI/outputs`.

## Transcription settings {#understand-the-basics}

### Choose an output format

When using the transcription tabs, choose the output format based on how you plan to use the result.

| Format | Best for |
|:--|:--|
| SRT | Standard subtitle files for video players and editors. |
| WebVTT | Web video subtitles and browser-based playback. |
| TXT | Plain text transcripts without timestamps. |
| LRC | Synchronized lyrics for music players and audio applications. |

### Choose a transcription model

Whisper-WebUI downloads `large-v2` during initialization. When you select a different model for the first time, allow time for it to download.

| Need | Recommended model | Notes |
| :--- | :--- | :--- |
| Faster processing | `small` or `medium` | Use when large models are too slow. Accuracy may be lower. |
| Lowest resource usage | `tiny` or `base` | Use only for quick tests or simple audio. Accuracy is limited. |
| Higher accuracy | `large-v3` | Better for complex, noisy, or non-English audio, but uses more resources. |
| Faster large-model transcription | `large-v3-turbo` | Faster than `large-v3`, with some accuracy tradeoff. |
| English-only audio | Models ending in `.en` | Use only when the source audio is English. |

### Optional transcription filters

On the **File**, **Youtube**, or **Mic** tab, expand the relevant panel before you click **GENERATE SUBTITLE FILE**.

#### Remove background music before transcription

If music makes speech hard to hear, expand **Background Music Remover Filter** and check **Enable Background Music Remover Filter**. Keep the default model and segment size to start.

Whisper-WebUI transcribes the isolated vocal track. To save the two tracks separately, use [BGM Separation](#separate-vocals-from-background-music).

#### Detect speech segments with VAD

Voice activity detection (VAD) skips silent parts of a recording. Expand **Voice Detection Filter** and check **Enable Silero VAD Filter**.

If **Batched Inference (WhisperX-style)** is on, Whisper-WebUI handles speech detection automatically. Turn it off to use your own VAD settings.

#### Identify speakers in multi-speaker audio

For interviews and meetings, use speaker diarization to label each speaker’s turns in the transcript.

1. Expand **Diarization** and check **Enable Diarization**.
2. If the [system token](#prerequisites) is configured, leave **HuggingFace Token** blank.
3. Click **GENERATE SUBTITLE FILE**.

Look for labels such as `SPEAKER_00` and `SPEAKER_01`. If labels are missing or everyone has the same label, [check the diarization settings](#why-does-speaker-diarization-fail).

## Use standalone tools

### Translate subtitles

Open **T2T Translation** and upload an existing subtitle file. Choose **NLLB** for local translation or **DeepL API** if you have a DeepL API key.

<Tabs>
<template #Translate-with-NLLB>

Whisper-WebUI downloads the selected NLLB model on first use. This can take several minutes.

1. Under **NLLB**, select a translation model.

   ![NLLB translation model](/images/manual/use-cases/whisper-webui-t2t-model.png#bordered){width=90%}

2. Set the **Source Language** and **Target Language**.
3. Click **TRANSLATE SUBTITLE FILE**.

</template>

<template #Translate-with-DeepL-API>

1. Under **DeepL API**, enter your **DeepL API key**.
2. If you subscribe to DeepL Pro, check **Pro account**.
3. Set the **Source Language** and **Target Language**.
4. Click **TRANSLATE SUBTITLE FILE**.

</template>

</Tabs>

Preview the translated subtitles and download the file.

### Separate vocals from background music

Use the **BGM Separation** tab to split an audio file into separate vocal and instrumental tracks. This standalone tool does not transcribe the result.

1. Click the **BGM Separation** tab.
2. Upload the audio file you want to process.
3. Under **Device**, select a processing device based on your hardware.
4. Under **Model**, select a separation model.
5. Click **SEPARATE BACKGROUND MUSIC**.

![BGM separation result](/images/manual/use-cases/whisper-webui-bgm-result.png#bordered){width=90%}

Preview and download each track. In the [outputs folder](#find-your-files), look for `UVR/instrumental` and `UVR/vocals`.

## Manage model downloads in Whisper Terminal {#advanced-manage-model-downloads-from-terminal}

### Check downloaded models

Open **Whisper Terminal** from Launchpad and run the following command to list model folders and links.

```bash
find /Whisper-WebUI/models -maxdepth 3 \( -type d -o -type l \)
```

Some entries are symbolic links to the shared cache. A directory or link alone does not confirm that a download finished.

To check specific model folders:

```bash
# Whisper transcription models
ls -la /Whisper-WebUI/models/Whisper/faster-whisper/

# NLLB translation models
ls -la /Whisper-WebUI/models/NLLB/

# UVR background music separation models
ls -la /Whisper-WebUI/models/UVR/MDX_Net_Models/

# Speaker diarization models
ls -la /Whisper-WebUI/models/Diarization/
```

### Manually download models

If an automatic download times out, open **Whisper Terminal**. For a gated model, [request access](../manual/olares/market/hugging-face-access.md#get-access-to-a-gated-model) first. Run `hf auth whoami` to check which account the terminal uses. If you’re signed out or see a different account, ask the administrator to check the [system token](#prerequisites). The environment variable `HF_TOKEN` takes precedence over credentials saved by `hf auth login`.

Run this command to download the public `large-v3` model. For another faster-whisper model, replace the repository name.

```bash
hf download Systran/faster-whisper-large-v3 \
  --cache-dir /Whisper-WebUI/models/Whisper/faster-whisper
```

After the download completes, refresh Whisper-WebUI and select the model from the model list.

## FAQs

### Resolve a gated model error on startup

On **Status**, check **Diagnostics** > **Last error**. A `HuggingFace repository is gated` error can refer to either pyannote model even when the page shows `Systran/faster-whisper-large-v2`. Whisper-WebUI downloads all three models during initialization.

1. Ask the administrator to confirm that the account used for the system token has access to [both pyannote models](#prerequisites).
2. Check that the token in `OLARES_SYSTEM_HUGGINGFACE_TOKEN` can read both repositories. If needed, [configure a read token](../manual/olares/market/hugging-face-access.md#create-a-read-token) from that account.
3. Return to **Status** and click **Retry**.

If the download timed out, check your network connection and click **Retry**.

### Why does speaker diarization fail?

| What you see | What to try |
| --- | --- |
| Transcription works only when diarization is off. | Check the app logs. For `repository is gated`, [verify model access](#prerequisites). For a cache write error, ask the administrator to check permissions on the directory named in the error. |
| The transcript has no speaker labels. | In **Diarization**, check **Enable Diarization** and transcribe again. |
| Several speakers share one subtitle and one label. | Try turning off **Batched Inference (WhisperX-style)** and **Segment Merging**. Turn on **Word Timestamps** and transcribe again. |

### Why does T2T Translation fail with NLLB?

An interrupted download can leave the model incomplete. Check your network connection and select the model again. If it still fails, [check the NLLB model folder](#check-downloaded-models) in **Whisper Terminal**.

### Why do tasks fail after switching to a larger model?

Wait for the model to finish downloading and retry. If the task still fails, try a smaller model or [assign more VRAM](/manual/olares/settings/gpu-resource.md#resume-an-app-and-assign-resources) in Memory slicing mode.

## Learn more

[Get started with Open WebUI](openwebui.md).
