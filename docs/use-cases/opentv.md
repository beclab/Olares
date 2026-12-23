---
outline: [2, 3]
description: Deploy OpenTV on Olares and use local multimodal models via Olares Router to plan storyboards, generate images, video clips, and voiceovers, and export videos on an infinite canvas.
head:
  - - meta
    - name: keywords
      content: "Olares, OpenTV, AI, video studio, infinite canvas, short drama, motion comic, local models, Olares Router, FFmpeg"
app_version: "0.0.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Create AI videos with OpenTV on Olares

OpenTV is an open-source AI video studio for short dramas, motion comics, and creative shorts. You can break down stories into shots, generate keyframes, animate video clips, synthesize voiceovers on an infinite canvas, and assemble the final video locally with the built-in multi-track editor and FFmpeg.

On Olares, OpenTV comes preconfigured with Olares Router as an OpenAI-compatible provider and includes built-in official templates. You can run local text, image, video, and speech models end to end without relying on cloud services. This guide uses a local multimodal model stack in Olares Router to walk through the complete workflow from installation to video export.

## Learning objectives

In this guide, you will learn how to:

- Install and open OpenTV on Olares.
- Check or switch local multimodal models provided by Olares Router in OpenTV.
- Generate a multi-shot video workflow on the infinite canvas from a prompt or a built-in template.
- Edit aspect ratio, preview cuts, and export a video locally in the multi-track editor.
- Optionally set an access token for the internal OpenTV MCP entrance.

## Prerequisites

- Olares 1.12.7 or later.
- Olares Router installed with at least one chat model configured.
- Local image, video, and TTS model apps installed from Market and enabled in Olares Router, such as H3 Image, MiniMax H3, and Qwen3-TTS.

## Install OpenTV

1. Open Market and search for `OpenTV`.
2. Click **Get**, then **Install**, and wait for installation to complete.

After installation finishes, open OpenTV from Launchpad.

## Verify local model configuration

OpenTV connects to Olares Router automatically on Olares, so no manual API URL or key setup is required. Models installed from Market or added in Olares Router appear in OpenTV automatically.

1. In OpenTV, click the settings icon in the bottom-left corner to open **Settings**.
2. In the left sidebar, click **Default Agent & models**.
3. Under **Default multimodal models**, confirm that each modality points to your Olares Router model.

| Model category | Purpose | Local model examples |
| :--- | :--- | :--- |
| **Text & script model** | Story planning, shot breakdown, and AI Director orchestration | `Qwen4-35B-A3B` or `Glimmer 1.5` |
| **Image generation model** | Character sheets, scene references, and storyboard keyframes | `H3 Image` |
| **Video generation model** | Image-to-video motion clips | `MiniMax H3` |
| **Audio & voice model** | Narration and character dialogue TTS | `Qwen3-TTS` |

:::tip Cloud models are also supported
If you also configure cloud API providers in Olares Router, those models appear in the same dropdown menus. You can mix local and cloud models on a per-node basis.
:::

## Use OpenTV to create videos

### Generate a short film on the infinite canvas

1. On the **Create** home page, check the model selector at the bottom of the prompt box to confirm your local chat model is selected.
2. Enter your video idea and click the send button. You can use the following 3-shot sci-fi example as a starting point and replace the setting, duration, and narration with your own story:

   ```text
   Create a 12-second 16:9 cinematic sci-fi short film with 3 shots and an English voiceover. A lone astronaut stands on a misty red desert planet at dusk, holding a glowing glass lantern as a massive ringed planet rises on the horizon. Shot 1: wide establishing shot of the red canyon and rising ringed planet with drifting dust. Shot 2: close-up of the astronaut's visor reflecting the warm lantern light. Shot 3: slow pull-back as the astronaut walks toward a distant beacon on the ridge. Calm, atmospheric narration in English.
   ```

3. Wait for AI Director to create the project and arrange the workflow nodes. The canvas populates with script breakdown, keyframe images, video clips, voiceover audio, and a **Final Stitch** node.
4. Click **Run All** in the bottom canvas toolbar, or select an individual node to regenerate a specific shot or audio track.

![OpenTV infinite canvas workflow](/images/manual/use-cases/opentv-canvas-workflow.png#bordered)

:::info Generation time
Keyframe and video generation times depend on the selected models and your hardware. You can monitor each node directly on the canvas. Completed nodes stay cached, so updating one shot does not require re-running the entire workflow.
:::

### Start from a built-in template

To start from an existing shot structure, use the built-in templates on the home page.

1. Scroll down to **Featured templates** on the home page and filter by **Short Drama**, **Motion Comic**, **Commercial**, or **Workflows**.
2. Hover over a template card and click **Use template**.
3. On the canvas, edit the story premise or character prompt nodes, then click **Run All** to generate a new version.

### Edit and export in the multi-track editor

Once your video clips and voiceover nodes finish generating, assemble and export the final cut in the built-in editor.

1. On the canvas, select the **Final Stitch** node, then click **Open Video Editor**.
2. In the top toolbar, choose the aspect ratio (such as **16:9** or **9:16**) and resolution (**720P** or **1080P**).
3. Review the video track (**V1 Video**) and voiceover track (**A1 Voiceover**) on the timeline. Use the right panel to adjust clip duration, speed, audio level, or transitions.
4. Click **Preview Cut** to check the assembled result, then click **Download Video** in the top-right corner to export the file.

![OpenTV multi-track video editor](/images/manual/use-cases/opentv-video-editor.png#bordered)

OpenTV saves projects and exported videos under `Home/OpenTV` in Files. Application settings and caches persist in application data.

## Optional: set a token for the internal MCP entrance

OpenTV exposes an internal hidden entrance named **OpenTV MCP** at `/mcp`. Other apps in the same Olares cluster, such as Lares, can call this endpoint to build and run video workflows automatically. The Web entrance does not serve `/mcp`.

- When `OPENTV_MCP_TOKEN` is empty, any app that can reach the internal entrance can call MCP without authentication.
- To require token authentication:

1. Navigate to **Settings** > **Applications** > **OpenTV** > **Environment variables**.
2. Set `OPENTV_MCP_TOKEN` to your token value, save the change, and wait for OpenTV to restart.
3. After enabling the token, every request to `/mcp` must include the header `Authorization: Bearer <OPENTV_MCP_TOKEN>`.

## FAQs

### Video or voiceover nodes cannot run on the canvas

#### Cause

OpenTV routes each node type to its matching modality. If Olares Router only has a chat model configured and no image, video, or TTS model is enabled, those media nodes cannot run.

#### Solution

1. Install the required local models from Market (such as H3 Image, MiniMax H3, and Qwen3-TTS), or add cloud multimedia models in Olares Router.
2. Open **Settings** > **Default Agent & models** in OpenTV, select an available model for each modality, and re-run the node on the canvas.

### A small local chat model stops midway during a multi-shot workflow

#### Cause

On workflows with many shots or chained tool calls, lightweight or heavily quantized local models might produce malformed tool arguments or hit the output length limit, causing orchestration to stop early.

#### Solution

1. Split the prompt into 1–2 shots at a time, or start from a built-in template on the canvas.
2. Open **Settings** > **Default Agent & models** and switch to a chat model with more reliable tool calling, such as `Qwen4-35B-A3B` or `Glimmer 1.5`.

## Learn more

- [H3 Image](h3-image.md): Generate and edit storyboard keyframes locally.
- [MiniMax H3](minimax-h3.md): Generate local video clips with sound from text and frames.
- [Files](../manual/olares/files/index.md): Browse, organize, and share exported videos saved under `Home/OpenTV`.
