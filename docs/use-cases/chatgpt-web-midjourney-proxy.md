---
outline: [2, 3]
description: ChatGPT Web Midjourney Proxy provides a web interface for chat and image generation. You supply the API credentials and usage credits for each service you use.
head:
  - - meta
    - name: keywords
      content: "Olares, ChatGPT Web Midjourney Proxy, OpenAI API, Midjourney Proxy"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Connect ChatGPT Web Midjourney Proxy to your services

ChatGPT Web Midjourney Proxy provides a web interface for chat and image generation. You supply the API credentials and usage credits for each service you use.

## Connect a chat provider

1. Install **ChatGPT Web Midjourney Proxy** from Market on Olares 1.12.6 or later. Open the app from Launchpad and open its connection settings.
2. For OpenAI, keep **OpenAI API Address** set to `https://api.openai.com` and replace the placeholder key with your OpenAI API key. For another compatible provider, use its address and matching key.
3. Save the settings, choose a model available to your account, and send a short message to check the reply.

## Connect an image service if needed

1. Obtain the address and API secret for a running Midjourney Proxy service. The prefilled `your-mj-server` address is a placeholder.
2. Enter that address and secret in the Midjourney settings. Save and submit a test prompt if you want to use the service. The request may consume credits.

## Learn more

- [Check the project's API address and key settings](https://github.com/Dooy/chatgpt-web-midjourney-proxy#自定义服务端api-keybase_url)
