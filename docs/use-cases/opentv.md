---
outline: [2, 3]
description: Create a three-shot science fiction film with local AI models in OpenTV on Olares. Trim the clips, sync the narration, and export the video.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenTV, AI, video studio, infinite canvas, short drama, motion comic, local models, Olares Router, FFmpeg"
app_version: "0.0.15"
doc_version: "1.1"
doc_updated: "2026-12-24"
---

# Create AI videos with OpenTV on Olares

Make a short film about an astronaut crossing a red desert. You'll use a single prompt to plan three shots, create images and video clips, and add an English voiceover. Then you'll trim the footage to about 12 seconds and export the film.

OpenTV connects to Olares Router automatically. You can use local models for every step without entering an API URL or key in OpenTV.

## Learning objectives

In this guide, you will learn how to:

- Install and open OpenTV on Olares.
- Check or switch local multimodal models provided by Olares Router in OpenTV.
- Generate a multi-shot video workflow on the infinite canvas from a prompt or a built-in template.
- Edit aspect ratio, preview cuts, and export a video locally in the multi-track editor.
- Optionally set an access token for the internal OpenTV MCP entrance.

## Prerequisites

- An amd64 device running Olares 1.12.7 or later.
- Olares Router 1.0.0 or later with a chat model that supports tool calls.
- For this project, models for image generation, video generation, and text to speech (TTS) available through Router.

The local examples below use [H3 Image](h3-image.md) and [MiniMax H3](minimax-h3.md). Installing these two apps requires Olares 1.12.8 or later, an administrator account, and a supported NVIDIA GPU. Each app requests 22 GiB of GPU memory. Check the linked guides for system memory and storage requirements before installing them.

## Install OpenTV

1. Open Market and search for `OpenTV`.
2. Click **Get**, then **Install**, and wait for installation to complete.

After installation finishes, open OpenTV from Launchpad.

## Verify local model configuration

1. Open Router from Launchpad. If you use the default chat model, go to **Default models** and check that `default-chat` shows **Callable**. To change the default, follow [Choose a default system name](olares-router.md#choose-a-default-system-name).
2. In OpenTV, click the settings icon in the lower left and select **Default Agent & models**.
3. Under **Default multimodal models**, open each list and choose an available model for the task. The examples below are optional. Router might show the model identifier instead of the Market name.

| Model category | Purpose | Local model examples |
| :--- | :--- | :--- |
| **Text & script model** | Plan shots and direct the workflow | Qwen4-35B-A3B or [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) |
| **Image generation model** | Character sheets, scene references, and storyboard keyframes | `H3 Image` |
| **Video generation model** | Image-to-video motion clips | `MiniMax H3` |
| **Audio & voice model** | Narration and character dialogue TTS | [Qwen3-TTS](qwen3-tts.md) |

![Four model selectors in Default multimodal models](/images/manual/use-cases/opentv-model-settings.png#bordered)

:::tip Cloud models are also supported
If you choose a cloud model for a node, OpenTV sends that node’s input to the provider through Router. To keep the project local, check the model selected for each node before you run it.
:::

## Use OpenTV to create videos

### Generate a short film on the infinite canvas

1. On the **Create** page, select your local chat model at the bottom of the prompt box.

   ![Prompt box and chat model selector on the Create page](/images/manual/use-cases/opentv-create.png#bordered)
2. Paste the following prompt and click the arrow to start the project. To tell a different story, replace the setting and the action in each shot.

   ```text
   Create a 12-second 16:9 cinematic sci-fi short film with 3 shots and an English voiceover. A lone astronaut stands on a misty red desert planet at dusk, holding a glowing glass lantern as a massive ringed planet rises on the horizon. Shot 1: wide establishing shot of the red canyon and rising ringed planet with drifting dust. Shot 2: close-up of the astronaut's visor reflecting the warm lantern light. Shot 3: slow pull-back as the astronaut walks toward a distant beacon on the ridge. Calm, atmospheric narration in English.
   ```

3. Follow the agent's progress. In **Step-by-step** mode, review each request and approve the actions you want to run. If you see only an idle **AI Director** node with your prompt, click **Build Workflow** to create the shot nodes.
4. Check the canvas for three shots and a voiceover. If generation is already in progress, wait for it to finish. If the workflow is ready but the nodes have no output, click **Run All** in the bottom toolbar and review any prompts before proceeding.
5. Check that each shot has a playable clip and that you can hear the narration. If only one shot needs work, open that node and regenerate it individually.

![OpenTV infinite canvas workflow](/images/manual/use-cases/opentv-canvas-workflow.png#bordered)

The canvas might look different for each run. In this example, three video clips and one voiceover feed into the **Final Stitch** node.

### Start from a built-in template

If you already generated the astronaut scenes, skip to [editing and export](#edit-and-export-in-the-multi-track-editor). To start a different project with a predefined shot structure, use a template. Browse the [official template library](https://open-design.ai/templates/tv/) for more examples.

1. Scroll down to **Featured templates** on the home page and filter by **Short Drama**, **Motion Comic**, **Commercial**, or **Workflows**.
2. Hover over a template card and click **Use template**.
3. Edit the story or character prompts on the canvas. Check the selected models, then click **Run All** to generate the clips.

### Edit and export in the multi-track editor

Once your video clips and voiceover nodes finish generating, assemble and export the final cut in the built-in editor.

1. Double-click the editor node on the canvas. In this example, the node is named **Final Stitch**.
2. In the top toolbar, select **16:9** and **720P** for this film.
3. Check **V1 Video** and **A1 Voiceover** on the timeline. The screenshot shows about 15.5 seconds of footage and 10.9 seconds of narration. A duration in the prompt is a target. The generated clips can be longer.
4. Select each clip on **V1 Video** and adjust **Clip Duration** in the right panel to about 4 seconds. If trimming leaves gaps, click **Close Gaps**. Check that the timeline ends near 12 seconds.
5. Click **Preview Cut**. Listen for the last word of the narration and check that it finishes before the picture ends. Adjust the clips if needed, then click **Download Video** in the upper right.

![OpenTV multi-track video editor](/images/manual/use-cases/opentv-video-editor.png#bordered)

Open the downloaded video and check the picture and sound. You can also find your project and its exports under `Home/OpenTV` in Files.

## Optional: set a token for the internal MCP entrance

OpenTV exposes an internal hidden entrance named **OpenTV MCP** at `/mcp`. Other apps in the same Olares cluster, such as Lares, can call this endpoint to build and run video workflows automatically. The Web entrance does not serve `/mcp`.

If you leave `OPENTV_MCP_TOKEN` empty, any app that can reach the internal entrance can call MCP without authentication. To require a token, follow these steps.

1. Navigate to **Settings** > **Applications** > **OpenTV** > **Environment variables**.
2. Set `OPENTV_MCP_TOKEN` to a random token of 24–128 characters. Use only ASCII letters, digits, and the characters `.`, `_`, `~`, and `-`. Save the change and wait for OpenTV to restart.
3. Configure each client to send `Authorization: Bearer <OPENTV_MCP_TOKEN>` with every request to `/mcp`. Replace `<OPENTV_MCP_TOKEN>` with the token you saved.

## FAQs

### Video or voiceover nodes cannot run on the canvas

#### Cause

OpenTV routes each node type to its matching modality. If Olares Router only has a chat model configured and no image, video, or TTS model is enabled, those media nodes cannot run.

#### Solution

1. Install the required local models from Market (such as H3 Image, MiniMax H3, and Qwen3-TTS), or [add cloud models in Olares Router](olares-router.md#use-a-cloud-model).
2. Open **Settings** > **Default Agent & models** in OpenTV, select an available model for each modality, and re-run the node on the canvas.

### The chat model stops midway during a multi-shot workflow

#### Cause

Check the tool history for malformed tool arguments or an output length limit. These errors can interrupt a workflow with multiple shots or chained tool calls.

#### Solution

1. Ask for one or two shots at a time, or start from a built-in template on the home page.
2. In **Settings** > **Default Agent & models**, choose a chat model that supports tool calls. Check the model selector in the current project before you retry.

## Learn more

- [OpenTV official website](https://open-design.ai/open-tv/): Explore video workflows and examples.
- [H3 Image](h3-image.md): Generate and edit storyboard keyframes locally.
- [MiniMax H3](minimax-h3.md): Generate local video clips with sound from text and frames.
- [Files](../manual/olares/files/index.md): Browse, organize, and share exported videos saved under `Home/OpenTV`.
