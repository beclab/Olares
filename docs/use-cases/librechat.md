---
outline: [2, 3]
description: Configure a custom OpenAI-compatible endpoint in Olares Settings and start a conversation in LibreChat.
head:
  - - meta
    - name: keywords
      content: "Olares, LibreChat, model endpoint, chat models"
app_version: "1.0.14"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Connect LibreChat to a chat model

LibreChat on Olares supports one extra OpenAI-compatible endpoint through app settings. You can use a running model service on Olares or an external provider.

## Configure the model endpoint

1. Install **LibreChat** from Market on Olares 1.12.7 or later. Open it from Launchpad and register a LibreChat account.
2. For a model app on Olares, copy its model ID from the app and its API **Endpoint** from **Settings** > **Applications** > your model app. For an external provider, get the API base URL, model ID, and API key from the provider.
3. Open [LibreChat's environment variables](../manual/olares/settings/manage-app-env.md) in Olares Settings and configure the endpoint.

   | Variable | Value |
   |:---|:---|
   | `ENDPOINT_NAME` | A label for the model picker, such as `My models` |
   | `ENDPOINT_BASE_URL` | API base URL. LibreChat adds `/v1` if missing. Omit `/chat/completions`. |
   | `ENDPOINT_MODELS` | Comma-separated model IDs. Leave blank to fetch the list from `/v1/models` if supported. |
   | `ENDPOINT_API_KEY` | The service's API key. Leave blank only if the service accepts requests without one. |

## Start a chat

1. Save the settings and wait for LibreChat to restart.
2. Start a new chat, select the endpoint and model, and send a question. Check that the model replies.

If the endpoint is missing, check `ENDPOINT_BASE_URL`. An empty value hides it.

## Learn more

- [Choose and switch models in LibreChat](https://www.librechat.ai/docs/user_guides/models#pick-a-model)
- [Look up LibreChat custom endpoint options](https://www.librechat.ai/docs/configuration/librechat_yaml/object_structure/custom_endpoint)
- [Connect Context7 to LibreChat](context7.md#librechat)
