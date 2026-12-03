---
outline: [2, 3]
description: Create videos with sound locally using the MiniMax H3 AI video generator on Olares, animate images, continue a video, and guide new clips with reference media.
head:
  - - meta
    - name: keywords
      content: Olares, MiniMax H3, AI video generator, local video generation, image to video, reference video, AI audio, ComfyUI
app_version: "0.1.7"
doc_version: "1.2"
doc_updated: "2026-12-03"
---

# Create videos with sound using MiniMax H3

MiniMax H3 is a video creation app maintained by Olares. It runs MiniMax H3 models locally to generate video and sound together. Start with a text description, animate an image, or use reference media to guide a new clip.

## Learning objectives

- Install the app and check that its video models are ready.
- Generate a video from a text prompt, optionally rewriting it with AI optimization.
- Animate an image, and continue a video from its last frame.
- Guide a new video with reference media.
- Find and download your videos.
- Organize videos into projects and share them with other users.

## Prerequisites

- Olares 1.12.8 or later and an administrator account for installation.
- A supported NVIDIA GPU. The package requests 22 GiB of GPU memory and 32 GiB of system memory.
- Space for the app, generated videos, and approximately 65 GB of model files. Models in shared storage can be reused.

## Install MiniMax H3 and prepare the models

1. Open Market and search for "MiniMax H3".
2. Click **Get**, then **Install**, and wait for installation to complete.
3. Open MiniMax H3 from Launchpad. On first start, the app prepares its video models. Wait for the workspace to open.
4. In **Settings**, click **Open the Model Console**. Wait until it shows **Ready** and ComfyUI, the generation engine, shows **up**.

::: tip First generation takes longer
The first generation can take longer while the models load into memory. Follow its progress in **Results**.
:::

## (Optional) Configure a chat model for AI optimization

Write prompts yourself, or let **AI optimize** rewrite them with AI, structured and translated to English. To use **AI optimize**, you need a chat model connected through Router. The steps below use Qwen3.8-27B (llama.cpp).

1. Install "Qwen3.8-27B (llama.cpp)" from Market. When the installation completes, open its Model Console and wait for **Model** to show **Ready** and **Engine** to show **Running**.

   For another model, install its packaged app or follow [Run local LLMs with Engine Base apps](llm-base-apps.md).
2. Open Router from Launchpad, go to **Default models**, and select the Qwen3.8-27B model for `default-chat`. Wait until its row shows **Callable**.
3. In MiniMax H3, go to **Settings** > **AI optimize**, and click **Refresh** to reload the chat models from Router.
4. In **Chat model**, keep **Router default (default-chat)** to follow Router's default, or select a model from the list. Confirm that the status shows **Ready**.

   Models marked **sees images** can use your reference images when rewriting the prompt. With a text-only model, optimization uses the text alone. Selecting a model overrides Router's default for AI optimization.

## Generate a video from text

Use **Text** to start with a description alone. This example creates a five-second fashion shot with an ivory outfit, flowing orange silk, and a sunlit sandstone courtyard. The following sections reuse its frames to continue the shot and create a new scene. Substitute your own subject, setting, and movement.

1. Go to **Create** and select **Text**.
2. In **Prompt**, describe the subject, movement, camera, lighting, and sound. For example:

   ```text
   A cinematic luxury fashion editorial, one continuous shot. An adult woman with short wavy dark hair and small sculptural gold earrings stands in a sunlit sandstone courtyard. She wears an elegant ivory silk dress. Behind her, a long translucent burnt-orange silk ribbon catches a gentle breeze and flows in broad graceful waves, glowing amber where the sunlight passes through it.

   Medium portrait from the waist up, face clearly visible, subject on the right third and flowing fabric filling the left. She slowly turns her face toward the warm sunlight with a calm expression. The camera makes a slow subtle dolly-in.

   Pale sandstone arches, a clear powder-blue sky, warm late-afternoon backlight, soft reflected light on her face, realistic skin and delicate fabric texture, restrained ivory, terracotta and gold palette, shallow depth of field, 35mm film cinematography. The fabric stays behind her and never covers her face.

   Sound: soft breeze and delicate silk rustling. No dialogue, no music, no text, no logos.
   ```

3. Optionally, click **AI optimize** to rewrite and structure your description in English. Review and edit the result before generating.
4. Set the basic generation options:

   | Setting | <nobr>This example</nobr> | How to choose |
   | --- | --- | --- |
   | **Duration** | **5 s** | Start with a short shot to refine the motion. Enter a duration or use a preset. |
   | **Aspect** | **16:9** | Use a wide composition for the subject and flowing fabric. |
   | **Quality** | **720p** | Use **480p** for a smaller preview. |
   | **Video count** | **×1** | Generate one clip while refining your idea. |

5. Optionally, expand **Advanced settings** to adjust generation speed or the seed. You can keep the defaults for this example:

   | Setting | <nobr>This example</nobr> | How to choose |
   | --- | --- | --- |
   | **Speed** | **Quality priority** | MiniMax H3 offers two speed settings:<ul><li>**Quality priority**: 20 generation steps for all three input modes.</li><li>**Fast**: Fewer steps for quicker results, 8 for **Text** and **Frames**, or 4 for **References**.</li></ul> |
   | **Seed** | **Random** | Keep the default for your first generation. |

6. Click **Generate** and wait for the task to complete.
7. Play the result and check the face, fabric, camera movement, and sound.

   <video controls playsinline preload="metadata" style="display: block; width: 100%; aspect-ratio: 16 / 9; object-fit: contain; background: #000;" aria-label="Generated courtyard fashion video">
   <source src="/images/manual/use-cases/minimax-h3-text-result.mp4" type="video/mp4" />
   Your browser does not support embedded video. <a href="/images/manual/use-cases/minimax-h3-text-result.mp4">Download the example video</a>.
   </video>

8. Optionally, click **Reuse** to make another version. The prompt and settings return to the input panel. Adjust them, then click **Generate** again.

## Animate images with Frames

Use **Frames** to animate a photograph, illustration, or frame from a generated video. A start frame sets the opening image, and an optional end frame guides where the shot ends.

1. Go to **Create** and select **Frames**.
2. Add a start frame using either source:

   - An image: Click **Start frame** and upload an image or choose one from the library.
   - A generated video: Open the video and pause at the desired moment. Use **Previous frame** and **Next frame** to select the exact frame, then choose **Grab frame** > **Use as first frame**.

3. Optionally, add an end frame. To use a frame from a generated video, choose **Grab frame** > **Use as last frame**. Keep its subject and composition compatible with the start frame.
4. In **Prompt**, describe how the subject and camera should move and what should stay the same, such as the person's appearance, outfit, and lighting.
5. Choose the duration and quality, then click **Generate**. **Aspect** follows the start frame.
6. When generation finishes, play the result.

### Continue from the last frame

Use **Continue** to load a video's last frame as the start frame of the next clip. This example continues the courtyard video from the text section.

1. Open the finished video and click **Continue** below the player. This switches to **Frames** and adds the video's last frame as **Start frame**.
2. Replace the prompt with what should happen next. For example:

   ```text
   Continue from this frame in one continuous fashion editorial shot. Keep the same woman, short wavy dark hair, gold earrings, ivory silk outfit, and orange scarf. The camera slowly pulls back to reveal more of the sunlit sandstone arches. She gently turns her gaze toward the courtyard while the translucent orange silk flows to the left in the breeze. Preserve the warm golden light and natural skin detail. Sound: soft wind and silk rustling. No dialogue, no music, no text.
   ```

3. Keep **End frame (Optional)** empty for an open-ended continuation. **Aspect** follows the first frame.
4. Set **Duration** to **5 s** and **Quality** to **720p**. For a quicker motion preview, select **Fast** under **Advanced settings** > **Speed**, then click **Generate**.
5. Play the new result and compare its opening with the previous clip's ending. The continuation is a separate video that you can download and join to the first clip in a video editor.

   <video controls playsinline preload="metadata" style="display: block; width: 100%; aspect-ratio: 16 / 9; object-fit: contain; background: #000;" aria-label="Continuation of the courtyard fashion video">
   <source src="/images/manual/use-cases/minimax-h3-frames-result.mp4" type="video/mp4" />
   Your browser does not support embedded video. <a href="/images/manual/use-cases/minimax-h3-frames-result.mp4">Download the example video</a>.
   </video>

## Create a video with References

Use **References** to carry the subject or visual style into a different scene. In this example, a frame from the courtyard video guides a new shot on a seaside terrace.

::: tip Reference limits and multiple inputs
The reference tray accepts up to five images, one video, and one audio clip, with a maximum of 512 MB per file. Reference video and audio clips must be 2–15 seconds long. Click **File formats** beside **Add media** to check supported formats.

When combining inputs, mention each one where you describe its purpose, such as a person image for appearance or a video for motion. Include at least one image or video. Audio alone is not enough.
:::

1. Open the courtyard video from the text section, pause at a clear view of the person, and choose **Grab frame** > **Library only**.
2. Select **References**. Click **Add media** > **From library**, select the saved frame, and click **Choose**. Use **Upload files** instead to start with your own material.
3. In **Prompt**, paste the following description:

   ```text
   Use @[person reference] as the reference for the woman, her short wavy dark hair, gold earrings, ivory silk outfit, and translucent orange scarf. Create a new luxury fashion shot on a white limestone terrace overlooking a calm turquoise Mediterranean sea. She stands on the right of the frame beside a pale stone balustrade, with orange silk flowing gracefully to the left in the sea breeze. The camera slowly glides sideways at eye level as she looks toward the horizon. Clear warm sunlight, luminous natural skin, powder-blue sky, elegant ivory and terracotta palette, realistic fabric, one continuous shot. Sound: gentle sea waves and soft wind. No dialogue, no music, no text or logos.
   ```

4. Replace `@[person reference]` with an image mention: delete the placeholder, type `@` in its place, and select the reference image you added.
5. Set **Aspect** to **16:9**, **Duration** to **5 s**, and **Quality** to **720p**. Optionally, set **Speed** to **Fast** under **Advanced settings** for a quicker preview.
6. Click **Generate** and wait for the task to complete. Open the result and compare the person's face, outfit, and scarf with the reference.

   <video controls playsinline preload="metadata" style="display: block; width: 100%; aspect-ratio: 16 / 9; object-fit: contain; background: #000;" aria-label="Fashion video on a seaside terrace generated from a reference image">
   <source src="/images/manual/use-cases/minimax-h3-reference-result.mp4" type="video/mp4" />
   Your browser does not support embedded video. <a href="/images/manual/use-cases/minimax-h3-reference-result.mp4">Download the example video</a>.
   </video>

## Find and download your videos

**Create** groups your results by generation task, and **Library** stores your videos and saved frames.

### Find videos

First select **My space** or the project containing your video. Then choose where to search based on what you remember:

- By prompt: Go to **Create** and use **Search prompts** in **Results**. Use **Filters** to narrow the results.
- By name: Go to **Library**, select **Videos**, and use **Search names**. Use the source filter to narrow the results.

### Download videos

- A single video: Open it from **Results** or **Library**, then click **Download** below the player.
- Multiple videos: Go to **Library**, select **Videos**, select the checkboxes for the videos you want, and click **Download**.

## Organize and share your work

Everything you create starts in **My space**, visible only to you. Projects let you group related videos and reference media, share them with collaborators, and archive finished work.

### Create a project

Projects keep related videos and reference media organized, and let you share a specific set with the people who need it. This example creates one for the courtyard fashion videos.

1. Open the space selector at the top of the sidebar and click **New project**.
2. Enter a name, such as `Courtyard fashion`.
3. Under **Who can open it**, keep **Invited people** to control who can access the project.
4. Click **Create**. The app switches to the new project, where new work will be saved.

### Move existing videos into a project

Move videos you created earlier into a project to organize them. A moved video leaves **My space** and appears in the project's **Library**. This example moves the courtyard video from **My space**.

1. Switch to **My space** and open **Library**.
2. On the video card, open **More** > **Share to project…**.
3. Select the destination project.
4. Switch to that project and open **Library** to find the video.

### Share a project

The collaborator must be a user on the same Olares. If they are not listed in Olares **Settings** > **Users**, ask an administrator to add their existing Olares ID and have them complete account setup before opening the app.

1. Switch to the project and click **Share** in the sidebar.
2. Keep **Invited people** selected.
3. Enter the part of the collaborator's Olares ID before `@`, and select a role:

   | Role | Permissions |
   | --- | --- |
   | **View** | View and download project media. Cannot add, delete, or move work. |
   | **Edit** | View and download project media, create and add work, and delete or move their own work. Cannot delete or move others' work, or manage project settings or access. |
   | **Manage** | View, download, create, and add work. Delete or move anyone's work in the project, and manage project settings and access. |

   Moving work to another project requires **Edit** or **Manage** access to the destination. Archived projects do not allow adding, deleting, or moving work, regardless of role.

4. Click **Invite**. Check that the user appears in the people list with the selected role.
5. Have the collaborator open MiniMax H3 with their own account, select the project from the space selector, and open **Library** to view its media. Refresh the page if the project has not appeared yet.
6. To change a collaborator's role or stop sharing with them, open **Share** and use the role menu or **Remove** beside their name. Project creators and users with **Manage** access can do this.

### Rename or archive a project

Rename a project when its focus changes. Archive a finished project to keep it out of the way. These actions require creator or **Manage** access.

1. Switch to the project, then open the space selector and choose **Project settings**.
2. Do one of the following:

   - To rename it, edit **Name** and click **Save**.
   - To archive it, click **Archive**. The project becomes read only, and its media remains available to view and download.
   - To resume an archived project, expand **Archived** in the space selector, open the project, and choose **Project settings** > **Unarchive**.

## FAQs

### Why is the first generation taking longer?

The app loads its models before generating. Check **Settings** > **Open the Model Console** if model preparation has not finished, and follow the task status in **Results**. Higher resolution and longer clips also take more work.

### Why is Generate unavailable in References mode?

Add at least one reference image or video and enter a prompt. Check the file count, size, and duration limits shown beside **Add media**.

### Can I adjust the underlying workflow?

Open **Settings** and find **Open workflows in ComfyUI**. Choose the workflow for **Text**, **Frames**, or **References**, including its fast variant when needed, to open the node editor.

### What is the difference between MiniMax H3 and FastH3?

MiniMax H3 offers two speed settings:

- **Quality priority**: Uses 20 generation steps for **Text**, **Frames**, and **References**.
- **Fast**: Uses Lightning LoRA to reduce generation time, with 8 steps for **Text** and **Frames**, or 4 steps for **References**.

FastH3 is a separate app that uses eight-step distilled models. Choose MiniMax H3 when you want to try ideas quickly, then spend more time on a version you plan to keep. Choose FastH3 when your priority is to try many different prompts and movements quickly. Both support text, frames, and reference media.

## Learn more

- [Generate and edit images with Qwen Image 2.1](qwen-image-2.1.md): Prepare images to animate or use as visual references.
<!-- Uncomment after https://github.com/beclab/Olares/pull/4519 is merged.
- [Generate videos with FastH3](fasth3.md): Try more prompts and movements quickly with eight-step distilled models.
-->
- [Olares Router](olares-router.md): Manage the chat model used for prompt optimization.
- [MiniMax H3 time and VRAM calculator](https://www.olares.com/benchmarks/tools/minimax-h3-estimator): Select a model variant to estimate video generation time and GPU memory requirements on Olares One.
- [Local AI benchmarks](https://www.olares.com/benchmarks/): Compare measured performance and explore output samples across models and hardware.
