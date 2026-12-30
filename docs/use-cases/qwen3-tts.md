---
outline: [2, 3]
description: Run Qwen3-TTS on Olares to create multilingual narration and dialogue, choose preset voices, design or clone a voice, and download audio.
head:
  - - meta
    - name: keywords
      content: Olares, Qwen3-TTS, multilingual text to speech, local speech generation, voice design, voice cloning, audio narration
app_version: "1.0.22"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Create multilingual speech with Qwen3-TTS

Qwen3-TTS is a speech generation model family from Alibaba Cloud's Qwen team. It supports Chinese, English, Japanese, Korean, German, French, Russian, Portuguese, Spanish, and Italian, with preset voices, voice design from a description, and voice cloning from a recording. The Olares app uses the 1.7B models to generate audio locally.

Use it to record an exhibition guide, give different speakers their own voices, or create a voice for a recurring series. You can listen to the result in the app and download it as WAV or MP3.

## Prerequisites

- Olares 1.12.7 or later and an administrator account for installation.
- A compatible NVIDIA GPU, NVIDIA GB10, Intel integrated GPU, or Intel discrete GPU available in Market. The NVIDIA GPU and Intel discrete GPU configurations require 6 GiB of GPU memory.
- Storage for the app, model files, and generated audio.

## Install the app and prepare the models

1. Search Market for "Qwen3-TTS" and select **Qwen3-TTS**. This app includes voice design and cloning. The separate **Qwen3-TTS 1.7B CustomVoice** app only supports preset voices.
2. Click **Get**, then **Install**.
3. If **Choose a hardware accelerator** appears, select the available option that matches your hardware, then click **Confirm**. When only one mode is available, Olares selects it automatically.
4. If prompted to assign a device, select an available device that meets the displayed resource requirements and confirm. Wait for installation to complete.
5. Open Qwen3-TTS from Launchpad. While the models download or start, the main area displays **Model status**. Wait for it to switch to **Text to Speech**.
6. To check readiness, open **Settings**. The **Text to Speech model** status should show **Ready**. Use **Manage model** to open Model Console if preparation has not finished.

The app prepares the models for preset speech, voice design, and cloning together. You do not need to choose a model variant or configure an external API key for these features.

## Generate narration with a preset voice

The voice library includes four shared Chinese and English voices and nine Qwen-specific presets. These presets offer different starting points:

| Voice | Character |
| --- | --- |
| Aiden, Ryan | English male voices, with a clear American delivery or a more dynamic rhythm. |
| Vivian, Serena | Chinese female voices, with a brighter or gentler delivery. |
| Uncle_Fu | A low, mellow Chinese male voice. |
| Dylan, Eric | Chinese male voices with Beijing or Sichuan characteristics. |
| Ono_Anna | A light Japanese female voice. |
| Sohee | An expressive Korean female voice. |

1. Open **Text to Speech** and enter a short passage. For example:

   ```text
   Welcome to the night sky gallery. The lights above you trace the stars visible from our city in winter. Take a moment to find the brightest one before moving to the next display.
   ```

2. Click the voice name above the paragraph. Select **More voices** to browse the library and listen to previews. Try `Aiden` for this English passage.
3. Keep the generation settings at their defaults, then click **Generate speech**.
4. When the audio is ready, play it from the bottom player. Listen for clear pronunciation and enough time between sentences.
5. To adjust the pace, open the **Settings** tab beside the editor, expand **Speed**, and move the slider. Click **Generate speech** again to hear the change.

For another language, replace the passage with text in that language and audition a suitable voice. Start with a short passage before generating a full script.

## Give a dialogue two voices

Each paragraph can use its own voice. Put each speaker's line in a separate paragraph.

1. Enter a visitor's question in **Text to Speech**, and choose a voice such as `Ryan`:

   ```text
   Why do some stars look blue while others look orange?
   ```

2. Click **Add speaker** below the paragraph. Select a different voice, such as `Aiden`, and enter the guide's reply:

   ```text
   Their colors give us a clue about their temperatures. Blue stars are hotter, while orange stars are cooler. Let's compare two examples on this screen.
   ```

3. Click **Generate speech**, then listen to the complete exchange.
4. To revise one speaker's line, edit that paragraph and generate the dialogue again.

## Design a voice for your project

Use **Voice Design** to create a voice from a written description.

1. Open **Voice Design** in the sidebar. On the **Voice Design** card, click **New**.
2. In **Prompt**, describe one speaker's voice and delivery. For example:

   ```text
   A middle-aged male museum guide with a clear, resonant baritone and a neutral American accent. He speaks at a measured pace, with crisp consonants and quiet enthusiasm, making unfamiliar ideas easy to follow.
   ```

3. Open **Script**, turn off **Generate preview text**, and enter a short passage in **Preview text**. Use the gallery introduction above to compare candidates on the same words.
4. Click the upward-arrow **Generate voice** button. Listen to the candidates and select the voice you prefer.
5. Click **Select voice**. Enter a **Name**, such as `Gallery guide`, optionally edit its description and labels, then click **Save voice**.
6. Return to **Text to Speech**, select the saved voice above a paragraph, and generate your script.

If the result needs adjustment, change one characteristic in the description, such as pitch or pace, and generate another set of candidates.

## Clone a voice from a recording

Prepare a clear 5–30-second recording of one speaker and the exact words spoken in it. Avoid background music and overlapping voices. Supported upload formats include WAV, MP3, M4A, FLAC, and OGG.

1. Open **Voice Design**. On the **Voice Cloning** card, click **New**.
2. Click **Upload files** and select the recording. Alternatively, click **Record audio**, allow microphone access, and read the displayed script using the recording controls.
3. Play the reference audio and check the volume and distortion indicators. For a longer recording, use **Start at** to select the portion to use.
4. Fill in **Exact transcript of this clip** with the words in the selected portion. Replacing or trimming the audio clears this field, so enter the matching transcript again afterward.
5. Select the checkbox confirming that you own the voice or have the speaker's explicit permission, then click **Clone voice**.
6. Compare **Reference** and **Cloned voice** on the preview screen. Enter a **Name**, optionally add a description and tags, then click **Save voice**.
7. Return to **Text to Speech**, select the saved voice, and try a new line:

   ```text
   Our next stop explores how telescopes collect light. Please follow the blue signs to the room on your left.
   ```

### Use automatic transcription

You can leave **Exact transcript of this clip** empty when a compatible speech recognition model is available through Router.

1. Install a speech recognition model from Market, such as "Whisper Large V3 (FW)". Its NVIDIA GPU configuration requires 8 GiB of GPU memory.
2. Open that app and wait for its model download and engine startup to finish. Check that the model is available in Router's **Audio** section.
3. Return to the cloning form, leave **Exact transcript of this clip** empty, confirm permission, and click **Clone voice**. The app transcribes the selected clip before creating the voice.

If automatic transcription is unavailable or inaccurate, enter the exact transcript yourself and create the clone again.

## Download audio and reuse a recording

1. After generation finishes, click **Download** in the bottom player.
2. Choose **WAV audio** for further editing, or **MP3 audio** for a smaller file.

For earlier recordings, open the **History** tab beside the editor. Search or filter the list, open a record, and use **Download** or **MP3**. To download several recordings together, return to the list, click **Select records**, select the recordings, and click **Download selected audio as ZIP**.

To reuse a recording's text or settings:

1. Open the record in **History**.
2. Click **Restore all** to return its text and generation settings to the editor. Use the adjacent arrow to choose **Restore text only** or **Restore settings only** when you need just one part.
3. Review the text and voice assignments, make your changes, then click **Generate speech**.

## FAQs

### Why does the app show model status instead of the editor?

The models are still downloading, starting, or unavailable. Check the displayed status, or open **Settings** > **Manage model** to inspect preparation. When the model is available, the main area returns to **Text to Speech**.

### What should I do when generation is waiting?

**Waiting for the voice model** means the model is loading. **Waiting for the model** or **Waiting for another generation** means the request is queued. Leave the task running to continue automatically when resources are available, or click **Cancel** to stop waiting.

### Can I use the Qwen preset voices in Breeze TTS 2?

The nine Qwen-specific presets belong to Qwen3-TTS and are shown when Qwen is the active speech model. Choose one of them inside Qwen3-TTS. The four shared Chinese and English voices are separate presets.

## Learn more

- [Qwen3-TTS model overview](https://github.com/QwenLM/Qwen3-TTS#overview): Explore the model family, supported languages, and voice capabilities.
- [Generate and edit images with Qwen Image 2.1](qwen-image-2.1.md): Create illustrations to accompany your audio guide.
- [Create videos with sound using MiniMax H3](minimax-h3.md): Generate video clips for a creative project.
