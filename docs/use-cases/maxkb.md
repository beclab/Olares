---
outline: [2, 3]
description: MaxKB uses a chat model to answer questions and an embedding model to index documents for retrieval. Configure both if you plan to build a knowledge base.
head:
  - - meta
    - name: keywords
      content: "Olares, MaxKB, knowledge base, embedding model"
app_version: "1.0.20"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Set up models in MaxKB

MaxKB uses a chat model to answer questions and an embedding model to index documents for retrieval. Configure both if you plan to build a knowledge base.

## Change the initial password

1. Install **MaxKB** from Market on Olares 1.12.6 or later. Find the default administrator credentials in the [MaxKB listing](https://www.olares.com/market/app/market.olares/maxkb).
2. Open MaxKB from Launchpad. Complete Olares authentication if prompted on `/ui/login`, then sign in as `admin` with the initial MaxKB password.
3. Change the password immediately. Use the new password the next time you sign in.

## Add the models

1. Open model management in the system settings and add a model. Choose your provider, select the language model type, and enter the model name and credentials from the provider.
2. If the provider requires an endpoint, enter its API base URL. Save the model and check that it is available in the application editor.
3. For document retrieval, add an embedding model from a provider that supports embeddings. Select it when creating the knowledge base, before uploading documents.

## Learn more

- [Add models and create a knowledge base in MaxKB](https://docs.maxkb.pro/quick_start/#adding-a-model)
