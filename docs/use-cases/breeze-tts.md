---
outline: [2, 3]
description: Install Breeze TTS 2 on Olares to generate Chinese and English speech locally, create dialogue, design or clone voices, and download your recordings.
head:
  - - meta
    - name: keywords
      content: Olares, Breeze TTS 2, local text to speech, voice design, voice cloning, dialogue, WAV, MP3
app_version: "1.0.41"
doc_version: "1.0"
doc_updated: "2026-12-18"
---

# Generate speech and create voices with Breeze TTS 2

Breeze TTS 2 turns Chinese and English text into spoken audio on your Olares. Choose a built-in voice for narration, assign different voices to a conversation, or create a reusable voice from a description or reference recording. You can listen to the result in the app and download it as WAV or MP3.

## Prerequisites

- Olares 1.12.7 or later and an administrator account for installation.
- A compute device supported by the app in Market. The NVIDIA GPU configuration requires 12 GiB of GPU memory.
- Storage for the app, model files, and generated audio.

## Install the app and prepare the model

1. Open Market and search for "Breeze TTS 2".
2. Click **Get**, then **Install**.
3. If **Choose a hardware accelerator** appears, select the available option that matches your hardware, such as **NVIDIA GPU** for a compatible NVIDIA graphics card, then click **Confirm**. When only one mode is available, Olares selects it automatically.
4. If prompted to assign a device, select an available device that meets the displayed resource requirements and confirm. Wait for installation to complete.
5. Open Breeze TTS 2 from Launchpad. While the model downloads or starts, the main area displays **Model status**. Wait for it to switch to **Text to Speech**.
6. To check the model, open **Settings**. The **Text to Speech model** status should show **Ready**. Use **Manage model** to open Model Console if preparation has not finished.

The app already uses its bundled Breeze TTS 2 model. You can generate speech and design voices without configuring a chat model or an external API key.

## Generate narration

Start with a short passage so you can choose a voice and pace before generating a longer script.

1. Open **Text to Speech** and enter your script. For example:

   ```text
   The station was still quiet when we arrived. Outside, the first light was touching the rooftops. We had a whole day ahead of us, and nowhere we needed to hurry.
   ```

2. Click the voice name above the paragraph and choose a voice. Select **More voices** to browse the voice library and listen to previews.
3. Keep the generation settings at their defaults for the first recording.
4. Click **Generate speech**. Follow the task status until the audio is ready, then play it from the bottom player.
5. To change the pace, open the **Settings** tab beside the editor, expand **Speed**, and adjust the slider. Click **Generate speech** again and listen to the new result.

### Add laughter or other vocal sounds

Use **Audio tags** to insert a vocal sound at a specific point in your script. Breeze supports laughter, coughs, throat clearing, and sighs in Chinese and English scripts.

1. Place the cursor where you want the sound.
2. Click **Audio tags** and choose a tag from the menu.
3. Click **Generate speech** and listen to the surrounding sentence. Move or remove the tag if it interrupts the reading.

Choose tags from the app's menu so they match the model's supported vocabulary.

## Create dialogue with multiple voices

Each paragraph has its own voice. Use separate paragraphs for speakers so you can change their lines and voice assignments independently.

1. In **Text to Speech**, enter the first speaker's line and select a voice:

   ```text
   You're here early. Did you walk all the way from the station?
   ```

2. Click **Add speaker** below the paragraph. Choose a different voice above the new paragraph and enter the reply:

   ```text
   I did. The city was so quiet that I took the long way around.
   ```

3. Click **Generate speech**. Play the complete dialogue to check the voices and the transition between lines.
4. To revise the reply, edit the second paragraph and click **Generate speech** again. Listen to the complete dialogue before downloading the new version.

## Design a voice from a description

Use **Voice Design** when you have a voice in mind but no reference recording.

1. Open **Voice Design** in the sidebar. On the **Voice Design** card, click **New**.
2. In **Prompt**, describe one speaker's age, pitch, pace, accent, and delivery. For example:

   ```text
   An adult woman with a warm, low voice and a light British accent. She speaks clearly at an unhurried pace, with gentle pauses, as if sharing a travel memory with a friend.
   ```

3. To compare candidates using the same passage, open **Script**, turn off **Generate preview text**, and enter a short passage in **Preview text**. You can use the narration above.
4. Click the upward-arrow **Generate voice** button. Listen to the candidates and select the voice you prefer.
5. Click **Select voice**. Enter a **Name**, such as `Travel narrator`, and optionally edit its description and labels. Click **Save voice**.
6. Return to **Text to Speech**, select the saved voice above a paragraph, and generate your script. Listen to how it reads your actual text before using it for a longer passage.

If the candidates do not match your idea, revise the description and generate another set. Change one characteristic at a time, such as the pitch or pace, to make the comparison easier.

## Clone a voice from a recording

Prepare a clear recording of one speaker, with little background noise and no music or overlapping voices. Use a 5–30-second clip and the exact words spoken in that clip. Supported upload formats include WAV, MP3, M4A, FLAC, and OGG.

1. Open **Voice Design**. On the **Voice Cloning** card, click **New**.
2. Click **Upload files** and select the recording. Alternatively, click **Record audio**, allow microphone access, and use the recording controls to read the displayed script.
3. Play the reference audio and check the volume and distortion indicators. For a longer recording, use **Start at** to select the portion you want to use.
4. Enter the matching text in **Exact transcript of this clip**. If you replace or trim the audio, this field is cleared. Fill it again using only the words in the selected clip.
5. Select the checkbox confirming that you own the voice or have the speaker's explicit permission, then click **Clone voice**.
6. On the preview screen, compare **Reference** and **Cloned voice**. Enter a **Name**, optionally add a description and tags, then click **Save voice**.
7. Return to **Text to Speech**, choose the saved voice, and generate a short passage. You can use different text from the reference recording.

### Use automatic transcription

You can leave **Exact transcript of this clip** empty when a compatible speech recognition model is available through Router.

1. Install a speech recognition model from Market, such as "Whisper Large V3 (FW)". Its NVIDIA GPU configuration requires 8 GiB of GPU memory.
2. Open that app and wait for its model download and engine startup to finish. Check that the model is available in Router's **Audio** section.
3. Return to the cloning form, leave **Exact transcript of this clip** empty, and click **Clone voice** after confirming permission. The app transcribes the selected clip before creating the voice.

If speech recognition is unavailable or the resulting voice reads the reference incorrectly, enter the exact transcript yourself and create the clone again.

## Download and reuse recordings

Use the bottom player to download the current recording. Use **History** to find earlier results and bring their text or settings back into the editor.

### Download audio

1. After generation finishes, click **Download** in the bottom player.
2. Choose **WAV audio** for further editing, or **MP3 audio** for a smaller file.

To download earlier recordings, open the **History** tab beside the editor and select a record. Its detail view provides **Download** and **MP3** controls. To download several recordings together, return to the history list, click **Select records**, select the recordings, and click **Download selected audio as ZIP**.

### Reuse text or settings

1. Open **History**. Use **Search history** or the voice and date filters to find a recording.
2. Open the record and choose how to restore it:

   | Action | What returns to the editor |
   | --- | --- |
   | **Restore all** | The text and generation settings. |
   | **Restore text only** | The earlier text. Choose this from the arrow beside **Restore all**. |
   | **Restore settings only** | The earlier generation settings. Choose this to keep your current text and reuse a previous setup. |

3. Review the text and selected voices, make your changes, then click **Generate speech**.

## FAQs

### Why does the app show model status instead of the editor?

The speech model is still downloading, starting, or unavailable. Check the displayed model status. You can also open **Settings** > **Manage model** to inspect preparation. Once the model is available, the main area returns to **Text to Speech**.

### What should I do when generation is waiting?

**Waiting for the voice model** means the model is loading. **Waiting for the model** or **Waiting for another generation** means the request is queued. Leave the task running to continue automatically when resources are available, or click **Cancel** to stop waiting.

### Why can't I clone a voice without a transcript?

Automatic transcription requires a compatible speech recognition model in Router. Breeze TTS 2 supplies speech synthesis. Enter the words from your reference clip in **Exact transcript of this clip**, or follow [Use automatic transcription](#use-automatic-transcription).

### How can I improve a cloned voice?

Use a reference with one clear speaker, steady volume, and minimal background noise. Check that the transcript matches the selected clip exactly. Listen to a short generated passage before recording a longer script. Increasing **Similarity** alone does not guarantee a closer match.

## Learn more

- [Generate and edit images with Qwen Image 2.1](qwen-image-2.1.md): Create visuals to accompany your narration.
- [Create videos with sound using MiniMax H3](minimax-h3.md): Generate video clips for a creative project.
- [Breeze TTS 2 model card](https://huggingface.co/BreezeBlue/Breeze-TTS-2): Read about the model's capabilities and usage terms.
