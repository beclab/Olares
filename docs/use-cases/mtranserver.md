---
outline: [2, 3]
description: Connect Immersive Translate to MTranServer on Olares using the HTTPS API entrance and LarePass VPN.
head:
  - - meta
    - name: keywords
      content: "Olares, MTranServer, Immersive Translate, translation API"
app_version: "1.1.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

# Use MTranServer with Immersive Translate

MTranServer translates text on your Olares device using the CPU. An Olares administrator installs the shared service. Its API entrance is hidden from Launchpad.

MTranServer requires Olares 1.12.7 or later.

## Get the translation URL

1. Install **MTranServer** from Market. Wait for the installation to finish. Olares downloads the translation models during installation. You don't need a GPU or a Hugging Face token.
2. In **Settings** > **Applications** > **MTranServer**, select **MTranServer API** under **Entrances**. Copy the HTTPS **Endpoint** for your account. The shared HTTP address is for apps running on Olares.
3. Append `/imme` to the HTTPS address. The complete URL should look like `https://<mtranserver-host>/imme`.

## Connect the browser extension

1. Enable [LarePass VPN](../manual/larepass/private-network.md) on the computer running your browser. Keep the API entrance set to **Internal**.
2. Open [Immersive Translate's custom API settings](https://immersivetranslate.com/en/docs/services/custom/). If the option is hidden, enable beta features in developer settings.
3. Paste the complete address into **API URL**. The default Olares package doesn't set an MTranServer API token.
4. Select the custom service and translate a short English paragraph into Chinese.

If the extension receives an Olares sign-in page, check the VPN connection and confirm you're using your HTTPS endpoint.

## Learn more

- [Choose a compatible translation interface in MTranServer 4.0.33](https://github.com/xxnuo/MTranServer/blob/v4.0.33/docs/README_en.md#compatible-interfaces)
