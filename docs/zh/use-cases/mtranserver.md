---
outline: [2, 3]
description: 通过 LarePass VPN 连接 Olares 上的 MTranServer，在沉浸式翻译中填写 HTTPS 接口地址并测试翻译。
head:
  - - meta
    - name: keywords
      content: "Olares, MTranServer, 沉浸式翻译, 翻译接口"
app_version: "1.1.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/mtranserver.md)为准。
:::

# 用沉浸式翻译连接 MTranServer

MTranServer 在 Olares 设备上使用 CPU 翻译文本。这个共享服务由 Olares 管理员安装，API 入口不会显示在启动台。

安装 MTranServer 需要 Olares 1.12.7 或更高版本。

## 获取翻译接口地址

1. 在应用市场安装 **MTranServer**，等待安装完成。安装时会自动下载翻译模型，无需 GPU 或 Hugging Face 令牌。
2. 打开**设置** > **应用** > **MTranServer**，在**入口**下选择 **MTranServer API**，复制当前账号的 HTTPS **端点**。共享入口中的 HTTP 地址供运行在 Olares 上的应用使用。
3. 在 HTTPS 地址末尾加上 `/imme`，完整地址类似 `https://<mtranserver-host>/imme`。

## 连接浏览器插件

1. 在使用浏览器的电脑上开启 [LarePass VPN](../manual/larepass/private-network.md)，保持 API 入口的认证级别为**内部**。
2. 打开[沉浸式翻译的自定义 API 设置](https://immersivetranslate.com/zh-Hans/docs/services/custom/)。如果没有看到这个选项，请先在开发者设置中启用 Beta 特性。
3. 将完整地址粘贴到 **API URL**。Olares 安装包默认没有设置 MTranServer API 令牌。
4. 选择自定义翻译服务，试着把一小段英文翻译成中文。

如果插件收到 Olares 登录页，请检查 VPN 连接，并确认填写的是自己账号的 HTTPS 端点地址。

## 了解更多

- [查看 MTranServer 4.0.33 支持的翻译接口](https://github.com/xxnuo/MTranServer/blob/v4.0.33/README.md#兼容接口)
