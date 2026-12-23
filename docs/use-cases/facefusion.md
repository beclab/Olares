---
outline: [2, 3]
description: FaceFusion runs on the Olares GPU. Try two photos of yourself to see how the source portrait and target image affect the result.
head:
  - - meta
    - name: keywords
      content: "Olares, FaceFusion, face swap, source, target"
app_version: "1.1.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Process a portrait in FaceFusion

FaceFusion runs on the Olares GPU. Try two photos of yourself to see how the source portrait and target image affect the result.

## Start the shared service

1. Ask an administrator to install FaceFusion from Market on Olares 1.12.6 or later. Use a device with a compatible NVIDIA GPU and at least 3 GiB of available GPU memory.
2. Open the [shared app](../manual/olares/market/shared-apps.md) from Launchpad. Wait for the model download to finish and the editor to appear. If a model fails to download, check [Hugging Face access](../manual/hugging-face-access.md).

## Prepare and save an image

1. Select the face swapper. Use a clear portrait as the source and a second photo as the target. The target supplies the composition and background.
2. Review the preview, start processing, and download the output image from the browser.

## Learn more

- [Choose FaceFusion face swapper settings](https://docs.facefusion.io/usage/cli-arguments/processors/face-swapper)
