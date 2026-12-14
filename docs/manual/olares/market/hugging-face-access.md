---
outline: [2, 3]
description: Request access to gated Hugging Face models, create a read token, and save it in Olares.
---
# Set up Hugging Face model access

Some Market apps download models from Hugging Face during initialization or on first use. This guide explains how to request model access and save a Hugging Face read token in Olares.

- The app asks you to accept model terms or reports `repository is gated`. [Request access to the model](#get-access-to-a-gated-model) first.
- The app only asks for a Hugging Face token. Skip to [Create a read token](#create-a-read-token).

## Get access to a gated model

1. Find the model name or link in the app’s message, the download log, or **About this app** in Market.
2. Open the link or search Hugging Face for the full model name, such as `pyannote/segmentation-3.0`.
3. Sign in to Hugging Face and follow the prompts on the model page to accept the terms or request access.
4. Confirm access on the model page. Some publishers review requests manually. If the app needs several gated models, check each one with the same account.

If the app already uses a read token from this account, retry the download. Otherwise, [set up a read token](#create-a-read-token).

## Create a read token

If you already have a token that can read the models you need, skip to [Save the token in Olares](#save-the-token-in-olares).

1. Sign in to your Hugging Face account.
2. Click your profile picture in the upper-right corner. Go to **Settings** > **Access Tokens** and start creating a new token.
3. Select **Read**, name the token, then create and copy it.

## Save the token in Olares

1. Find the Hugging Face token variable your app uses.
   - In Market, open the app’s page and go to **Required permissions** > **Use system environment variables**. Look for a name ending in `HUGGINGFACE_TOKEN` inside the brackets. Note the full name.

     ![Whisper-WebUI’s Market page shows OLARES_SYSTEM_HUGGINGFACE_TOKEN next to HF_TOKEN.](/images/manual/olares/market-hugging-face-token.webp#bordered)

   - For an installed app, you can also go to **Settings** > **Applications**, select the app, and open **Manage environment variables**. Hover over the info icon next to the token field (such as `HF_TOKEN`) and note the variable name after "This value comes from".

2. Open **Settings** > **Advanced** > **Manage system environment variables**.
3. Click the pencil icon next to the variable you identified in step 1. Changing `OLARES_SYSTEM_HUGGINGFACE_TOKEN` affects all apps that use it.

   :::tip
   If you don’t see the pencil icon, ask your Olares administrator to configure the variable.
   :::

4. Paste your token into **Value** and click **Confirm**.
5. Click **Apply**.

After saving the token, retry the download if needed.
