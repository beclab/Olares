---
outline: [2, 3]
description: Learn which Hugging Face models require a token, how to request access, and how to configure a read token in Olares.
---
# Set up Hugging Face access in Olares

Most public models on Hugging Face are available without a token. To download gated or private models, Olares apps need a read token from an account with access to those models.

This guide shows you how to request access to gated models, create a read token, and configure it in Olares.

## Get access to a gated model

1. Sign in to your Hugging Face account.
2. Open the model link in the app guide or search Hugging Face for the full model name, such as `pyannote/segmentation-3.0`.
3. Follow the prompts on the model page to accept the terms or submit an access request.
4. Check the model page to confirm that you have access. Some publishers review requests manually.

If the app uses multiple gated models, repeat steps 2–4 for each model with the same account.

## Create a read token

If you already have a token that can read the required models, skip to [Set the token in Olares](#set-the-token-in-olares).

1. On Hugging Face, sign in with the account that has access to the models.
2. Click your profile picture in the upper-right corner and go to **Settings** > **Access Tokens**.
3. Click **Create new token**, select **Read**, and enter a name for the token.
4. Create the token and copy it.

## Set the token in Olares

1. Find the Hugging Face token variable your app uses.
   - In Market, open the app’s page and go to **Required permissions** > **Use system environment variables**. Look for a name ending in `HUGGINGFACE_TOKEN` inside the brackets. Note the full name.

     ![Whisper-WebUI’s Market page shows OLARES_SYSTEM_HUGGINGFACE_TOKEN next to HF_TOKEN.](/images/manual/olares/market-hugging-face-token.webp#bordered)

   - For an installed app, you can also go to **Settings** > **Applications**, select the app, and open **Manage environment variables**. Hover over the info icon next to the token field (such as `HF_TOKEN`) and note the variable name after "This value comes from".

2. Open **Settings** > **Advanced** > **Manage system environment variables**.
3. Click the pencil icon next to the variable you identified in step 1.

   :::tip
   If you don’t see the pencil icon, ask your Olares administrator to configure the variable.
   :::

4. Paste your token into **Value** and click **Confirm**.
5. Click **Apply**.

Changing a shared system variable affects all apps that use it. For details, see [Set system environment variables](../../manage-system-env.md).
