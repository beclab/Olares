---
outline: [2, 3]
description: Open a local model from Olares Files in LLaMA Factory and test it in the Chat tab before starting a training job.
head:
  - - meta
    - name: keywords
      content: "Olares, LLaMA Factory, fine-tuning, model files, WebUI"
app_version: "1.0.24"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Load a model in LLaMA Factory

LLaMA Factory lets you test and fine-tune models in a browser. The Market package requires an AMD64 device with an NVIDIA GPU. Start with a small, supported chat model that fits in your available GPU memory. Training needs additional memory.

## Prepare the model files

1. Install **LLaMA Factory** from Market on Olares 1.12.6 or later. Open **LLaMA Factory** from Launchpad for the web interface.
2. In Olares Files, put a complete Hugging Face model directory under `Home/Documents/Models`. Include the configuration, tokenizer, and all weight files.

## Load the model and test a reply

1. In the [WebUI](https://llamafactory.readthedocs.io/en/latest/getting_started/webui.html), choose the matching **Model name**. Set **Model path** to the directory as seen by LLaMA Factory.

   | Location in Olares Files | Model path inside the app |
   |:---|:---|
   | `Home/Documents/Models/my-chat` | `/home/Documents/Models/my-chat` |

2. Open **Chat** and click **Load model**. When the chat input is available, send a short question. Unload the model when you're done to free GPU memory.

## Prepare for training

The app stores datasets in `/app/data` and provides `/app/output` for training results. Both directories persist in Olares app data. Choose an output directory for each run so you can find its checkpoints later.

## Learn more

- [Prepare a training dataset for LLaMA Factory](https://llamafactory.readthedocs.io/en/latest/getting_started/data_preparation.html)
