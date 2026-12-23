---
outline: [2, 3]
description: Install a chat model from the LocalAI gallery on Olares, check Hugging Face download settings, and test a local response.
head:
  - - meta
    - name: keywords
      content: "Olares, LocalAI, model gallery, Hugging Face cache"
app_version: "1.0.19"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Run a chat model in LocalAI

LocalAI runs models on your Olares device. Start with a small text model to check that the download and inference both work.

## Check the download source

1. Install **LocalAI** from Market on Olares 1.12.6 or later. The package requires an AMD64 device with an NVIDIA GPU, at least 2 GiB of available GPU memory, and 20 GiB of disk space.
2. For models hosted on Hugging Face, LocalAI uses the Hugging Face endpoint configured in Olares and the token from your linked account. If the model requires approval, [request access and connect your account](../manual/hugging-face-access.md) before downloading.

LocalAI stores installed models in `/models` inside the app. Its Hugging Face cache at `/cache/hf/hub` is shared with other compatible Olares apps. A cached download can still require installation in LocalAI.

## Test a model

1. Open LocalAI from Launchpad. Browse the [model gallery](https://localai.io/docs/models/) and choose a chat model that fits your device's memory and available disk space.
2. Start the installation and wait for the model to appear in the installed model list.
3. Open **Chat**, select the installed model, and ask a short question. The first reply can take longer while LocalAI loads the model.

If downloading fails, check the model's access requirements and the configured download source. If loading fails after installation, try a smaller model.

## Learn more

- [Send text generation requests to the LocalAI API](https://localai.io/docs/start/try-it-out/)
