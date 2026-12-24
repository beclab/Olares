---
outline: [2, 3]
description: Xinference hosts models on Olares and provides an OpenAI-compatible API. One shared installation serves all members of the Olares cluster.
head:
  - - meta
    - name: keywords
      content: "Olares, Xinference, model UID, OpenAI API, migration"
app_version: "1.0.12"
doc_version: "2.0"
doc_updated: "2026-12-23"
---

# Deploy a chat model with Xinference

Xinference hosts models on Olares and provides an OpenAI-compatible API. One shared installation serves all members of the Olares cluster.

## Install the shared app

If you're moving from the v2 app, [prepare for migration](#before-you-begin) first. If you already use the current shared app, open it directly.

1. Ask an administrator to install Xinference from Market on Olares 1.12.7 or later. Leave `XINFERENCE_AUTH_ADVANCED` off for the example below. Keep the [Olares entrance restricted](../manual/olares/settings/manage-entrance.md).
2. Open Xinference from Launchpad. Copy the HTTPS address up to the end of the domain. Use this address for the API on the same instance.

If the administrator enabled [Xinference authentication](https://inference.readthedocs.io/en/latest/user_guide/auth_system.html), sign in to Xinference and authorize API requests with a Xinference API key. Olares entrance authentication still applies.

## Launch a model

1. In the model catalog, choose a chat model that fits the available memory. For example, search for `qwen2.5-instruct` and select the 0.5B variant if available.
2. Choose a compatible engine, format, size, and quantization from the options for that model. Review the download source. The Olares package defaults to ModelScope and also supports Hugging Face.
3. Start the model and wait for the download and loading to finish. In the running models list, copy the model UID. It can differ from the catalog name.

## Send a chat request

1. In the same signed-in browser, open `/docs` on the Xinference domain. Expand `POST /v1/chat/completions` and click **Try it out**.
2. Paste the request body below and replace the example `model` value with the UID you copied.

   ```json
   {
     "model": "qwen2.5-instruct",
     "messages": [{"role": "user", "content": "Suggest a name for a library."}],
     "stream": false
   }
   ```
3. Click **Execute**. Look for the reply in `choices[0].message.content`. If the model is missing, check that it is still running and that the UID matches.

For an OpenAI-compatible client, use the same UID and append `/v1` to the instance address. For example, enter `https://xinference.example.com/v1` with your own domain. The client must be able to reach the entrance without a browser sign-in prompt.

## Migrate from the v2 app

### Before you begin

Olares 1.12.6 introduced a new [shared app architecture](../manual/olares/market/shared-apps.md). The old v2 installation kept models in its own cache. Record model names, sources, and launch parameters before removing that installation. You will need to download the models again.

An update within the current shared app is different. The package checks existing snapshots and imports runtime data at startup. If the import fails, keep the original files and snapshots and check the startup logs before retrying.

### Reinstall Xinference and re-download models

1. Confirm that your Olares version meets the current installation requirement and that other users have finished their requests. Uninstall only the old v2 app. Leave **Also remove all local data** cleared.
2. Follow the installation and launch steps above for each model. Hugging Face downloads use the [Common directory](../manual/olares/files/files-common.md) under `huggingface`. ModelScope uses the app's own data directory.

### Clean up legacy data

After checking each replacement model and its clients, back up any files you still need. In Files, delete only the confirmed legacy `Cache/xinferencesv2` folder if it exists. Deleting it removes the old local copies.

## Learn more

- [Choose launch parameters](https://inference.readthedocs.io/en/latest/user_guide/launch.html)
- [Call the Xinference API](https://inference.readthedocs.io/en/latest/getting_started/using_xinference.html)
