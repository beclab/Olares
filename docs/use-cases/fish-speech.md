---
outline: [2, 3]
description: Fish Speech turns text into speech using Fish Audio S2 Pro. Olares downloads the model when the shared service starts.
head:
  - - meta
    - name: keywords
      content: "Olares, Fish Speech, speech synthesis, reference audio"
app_version: "1.1.22"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Generate speech with Fish Speech

Fish Speech turns text into speech using Fish Audio S2 Pro. Olares downloads the model when the shared service starts.

## Wait for the speech model

1. On Olares 1.12.7 or later, ask an administrator to install **Fish Speech** from Market on a compatible NVIDIA GPU device. Everyone uses the same [shared app](../manual/olares/market/shared-apps.md).
2. Open Fish Speech from Launchpad. The download page switches to the speech interface once the model and service are ready.

If the download fails, ask the administrator to check [system access to Hugging Face](../manual/hugging-face-access.md) for `fishaudio/s2-pro`.

## Synthesize a short recording

1. Enter a sentence to read aloud. To use your own voice, upload a clear recording of yourself lasting 10 to 30 seconds and enter its exact transcript in the reference text field.
2. Start synthesis and play the result. Check that it reads the new sentence. If you hear the reference text, check which text went into each field.

## Learn more

- [Run inference with Fish Speech](https://speech.fish.audio/inference/#webui-inference)
