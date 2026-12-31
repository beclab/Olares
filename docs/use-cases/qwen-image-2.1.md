---
outline: [2, 3]
description: Install Qwen Image 2.1 on Olares, connect a chat model for prompt enhancement, and generate, edit, extend, and download images locally.
head:
  - - meta
    - name: keywords
      content: Olares, Qwen Image 2.1, AI image generation, reference images, image editing, inpainting, transparent PNG
app_version: "0.1.29"
doc_version: "1.2"
doc_updated: "2026-12-14"
---

# Generate and edit images with Qwen Image 2.1

Qwen Image 2.1 is an image creation app maintained by Olares. It runs the Qwen Image 2.1 model locally to generate pictures from text and edit existing images. You can combine reference images, change a selected area, extend a composition, and remove backgrounds through a visual interface.

## Learning objectives

- Install the app and download its image models.
- Configure a chat model for AI prompt enhancement.
- Create a product image, then refine its colors, composition, and background.
- Find, reuse, and download your results.
- Organize images in projects and collaborate with other Olares users.

## Prerequisites

- Olares 1.12.8 or later and an administrator account for installation and model configuration.
- An NVIDIA GPU supported by the app. The package requests 22 GiB of GPU memory and 32 GiB of system memory.
- Space for the app, generated images, and model weights. The default INT8 weights require approximately 25 GB of downloads.

## Install the app and prepare the image models

1. Open Market and search for "Qwen Image 2.1".
2. Click **Get**, then **Install**, and wait for installation to complete.
3. Open Qwen Image 2.1 from Launchpad. On first start, the app downloads the INT8 image models by default. Wait for the download screen to finish and the workspace to open.
4. In **Settings** > **Models**, check that the INT8 weights show **Installed**. Click **Open the Model Console** to view file download progress and checksums. Once the models have downloaded and the generation service is ready, you can submit your first task.

The examples below use INT8. To try NVFP4, download its weights in **Settings** > **Models**, then select that precision when generating an image.

::: tip INT8 and NVFP4
INT8 and NVFP4 are two formats of the model weights. INT8 is the default and balances image quality, generation speed, and GPU memory use. NVFP4 is a third-party format that needs less GPU memory and generates faster, with some loss of image quality.
:::

## Configure a chat model for AI enhancement

Use your own prompts directly to generate and edit pictures, or connect a chat model to refine your descriptions with **AI enhance**.

This guide uses [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4), a local chat model that can also receive reference images.

1. Install "Glimmer 1.5 NVFP4 (Basalt)" from Market. When the installation completes, open its Model Console and wait for **Model** to show **Ready** and **Engine** to show **Running**.

   For another model, install its packaged app or follow [Run local LLMs with Engine Base apps](llm-base-apps.md).

2. Open Router from Launchpad, go to **Default models**, and select the chat model for `default-chat`.
3. Return to Qwen Image 2.1, go to **Settings** > **AI optimize**, and click **Refresh** to reload the chat models from Router.
4. In **Chat model**, keep **Router default (default-chat)** to follow Router's default, or select a specific model from the list. Confirm that the status shows **Ready**.

   Models marked **sees images** can use your reference images when rewriting the prompt. With a text-only model, enhancement uses the text alone. A specific model selection applies independently of Router's default.

## Create and edit images

Use the coffee mug examples below to create a product photograph and adapt it for different uses. Substitute your own product and desired changes as needed.

### Generate an image from text

1. Select **My space** from the workspace selector, go to **Apps**, and select **Generate image**. For a new image from text alone, remove any existing reference images with their remove buttons.
2. Enter a description in **Prompt**. For example:

   ```text
   A clean product photograph of a matte teal ceramic coffee mug on a warm ivory tabletop, soft morning window light from the left, a few coffee beans beside the mug, minimalist composition, no text, no logo.
   ```

3. Optionally, click **AI enhance** to refine your description. Review the rewritten prompt and edit any details you do not want before generating.
4. Optionally, to enhance without translating or to translate only, click the arrow beside **AI enhance** and select **Enhance, keep the language** or **Translate to English only**.
5. Set **Aspect** to **1:1** and **Images** to **1**.
6. Under **Advanced settings**, set the remaining options:

   | Setting | This tutorial | How to choose |
   | --- | --- | --- |
   | **Resolution** | **1K** | Select 2K when generating a higher-resolution version. |
   | **Precision** | **INT8** | Keep the default. |
   | **Speed** | Quality priority | Fixed when generating from text. |
   | **Seed** | Random | Lock a seed to compare prompt changes from the same starting point.

7. Click **Generate** and wait for the task to complete. Open the result to preview it.

### Edit an existing image

Use a text instruction to change an image while keeping its composition. For example, make a second color option for the same mug.

1. Open the generated mug image and click **Edit**. It becomes the first reference image, and the aspect setting changes to **Image 1**.
2. Describe the change and what should remain unchanged:

   ```text
   Change only the mug color to terracotta orange. Keep its shape, handle, position, the coffee beans, tabletop, lighting and framing unchanged.
   ```

3. Keep **Aspect** set to **Image 1**, then click **Generate**.
4. Open the result and click the **Compare with the original** icon in the top-right corner. Move the divider to inspect the edited and original areas.

      ![Compare the original teal mug with the edited orange mug](/images/manual/use-cases/qwen-image-2.1-edit-compare.jpg#bordered)

5. To start with your own photo, select **Generate image**, use **Add images** to upload it or choose it from the library, and select **Image 1** for the aspect. The first reference is the image being edited.

### Create a new composition from references

Reference generation combines elements from images into a new composition. Add references in the input panel and choose an output ratio for the new image.

1. Go to **Apps**, select **Generate image**, and add your reference images. You can add up to 10, including images already in **Library**.
2. Open a reference thumbnail to set its **Image role**, such as **Product**, **Person**, **Style**, or **Scene**. For a mug photograph, choose **Product** to indicate which design to preserve.
3. In **Prompt**, type `@` and select an image from the list. Refer to each image where you explain how it should be used. For example, identify the mug image and a café interior image, then ask for the mug on a table in that café.

   ```text
   Place the mug from @[product reference] on a table in @[café reference]. Put it near the center of the table, fully on the surface and away from the edge, at a size that looks natural in the scene. Keep the mug's color, shape and handle. Use warm morning light and leave empty space on the right for a headline. Do not add text.
   ```

   Insert each image reference by typing `@`, replacing the bracketed placeholder.

4. Select an output ratio, such as **16:9** for a wide composition.
5. Choose the resolution and image count, then click **Generate**. Check the product's shape and details in the result before using it.

      ![Compose a new image from a product reference and a café scene reference](/images/manual/use-cases/qwen-image-2.1-references-compose.jpg#bordered)

### Change a selected area

Use **Inpaint** for a change limited to part of an image, such as removing the coffee beans beside the mug.

1. Open the orange mug result and click **Inpaint**.
2. Click **Paint mask**. Paint over the coffee beans and their immediate shadows, leaving enough room for the change to blend into the surroundings. Adjust **Size**, use **Eraser** to refine the selection, or use **Undo** and **Clear** to correct it.
3. Click **Done**. The input panel now offers **Edit mask** and **Remove mask**.
4. Under **What should change**, enter:

   ```text
   Remove the coffee beans and fill their area with the same warm ivory tabletop texture. Keep the mug and the rest of the photograph unchanged.
   ```

5. Click **Apply edit**. When the result is ready, compare it with the original and inspect the selection's edges.

      ![Paint over the coffee beans before applying the edit](/images/manual/use-cases/qwen-image-2.1-inpaint-mask.jpg#bordered)

### Extend the composition

Use **Extend** to make room around an existing image, such as adding space for a headline beside the mug.

1. Open the image and click **Extend**. To start from **Apps** instead, add a **Source image** and use **Adjust position and size** to open the same canvas editor.
2. In the canvas editor, choose **16:9**, or choose **Same shape** and a multiplier such as **1.5x**, **2x**, or **3x** to expand in the original proportions.
3. Drag the original image within the canvas to control where new content is added. For space on the right, move the original toward the left. Check the preview and displayed dimensions.
4. Click **Extend** in the editor to submit the task.
5. Open the result and inspect the join between the original and the new area. If the new area does not match the original background, retry with a smaller expansion, or use **Inpaint** to fix the junction.

      ![Extend the mug image to a wide composition and compare the result with the original](/images/manual/use-cases/qwen-image-2.1-extend.jpg#bordered)

### Remove a background

1. Open the image and click **Remove background**.
2. Confirm the intended picture appears under **Source image**, then click **Remove background** in the input panel.
3. Open the completed result. The checkerboard indicates transparent areas. Inspect fine edges and the inside of the mug handle.
4. Click **Download** to save the PNG with transparency.

      ![The mug and coffee beans on a transparent background](/images/manual/use-cases/qwen-image-2.1-remove-background.jpg#bordered)

### Continue from a result

Open a result and the actions below it let you carry the work forward:

| Action | Use |
| --- | --- |
| **Use as source image** | Add the result as an input to another composition. |
| **Edit** | Make a described change to this image. |
| **Inpaint**, **Extend**, **Remove background** | Start the corresponding tool with this image, the same as on the **Apps** page. |
| **Generate variations** | Generate alternatives from the same prompt and settings with new random seeds. |
| **Reuse settings** | Return the prompt and generation settings to the input panel so you can change them before submitting another task. |

## Find and download your work

Besides **Apps**, two more pages manage your work. The **Image** page groups your results by generation task, and **Library** collects your assets. Both pages support search and download.

- **Search on Image**: Go to **Image** and use **Search prompts** to find a generation by its description, or narrow results by type and date with **Filters**.
- **Search on Library**: Go to **Library** and use **Search names** to find an asset.
- **Download from either page**: Open an image and click **Download**. To download several at once, select their checkboxes and click **Download**.

## Use personal and project spaces

Select **My space** from the workspace selector to find your private generation tasks, uploads, and results. Use a project to organize related images and reference materials. You can restrict access to invited collaborators or make the project available to everyone on your Olares.

In this example, create a project for the coffee mug images you generated earlier.

### Create a project

1. Open the workspace selector at the top of the sidebar and click **New project**.
2. Enter `Coffee mug campaign` as the project name, select **Invited people** under **Who can open it**, and click **Create**.

Qwen Image 2.1 switches to the new project and saves new work there.

### Move an image into the project

1. Switch to **My space** and open **Library**. On the coffee mug image card, choose **More** > **Share to project…** and select `Coffee mug campaign`.
2. Switch to `Coffee mug campaign` and open **Library** to find the image. The image is now stored in the project and no longer appears in **My space**.

### Invite collaborators

Before you invite someone, check that they have an account on the same Olares and appear under **Settings** > **Users**. If they’re missing, ask an administrator to add their Olares ID, then ask the collaborator to complete account setup.

1. Open the project and click **Share** in the sidebar.
2. Keep **Invited people** selected. Choose the collaborator from the **Olares user name** dropdown, select a role, and click **Invite**. Check that they appear in the people list with the selected role.

   | Role | Permissions |
   | --- | --- |
   | **View** | View and download project images. |
   | **Edit** | View, download, and add images. Move or delete only their own images. |
   | **Manage** | View, download, and add images. Move or delete any project image. Manage project settings and access. |

3. Ask the collaborator to open Qwen Image 2.1 with their own account, select the project from the workspace selector, and open **Library**. If the project is missing, ask them to refresh the page.
4. To change a collaborator’s role or remove them from the project, open **Share** and select a new role or click **Remove** beside their name. Only project creators and collaborators with **Manage** access can do this.

### Rename or archive a project

Project creators and collaborators with **Manage** access can rename or archive a project.

1. Open the project and choose **Project settings** from the workspace selector.
2. Choose one of the following actions:

   - To rename the project, edit **Name** and click **Save**.
   - To archive the project, click **Archive**. The project becomes read-only. Its images remain available to view and download.
   - To resume work on an archived project, expand **Archived** in the workspace selector, open the project, and choose **Project settings** > **Unarchive**.

## Common issues

### Why can't I generate images after opening the app?

Open **Settings** > **Models** and the Model Console to check download and startup progress. Once the weights show **Installed** and the generation service is ready, submit your task.

### How do I resolve "No chat model in Router"?

Confirm that the chat model is available in Router, then click **Refresh** under **AI optimize** in the app's **Settings**. While setting up enhancement, you can enter your own prompts to generate images.

### What should I do if prompt enhancement reports a lost image reference?

The app keeps the original prompt. Continue with that prompt, or simplify it and try enhancement again. Check that the rewritten prompt references the intended images before generating.

### How do I preserve the composition when editing an image?

Place the image you want to edit first in the reference tray and set **Aspect** to **Image 1**. To change a specific area, use **Inpaint** and paint a mask over that area.

### What should I do if generation runs out of GPU memory?

Read the failed task's error message, then try generating at **1K** with fewer reference images.

## Learn more

- [Create videos with sound using MiniMax H3](minimax-h3.md): Animate your images or create videos from text and reference media.
- [Create images and videos with Lares](lares-creative-studio.md): Use Qwen Image 2.1 and MiniMax H3 in a conversation.
- [Run local LLMs with Engine Base apps](llm-base-apps.md): Prepare another local chat model for prompt enhancement.
- [Olares Router](olares-router.md): Manage the models available to Olares apps.
