---
outline: [2, 3]
description: Generate images and videos in a Lares conversation using apps installed on your Olares.
head:
  - - meta
    - name: keywords
      content: Olares, Lares, Qwen Image 2.1, MiniMax H3, FastH3, AI poster design, image to video, local AI
app_version: "0.27.8"
doc_version: "1.0"
doc_updated: "2026-12-14"
---

<script setup>
import { withBase } from 'vitepress'
</script>

# Create images and videos with Lares

Olares Studio apps run image and video generation locally and register their models in Router under the **Creative** category. In Lares, name the app you want to use and describe what you want to create. Lares calls the model and returns the result in the conversation. The models available to you depend on which apps you have installed and ready.

In this tutorial, you’ll design a botanical exhibition poster with Qwen Image 2.1, then use that poster as the first frame of a short MiniMax H3 video. You can use the same workflow with other Studio apps installed on your Olares, such as H3 Image and FastH3.

## Learning objectives

In this guide, you will learn how to:

- Check which image and video models Lares can use on your Olares.
- Generate a poster with Qwen Image 2.1 and animate it with MiniMax H3 in the same conversation.

## Prerequisites

- Olares 1.12.8 or later.
- [Lares](lares.md) and [Router](olares-router.md) installed from Market. Update existing installations to the latest available versions.
- Qwen4-35B-A3B UD-IQ4_XS installed from Market, with the model download complete.
- Studio apps installed from Market with model downloads complete. This guide uses [Qwen Image 2.1](qwen-image-2.1.md) and [MiniMax H3](minimax-h3.md).

:::warning Run one task at a time
Qwen4-35B-A3B UD-IQ4_XS reserves 23 GiB of GPU memory by default on NVIDIA devices, and each of the image and video apps requests 22 GiB. On a single-GPU device such as Olares One, wait for the current chat response or generation task to finish before starting another. Concurrent workloads can exceed available GPU memory and make a model unresponsive.
:::

## Check which models Lares can use

1. Open Lares, select **Qwen4-35B-A3B UD-IQ4_XS**, and confirm the permission level.

   ![Lares chat interface](/images/manual/use-cases/lares2.png#bordered)

2. Ask Lares which image and video generation models are available:

   ```text
   What image and video generation models are available through Router?
   ```

3. Review the available models, then describe what you want to create. To use a specific Studio app, include its name in your prompt. Otherwise, let Lares choose based on your request and the available models.

## Generate an image

This example creates a botanical exhibition poster with Qwen Image 2.1.

1. In your Lares conversation, describe the photograph and layout.

   ```text
   Use Qwen Image 2.1 to create a high-end modern graphic design exhibition poster on warm off-white textured cotton paper. In the center is a minimalist, hyper-realistic macro photograph of a blooming pale pink peony and a translucent white magnolia branch resting in a slender clear glass vase. Soft morning sunlight filters through the delicate petals, casting crisp, ethereal shadows and water droplet reflections onto the paper surface.

   Use precise, editorial-grade English typography.
   At the top center, set the main title "BOTANICAL EPHEMERA" in an elegant, high-contrast deep forest-green serif font with generous letter spacing. Directly beneath it, set "A STUDY OF FORM, FRAGILITY & LIGHT" in small, crisp sans-serif uppercase.
   Along the left margin, set "Paeonia lactiflora / Magnolia denudata" in delicate vertical italics.
   At the bottom, use a three-column Swiss grid with sharp, legible small text:
   Left column: "DATES" followed by "MAY 14 — JUNE 30, 2026".
   Center column: "LOCATION" followed by "THE CONSERVATORY GALLERY, AMSTERDAM".
   Right column: "ADMISSION" followed by "OPEN DAILY 10:00 – 18:00".

   Leave balanced negative space. Give the paper an authentic letterpress print texture and render all lettering sharply with accurate spelling.
   ```

2. Wait for generation to finish, then open the poster to review the result.

   ![Botanical Ephemera exhibition poster generated with Qwen Image 2.1](/images/manual/use-cases/lares-botanical-ephemera-poster.png#bordered){width=55%}

## Generate a video

This example animates the exhibition poster with MiniMax H3.

1. In the same conversation, refer to the poster by its title so Lares can use the generated image as the first frame. Describe what should move and what should stay fixed.

   ```text
   Use MiniMax H3 to generate a 5-second video at 480p. Use the "BOTANICAL EPHEMERA" poster from this conversation as the first frame and keep its vertical composition.

   Use a static, locked-off camera to create a living digital exhibition poster. Keep the textured off-white cotton paper and all English typography perfectly still, sharp, and undistorted throughout the shot.

   Within the central floral composition, let soft morning sunlight shift slowly across the flowers. The delicate pale pink peony petals and translucent white magnolia blossoms sway gently in a whisper-soft breeze. Their shadows lengthen and ripple softly across the paper. Tiny water droplets on the clear glass vase and petals catch the shifting sunbeams, producing luminous refractions and gentle glints. Keep the movement smooth and restrained.
   ```

2. Wait for generation to finish, then play the clip to review the result.

   <video style="display: block; width: 100%; max-width: 360px; height: auto; margin-inline: auto;" controls playsinline preload="metadata" aria-label="Animated Botanical Ephemera exhibition poster" :poster="withBase('/images/manual/use-cases/lares-botanical-ephemera-poster.png')">
     <source :src="withBase('/images/manual/use-cases/lares-botanical-ephemera-motion-poster.mp4')" type="video/mp4">
     <a :href="withBase('/images/manual/use-cases/lares-botanical-ephemera-motion-poster.mp4')">Open the animated poster</a>.
   </video>

## FAQs

### Why is my chat model missing from the Lares model picker?

1. Open the chat model app and confirm that its model download is complete.
2. In Router, open **Default models**, select the model as the default chat model, and confirm that it shows **Callable**.
3. In Lares, open **Settings** > **Models**, click **Refresh**, and select the model again.

### Why can't Lares find the Studio model I installed?

1. Open the Studio app and confirm that its model download is complete and the generation service is running.
2. In Router, confirm that the model shows **Callable**.

## Learn more

- [Get started with Lares](lares.md): Prepare the chat model and choose conversation permissions.
- [Generate and edit images with Qwen Image 2.1](qwen-image-2.1.md): Edit images with reference photos, masks, and background tools in Studio.
- [Generate and edit images with H3 Image](h3-image.md): Create and edit product images with MiniMax H3 Image.
- [Create videos with sound using MiniMax H3](minimax-h3.md): Explore text, frame, and reference video modes in Studio.
- [Generate videos with FastH3](fasth3.md): Generate videos quickly with eight-step distilled models.
