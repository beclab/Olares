---
outline: [2, 3]
description: DeepSeek-OCR2 WebUI V3 runs OCR on your Olares GPU. You can start with a single image to check recognition before processing a PDF.
head:
  - - meta
    - name: keywords
      content: "Olares, DeepSeek-OCR2 WebUI V3, DeepSeek-OCR-2, text recognition"
app_version: "1.1.26"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

# Read an image or PDF with DeepSeek-OCR2 WebUI V3

DeepSeek-OCR2 WebUI V3 runs OCR on your Olares GPU. You can start with a single image to check recognition before processing a PDF.

DeepSeek-OCR2 WebUI V3 requires Olares 1.12.7 or later.

## Start the shared service

1. Ask an administrator to install **DeepSeek-OCR2 WebUI V3** from Market. Check the GPU and memory requirements for your device in Market.
2. Open the [shared app](../manual/olares/market/shared-apps.md) from Launchpad. Wait for the download page to switch to the recognition interface. If the download fails, ask the administrator to check [Hugging Face access](../manual/hugging-face-access.md) in Olares.

## Check the recognized text

1. Upload a clear screenshot with a few lines of text. Choose **OCR** and start recognition.
2. Compare the output with the screenshot, especially numbers and punctuation. For a page with headings or tables, upload the PDF and try **Document** mode to preserve the structure.

## Learn more

- [Compare DeepSeek-OCR WebUI recognition modes](https://github.com/neosun100/DeepSeek-OCR-WebUI#-recognition-modes)
