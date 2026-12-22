---
outline: [2, 3]
description: Install H3 Image on Olares and use it to generate, edit, and download product images.
---

# Generate and edit images with H3 Image

H3 Image is an image creation app maintained by Olares. It runs MiniMax H3 Image locally on Olares to generate images from text and edit existing images. In the visual workspace, you can combine reference images, repaint selected areas, extend the canvas, and remove backgrounds.

AI prompt enhancement uses a chat model available through Router to refine your prompts.

## Learning objectives

- Install the app and download its image models.
- Configure a chat model for AI prompt enhancement.
- Generate a product photo, then recolor the product, combine reference images, and remove the background.
- Find, reuse, and download your results.

## Prerequisites

- Olares 1.12.8 or later and an administrator account for installation and model configuration.
- An NVIDIA GPU supported by the app. The package requests 22 GiB of GPU memory and 8 GiB of system memory.
- Space for the app, generated images, and model weights. The default W4A8 weights and supporting files require approximately 29 GB of downloads.

## Install the app and prepare the image models

1. Open Market and search for "H3 Image".
2. Click **Get**, then **Install**, and wait for installation to complete.
3. Open H3 Image from Launchpad. On first launch, the app automatically downloads the default W4A8 model and supporting files. The workspace opens when the download is complete.
4. Go to **Settings** > **Models** and confirm that W4A8 shows **Installed**. Click **Open the Model Console** to view the download progress for each file. Once the model files are downloaded and the generation service is ready, you can submit your first task.

The examples below use W4A8. To try INT8, download it under **Model sets** in Model Console. When generating an image, go to **Advanced settings** > **Precision** and select **INT8**.

:::tip W4A8 and INT8

W4A8 and INT8 are the two model precision options in H3 Image. W4A8 is the default and requires approximately 29 GB of downloads on first launch, including supporting files. Model Console lists the optional INT8 download at approximately 49 GB.

:::

## Configure a chat model for AI enhancement

You can enter your own prompts to generate or edit images. To refine a prompt with **AI enhance**, connect a chat model through Router.

This guide uses [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) as an example. If you already have a chat model available in Router, skip to step 2.

1. To use the example model, install "Glimmer 1.5 NVFP4 (Basalt)" from Market. Open its Model Console and wait for **Model** to show **Ready** and **Engine** to show **Running**.

   To use a different model, install its packaged app from Market or follow [Run local LLMs with Engine Base apps](./llm-base-apps.md).

2. Open Router from Launchpad. Under **Default models**, select the chat model for `default-chat`.
3. In H3 Image, go to **Settings** > **AI optimize** and click **Refresh** to reload the models from Router.
4. Under **Chat model**, keep **Router default (default-chat)** to use Router’s default model, or select a specific model for H3 Image. Check that the selected model is available.

   A model marked **sees images** can use your reference images when rewriting a prompt. A text-only model uses the prompt text alone. If you select a specific model, H3 Image uses that selection independently of Router’s default.

## Create and edit images

Start by generating a product photo of a table lamp. Use that photo to try two edits. Recolor the lampshade, then use the original photo to place the lamp on a desk.

### Generate an image from text

1. In the H3 Image sidebar, click **Apps**, then select **Generate image**. Leave **Reference images** empty.
2. Enter the following description in **Prompt**.

   ```text
   A catalog product photograph of one table lamp, matte forest-green hemispherical shade, slim brushed brass stem and circular brass base. Entire lamp centered on a light gray tabletop against a warm white wall. Soft light from the left, shadow to the right.
   ```

3. Optionally, click **AI enhance** to refine your description. Review the rewritten prompt and edit any details you do not want before generating.
4. Below the **Prompt** field, set **Aspect** to **Auto · 1:1** and **Images** to **1**.
5. Expand **Advanced settings** and use the settings below.

   | Setting | This tutorial | How to choose |
   | --- | --- | --- |
   | **Resolution** | 2K | Fixed at 2K in H3 Image. |
   | **Precision** | W4A8 · smaller | Keep the default. To use INT8, download the INT8 model first. |
   | **Speed** | Quality priority | Fixed when generating from text. |
   | **Seed** | Random | Lock a seed to compare prompt changes from the same starting point. |

6. Click **Generate** and wait for the task to complete. You can check progress in **View queue**.
7. On the **Image** page, click the result thumbnail. Check that the whole lamp fits in the frame.

   ![Generated green table lamp](/images/manual/use-cases/h3-image-green-lamp.png#bordered)

### Edit an existing image

Change the lampshade from forest green to brick red while keeping the original framing and lighting.

1. Open the lamp photo and click **Edit**. The photo appears as the first reference image in the **Generate image** panel.
2. Describe the change in **Prompt**. Name both the part to recolor and the details you want to preserve.

   ```text
   Change only the forest-green lampshade to matte brick red. Preserve the shade shape and highlights, brass stem and base, tabletop, framing, background and shadow direction.
   ```

3. Leave **Aspect** set to **Image 1** to keep the photo’s original aspect ratio. Set **Images** to **1** and click **Generate**.
4. Open the result and compare it with the original. Check that the shade has changed color and that its outline and shadow are preserved.

   ![Table lamp with a brick-red shade](/images/manual/use-cases/h3-image-recolor-lamp.png#bordered)

### Create a new composition from references

Place the green lamp from the first example into a separate desk photo.

1. Under **Reference images** in **Generate image**, add the green lamp first and the desk photo second. You can add up to 10 images, each up to 512 MB.
2. Use the example prompt below. Type `@` and select the corresponding image to replace each bracketed placeholder.

   ```text
   Place the table lamp from [lamp reference] on the desk in [desk reference]. Maintain the lamp's forest-green shade, slim brass stem, and round brass base. Ensure the lamp's size and perspective match the desk, with the base resting flat on the surface.
   ```

3. Set **Aspect** to **Image 1** to use the aspect ratio of the first reference image.
4. Set **Images** to **1** and click **Generate**.
5. Open the result. Compare the shade outline with the reference and check that the base rests flat on the desk.

   ![Table lamp placed on a wooden desk](/images/manual/use-cases/h3-image-reference-composition.png#bordered)

### Change a selected area

Use **Inpaint** to change the finish of the lampshade.

1. Open the lamp image and click **Inpaint**.
2. Click **Paint mask**. Use the brush to cover the lampshade, leaving the brass stem and background outside the mask.
3. Click **Done** to confirm the mask.
4. Under **What should change?**, enter the following prompt.

   ```text
   Give the selected shade a brushed copper finish.
   ```

5. Click **Apply edit**. Open the result and inspect the rim of the shade to check that the copper finish stays within the selected area.

   ![Selected lampshade edited with Inpaint](/images/manual/use-cases/h3-image-inpaint-shade.png#bordered)

### Extend the composition

Use **Extend** to add space around an image. In this example, extend the wall to the left of the lamp to leave room for a headline.

1. Open the image of the green lamp on the desk and click **Extend**.
2. Resize the source image on the canvas and drag it to the right to leave room for more wall on the left. Check the preview dimensions.
3. Click **Extend** to submit the task. This action requires no prompt.
4. Open the result. Check that the new area is filled and that the wall and shadows blend across the original edge. If the exported image contains a gray border, start again from the source image and try extending a smaller area.

   ![Extended desk scene](/images/manual/use-cases/h3-image-extend-desk.png#bordered)

### Remove a background

1. Open the image and click **Remove background**.
2. Check the source image, then click **Remove background** in the input panel.
3. Preview the result and check that the slim stem and the base are intact. Click **Download** to save it.

   ![Table lamp after background removal](/images/manual/use-cases/h3-image-remove-background.png#bordered)

### Continue from a result

Open a generated image to access the actions below it.

| Action | Use |
| --- | --- |
| **Use as reference** | Add the result as an input to another composition. |
| **Edit** | Make a described change to this image. |
| **Inpaint**, **Extend**, **Remove background** | Start the corresponding tool with this image, the same as on the **Apps** page. |
| **Generate variations** | Generate alternatives from the same prompt and settings with new random seeds. |
| **Reuse settings** | Return the prompt and generation settings to the input panel so you can change them before submitting another task. |

## Find and download your work

The **Image** page groups results by generation task. **Library** keeps your uploads and generated images together.

- On **Image**, use **Search prompts** to find a task by its prompt. Use **Filters** to narrow the results.
- In **Library**, browse your images and select one to preview or reuse.
- To download one image, click the download button on its thumbnail or open the image and click **Download**. To download all results from one task, click **Download** on its task card on the **Image** page.

## Organize and share your work

Use projects to keep related generated images and reference images together. You can invite users on the same Olares instance to view or edit project assets, then archive the project when the work is complete. In this example, move the brick-red lamp image you generated earlier into a project for product images.

### Create a project

1. Open the space selector at the top of the sidebar and click **New project**.
2. Enter a project name, such as `Desk lamp product images`.
3. Under **Who can open it**, keep **Invited people** selected to restrict access to invited members.
4. Click **Create**. H3 Image switches to the new project. Images you generate in that project are saved there.

### Move an existing image into a project

1. Switch to **My space**, open **Library**, and find the brick-red lamp image you generated earlier.
2. On the image card, click **More** > **Share to project…**.
3. Select `Desk lamp product images`.
4. Switch to the project and open **Library** to confirm the image is there. After the move, the image no longer appears in the **Library** in **My space**.

### Share a project

Collaborators must have an active account on the same Olares instance. If a collaborator does not appear under **Settings** > **Users** in Olares, ask an administrator to add the collaborator’s existing Olares ID, then have the collaborator activate their account.

1. Switch to the project you want to share and click **Share** in the sidebar.
2. Keep **Invited people** selected.
3. Enter the part of the collaborator’s Olares ID before `@`, then select a role:

   | Role | Permissions |
   | --- | --- |
   | **View** | View and download project assets. |
   | **Edit** | View, download, and add project assets. Move or delete only the assets they added. |
   | **Manage** | View, download, and add project assets. Move or delete assets added by any member and manage project settings and access. |

4. Click **Invite**. Confirm that the collaborator appears in the member list with the correct role.
5. Ask the collaborator to open **H3 Image** with their own account, select the project from the space selector, and open **Library** to view the images. If the project does not appear, ask them to refresh the page.

The project creator and collaborators with the **Manage** role can change a member’s role in **Share** or click **Remove** next to the member’s name to revoke access.

### Rename or archive a project

The project creator and collaborators with the **Manage** role can rename, archive, or restore a project.

1. Switch to the project, open the space selector, and select **Project settings**.
2. Choose an action:

   - **Rename**: Update **Name**, then click **Save**.
   - **Archive**: Click **Archive**. The project becomes read-only, but you can still view and download its images.
   - **Restore**: Expand **Archived** in the space selector, open the project, and select **Project settings** > **Unarchive**.

## Common issues

### Why is Generate unavailable?

For text-to-image generation, enter a description in **Prompt**. On first launch, wait for the model download to finish and the workspace to open.

### What if a task shows **Interrupted**?

If the task says that ComfyUI restarted before it finished, click **Retry** on that task once the service is available. Select **Edit and retry** to adjust the inputs first.

### How do I preserve the composition when editing an image?

Place the original image in the first reference slot and set **Aspect** to **Image 1**. In the prompt, describe the framing you want to preserve. For a change confined to a small area, use **Inpaint**.

## Learn more

- [Run local LLMs with Engine Base apps](llm-base-apps.md): Prepare another local chat model for prompt enhancement.
- [Olares Router](olares-router.md): Manage the models available to Olares apps.
