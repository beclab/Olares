---
outline: [2, 3]
description: Configure Hugging Face access in Olares so apps can download gated or private models. Request model access, create a read token, and set the system variable.
head:
  - - meta
    - name: keywords
      content: Olares, Hugging Face token, gated models, private models, read token, system environment variables, OLARES_SYSTEM_HUGGINGFACE_TOKEN
---
# Set up Hugging Face access

To download gated or private models from Hugging Face, your account must have access to the models, and the token used by the app must allow reading them. Creating a token alone does not grant model access.

This guide covers apps that read a Hugging Face token from Olares system environment variables. If your app asks for a token in its own settings, complete the access and token steps below, then enter the token where the app guide directs you.

## Get access to a gated model

Most public models do not require access approval. For a gated model, complete these steps using the account that will create the token:

1. Sign in to [Hugging Face](https://huggingface.co/).
2. Open the model link in the app guide or search Hugging Face for the full model name, such as `pyannote/segmentation-3.0`.
3. Follow the prompts on the model page to accept the terms or submit an access request.
4. Check the model page to confirm that you have access. Some publishers review requests manually.

If the app uses multiple gated models, repeat steps 2–4 for each model with the same account.

For a private model, ask the repository owner or organization administrator to grant your account access. See [Hugging Face model access](https://huggingface.co/docs/hub/models-gated) for gated model requirements.

## Create a read token

If you already have a token that can read the required models, skip to [Set the token in Olares](#set-the-token-in-olares).

1. On Hugging Face, sign in with the account that has access to the models.
2. Open [Access Tokens](https://huggingface.co/settings/tokens) and start creating a new token.
3. Select **Read** and enter a name you can recognize, such as `Olares model downloads`.
4. Create the token and copy it.

If you use a **Fine-grained** token, grant read access to every required repository, including gated repositories where applicable. See [Hugging Face token permissions](https://huggingface.co/docs/hub/security-tokens).

## Set the token in Olares

Changing a shared system variable affects every app that references it. Check which variable your app uses before replacing an existing token.

1. Find the full name of the Hugging Face token variable your app references.
   - In Market, open the app’s page and go to **Required permissions** > **Use system environment variables**. Look for a name ending in `HUGGINGFACE_TOKEN` inside the brackets. Note the full name.

     For example, Whisper-WebUI reads `HF_TOKEN` from `OLARES_SYSTEM_HUGGINGFACE_TOKEN`. Edit the latter in the system settings.

     ![Whisper-WebUI references OLARES_SYSTEM_HUGGINGFACE_TOKEN for HF_TOKEN.](/images/manual/olares/market-hugging-face-token.webp#bordered)

   - For an installed app, you can also go to **Settings** > **Applications**, select the app, and open **Manage environment variables**. Hover over the info icon next to the token field (such as `HF_TOKEN`) and note the variable name after "This value comes from".

2. Open **Settings** > **Advanced** > **Manage system environment variables**.
3. Click the pencil icon next to the variable you identified in step 1.

   If you don’t see the pencil icon, ask your Olares administrator to configure the variable.

4. Paste your token into **Value** and click **Confirm**.
5. Click **Apply** at the bottom of the page to apply the pending change.

## Check model access

Return to the app guide to install the app or retry the model download. Confirm that the required model downloads successfully.

If the download reports an access error, check that:

- The account that created the token has access to the exact model repository. A pending request is not an approval.
- The token is still valid and its permissions cover the required repository.
- You updated the system variable referenced by the app, or the app's own token field if it uses separate settings.

For an installed app, when a changed token takes effect depends on its package configuration. Some apps restart automatically, while others load the new value during an upgrade or reinstallation. See [When environment variable changes take effect](/developer/develop/app-env-vars#applyonchange) before trying to refresh an existing installation.

For general variable management, see [Set system environment variables](manage-system-env.md).
