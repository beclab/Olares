---
outline: [2, 3]
description: Generate, edit, and organize images with MOSS Image on Olares.
head:
  - - meta
    - name: keywords
      content: Olares, MOSS Image, OpenMOSS, local AI image generation, poster design, text rendering, inpainting, project sharing
app_version: "0.1.14"
doc_version: "1.0"
doc_updated: "2026-12-07"
---

# Generate and edit images with MOSS Image

MOSS Image is an image creation app maintained by Olares. It runs OpenMOSS’s MOSS-Image model locally on your device. The model is designed to render readable text in images and follow layout instructions. You can generate images from text or use reference images to guide the result. In the visual workspace, you can revise a design, repaint a selected area, extend the canvas, or remove the background.

To refine a prompt with **AI enhance**, connect a chat model through Router.

## Learning objectives

- Install the app and download its image models.
- Configure a chat model for AI prompt enhancement.
- Generate an image with specified lettering, revise its text and layout, and recolor a selected area.
- Find and download an image, then share it with collaborators in a project.

## Prerequisites

- Olares 1.12.8 or later and an administrator account for installation.
- A supported NVIDIA GPU. The app package requests 2 CPU cores, 16 GiB of system memory, and 19 GiB of GPU memory.
- Space for the app, generated images, and model weights. Market lists 2 GiB of disk space for the app. The default INT8 model and supporting files require a separate 13.30 GB download.

## Install the app and prepare the image models

1. Open Market and search for "MOSS Image".
2. Click **Get**, then **Install**, and wait for installation to complete.
3. Open MOSS Image from Launchpad. On first launch, the app downloads the default INT8 model and supporting files.
4. Go to **Settings** > **Models** and click **Open the Model Console** to check download progress. When the download finishes, confirm that **INT8 · official** shows **Installed** on the **Models** page. Start generating when the console shows **Ready** and ComfyUI is running.

The examples below use **INT8 · official**. To try NVFP4, download its weights under **Settings** > **Models**, then select **NVFP4 · third-party** under **Advanced settings** > **Precision**.

::: tip INT8 and NVFP4
**INT8 · official** is the default and uses 8-bit integer weights. **NVFP4 · third-party** uses a third-party conversion to NVIDIA’s 4-bit floating-point format. Its model files are smaller.
:::

## Configure a chat model for AI enhancement

You can submit the prompts in this guide directly. To refine your own prompts with **AI enhance**, connect a chat model through Router.

1. If you need a local chat model, install a packaged app such as Qwen3.8-27B (llama.cpp) from Market. In its Model Console, wait for **Model** to show **Ready** and **Engine** to show **Running**.

   For other models, see [Run local LLMs with Engine Base apps](llm-base-apps.md).

2. Open Router from Launchpad. Under **Default models**, select the model for `default-chat`.
3. In MOSS Image, open **Settings** > **AI optimize** and click **Refresh**.
4. Under **Chat model**, keep **Router default (default-chat)** or select an available model.

## Create and edit images

Create a vintage-style poster for a night hike. The first prompt centers the title at the top and the time at the bottom. Then change the event time and layout, and use **Inpaint** to recolor the crescent moon.

### Generate an image from text

1. In the sidebar, click **Apps**, then select **Generate image**. Leave **Reference images** empty.
2. Enter the poster description in **Prompt**. The quoted text gives the title and time.

   ```text
   Create a square vintage screen-printed poster for a night hike. Center the exact title "MOON WALK" at the top in large ivory capitals. Center the exact line "SATURDAY 8 PM" at the bottom in smaller ivory capitals. Between the two lines, place one orange crescent in an open patch of midnight-blue sky above dark pine trees. Leave space between the moon, trees, and lettering. Use only the two quoted lines of text.
   ```

3. Leave **Aspect** at **Auto · 1:1** and set **Images** to **1**. Under **Advanced settings**, use the following settings.

   | Setting | This tutorial | How to choose |
   | --- | --- | --- |
   | **Resolution** | **2MP** | Choose 1MP to draft a layout. |
   | **Precision** | **INT8 · official** | Keep the default. |
   | **Speed** | **Quality priority** | Fixed when generating from text. |
   | **Seed** | **Random** | Lock a seed to compare prompt changes from the same starting point. |

4. Click **Generate**. When the poster appears under **Image**, open it and check that the title reads "MOON WALK" and the time reads "SATURDAY 8 PM". Look for clear sky around the crescent so you can select it easily later.

   ![Original poster with a centered title, an orange crescent, and the time SATURDAY 8 PM](/images/manual/use-cases/moss-image-layout-result.png#bordered)

### Revise a prompt and generate a new image

1. Open the initial poster and click **Reuse settings** to load its prompt and generation settings.
2. Replace the prompt with the version below. The revised poster moves the event to Sunday at 7 PM, places the title and time on the left, and moves the crescent to the upper right.

   ```text
   Create a square vintage screen-printed night-hike poster. Place "MOON WALK" in large ivory capitals at the upper left. Put "SUNDAY 7 PM" at the lower left, aligned with the title. Place one orange crescent in the upper right of a midnight-blue sky, above dark pine trees. Use only the two quoted lines and leave a clear margin around them.
   ```

3. Keep **Aspect** at **Auto · 1:1**, **Resolution** at **2MP**, and **Images** at **1**, then click **Generate**. Open the new poster and check `SUNDAY 7 PM` and the placement of each line. Generating a revised poster can also change the sky and trees.

   ![Revised poster with MOON WALK and SUNDAY 7 PM aligned on the left](/images/manual/use-cases/moss-image-new-layout.png#bordered)

### Change a selected area

1. Open the original "SATURDAY 8 PM" poster and click **Inpaint**.
2. Click **Paint mask**. Use **Brush** to cover the entire burnt-orange crescent, including its tips. Leave the surrounding sky, pine trees, and lettering outside the mask.
3. Click **Done** to confirm the mask.
4. Under **What should change?**, enter the following prompt.

   ```text
   Change the selected crescent from orange to pale pink. Keep its shape, size, position, and matte screen-printed texture.
   ```

5. Click **Apply edit**. Open the result and check that the pink reaches both tips of the crescent. Compare the surrounding sky and the title and time with the source poster.

   ![Original Saturday poster after repainting the orange crescent pale pink](/images/manual/use-cases/moss-image-inpaint-pink-crescent.png#bordered)

### Continue from a result

Open a generated image. The actions below the image let you reuse it or its settings.

| Action | Use |
| --- | --- |
| **Use as reference** | Add the result to **Reference images** for another task. |
| **Edit** | Use the result as the source for a text-guided edit. |
| **Inpaint**, **Extend**, **Remove background** | Open the selected tool with the result as its source. |
| **Generate variations** | Generate alternatives using the same prompt and settings with new random seeds. |
| **Reuse settings** | Load the prompt and settings into the input panel so you can adjust them before generating. |

## Find and download your work

- **Find a generation task**: On **Image**, select **Search prompts** and enter text from the prompt, such as `MOON WALK`. Use **Filters** to narrow the results.
- **Find an asset**: Open **Library** to browse uploads and generated images.
- **Download a result**: Open an image on **Image** and click **Download**, or use the download button on the thumbnail.

## Organize and share your work

Use a project to keep related generated images and reference images together. In this example, move the original MOON WALK poster into a project and share it with collaborators.

### Create a project

1. Open the space selector at the top of the sidebar and click **New project**.
2. Enter a project name, such as `Night hike posters`.
3. Under **Who can open it**, keep **Invited people** selected.
4. Click **Create**. MOSS Image switches to the new project. Images you generate in that project are saved there.

### Move an existing image into a project

1. Switch to **My space**, open **Library**, and find the original MOON WALK poster (`SATURDAY 8 PM`).
2. On the image card, click **More** > **Share to project…**.
3. Select `Night hike posters`.
4. Switch to the project and open **Library** to confirm the poster has moved. It no longer appears in the **Library** in **My space**.

### Share a project

Each collaborator needs an active account on the same Olares instance. If their account is missing from **Settings** > **Users** in Olares, ask an administrator to add their existing Olares ID. Invite them to the project once they activate the account.

1. Switch to the project and click **Share** in the sidebar.
2. Keep **Invited people** selected.
3. Enter the part of the collaborator’s Olares ID before `@`, then select a role:

   | Role | Permissions |
   | --- | --- |
   | **View** | View and download project assets. |
   | **Edit** | View, download, and add project assets. Move or delete only assets they added. |
   | **Manage** | View, download, and add project assets. Move or delete assets added by any member and manage project settings and access. |

4. Click **Invite**. Confirm that the collaborator appears in the member list with the correct role.
5. Ask the collaborator to open MOSS Image with their own account, select the project from the space selector, and open **Library**. If the project does not appear, ask them to refresh the page.

The project creator and collaborators with the **Manage** role can change a member’s role in **Share** or click **Remove** next to the member’s name to revoke access.

### Rename, archive, or restore a project

The project creator and collaborators with the **Manage** role can perform these actions.

1. Switch to the project, open the space selector, and select **Project settings**.
2. Choose an action:

   - **Rename**: Update **Name**, then click **Save**.
   - **Archive**: Click **Archive**. The project becomes read-only, but members can still view and download images.
   - **Restore**: Expand **Archived** in the space selector, open the project, and select **Project settings** > **Unarchive**.

## Common issues

### Why is Generate unavailable?

For text-to-image generation, enter a description in **Prompt**. If the app is still preparing models, check **Settings** > **Models** and **Model Console**.

### Why is AI enhance unavailable?

Check that a chat model is available in Router. Under **Settings** > **AI optimize** in MOSS Image, click **Refresh**. You can generate directly with the original prompt while setting up enhancement.

### What if the text in a generated image is incorrect?

Put each line in quotation marks and specify its placement. Generate another poster and check the lettering before downloading. For a change confined to one area, use **Inpaint** and inspect the result at full size.

## Learn more

- [Generate and edit images with Qwen Image 2.1](qwen-image-2.1.md): Explore another local image app with reference-based editing.
- [Run local LLMs with Engine Base apps](llm-base-apps.md): Prepare another local chat model for prompt enhancement.
- [Olares Router](olares-router.md): Manage the models available to Olares apps.
