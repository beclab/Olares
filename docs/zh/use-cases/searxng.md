---
outline: [2, 3]
description: 在 Olares 上使用 SearXNG 搜索网页、连接 AI 应用，并配置默认搜索语言和搜索引擎。
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, 网页搜索, 自托管搜索, Lares, Vane, Open WebUI, 搜索语言
app_version: "1.1.15"
doc_version: "2.0"
doc_updated: "2026-12-11"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/searxng.md)为准。
:::

# 使用 SearXNG 搜索网页

SearXNG 是一个自托管元搜索引擎，可以汇总多个搜索服务的结果。在 Olares 上，你可以直接通过网页界面搜索，也可以将它连接到需要网页来源的 AI 应用。

## 学习目标

通过本指南，你将学会：

- 安装 SearXNG，并通过网页界面搜索。
- 配置默认搜索语言和搜索引擎。
- 获取用于连接 AI 应用的 SearXNG 端点地址。

## 前提条件

- Olares 1.12.6 或更高版本。
- 用于安装和配置共享应用的 Olares 管理员账户。

安装完成后，其他成员可以直接从启动台打开 SearXNG，无需重复安装。

## 安装 SearXNG

如果仍在使用 Olares 1.12.6 之前安装的旧版应用，请先参阅[将 SearXNG 迁移到新架构](searxng-migration.md)。

1. 打开 Market，搜索“SearXNG”。
2. 点击 **Get**，然后点击 **Install**，等待安装完成。

## 搜索网页

1. 从启动台打开 SearXNG。
2. 输入关键词并提交搜索，例如 `Olares documentation`。
3. 打开搜索结果，访问来源网页。使用分类标签切换结果类型。

要调整浏览器中的搜索偏好，请打开 **Preferences** > **General**，选择 **Search language**，再切换到 **Engines** 标签页选择搜索引擎，最后点击 **Save**。如需更改界面语言，请在 Preferences 的 **User interface** > **Interface language** 中设置。

这些偏好设置保存在浏览器中。AI 应用会发送各自的搜索请求，因此修改浏览器偏好设置不会同步配置这些应用。

## 配置搜索默认值

以下配置为可选项。管理员可以根据所需语言和搜索引擎，在 Olares 设置中调整共享服务。应用更改时，SearXNG 会重启，接入应用的搜索会短暂中断。

### 设置默认搜索语言

如果希望搜索优先使用某种语言，而调用方没有指定语言，可以配置此项。

1. 打开设置，进入**应用** > **SearXNG** > **管理环境变量**。
2. 点击 `SEARXNG_DEFAULT_LANGUAGE` 旁的编辑图标。
3. 输入 `en-US` 表示英语（美国），`zh-CN` 表示中文（中国），或 `all` 表示不限定语言。默认值为 `all`，留空也使用 `all`。
4. 点击**确认**，再点击**应用**，等待 SearXNG 重启。

此设置在请求未指定搜索语言时生效。应用在请求中明确指定的语言优先。它不会更改 SearXNG 的界面语言，也不会设置 AI 模型回答时使用的语言。

### 配置默认引擎和联系信息

在同一个**管理环境变量**页面中，按需编辑以下设置。引擎名称可以在 SearXNG 的 **Preferences** > **Engines** 中查看。每项编辑完成后点击**确认**，最后点击**应用**，重启 SearXNG 使更改生效。

| 变量 | 使用方法 |
|:---|:---|
| `SEARXNG_ENABLED_ENGINES` | 填入默认启用的引擎名称，多个名称用英文逗号分隔，例如 `bing`。留空则保留应用包中的默认设置。需要凭据或其他配置的引擎仍需另行配置。 |
| `SEARXNG_DISABLED_ENGINES` | 填入默认禁用的引擎名称，多个名称用英文逗号分隔，例如 `duckduckgo,qwant`。留空则不额外禁用引擎。同一引擎同时出现在两个列表中时，禁用优先。 |
| `SEARXNG_CONTACT_URL` | 填入适合公开的管理员联系页面 URL 或 `mailto:` 邮箱地址。SearXNG 会将其显示为联系链接，并附在发送给 Wikimedia 的请求中。当前应用包中的 Wikipedia、Wikidata 和 OpenStreetMap 需要此设置。 |

浏览器中保存的引擎偏好可能与服务默认值不同。

## 连接 AI 应用 {#connect-ai-applications}

SearXNG 为 AI 应用提供标题、网址和摘要。应用通过语言模型生成回答，需要网页全文时，再调用网页读取工具。

先复制 SearXNG 地址，再按目标应用的指南完成接入：

1. 打开 Olares 设置，进入**应用** > **SearXNG** > **入口**。
2. 选择 **SearXNG**，复制其端点 URL。

使用**入口**中的 HTTPS 地址。手动连接应用时，不要复制单独列出的**共享入口**地址。

| 应用 | 连接方式 | 指南 |
|:---|:---|:---|
| Lares | 在 Router 中添加 SearXNG 搜索服务提供方，再在 Lares 中选择该服务。 | [使用 Lares 研究网页](lares-web-research.md) |
| Vane（Perplexica） | 将端点填入 Vane 的 **SearXNG URL**。使用实例地址，不添加 `/search` 或查询参数。 | [配置 Vane](perplexica.md#连接-searxng) |
| Open WebUI | 选择 SearXNG 作为网页搜索引擎，并在端点末尾添加 `/search?q=<query>`。 | [在 Open WebUI 中启用网页搜索](openwebui-search.md#启用网络搜索-1) |
| OpenClaw | 配置搜索插件时，将端点填入 **SearXNG Base URL**。 | [在 OpenClaw 中启用网页搜索](openclaw-web-access.md) |
| Local Deep Research | 安装时将端点填入 SearXNG URL。 | [配置 Local Deep Research](local-deep-research.md#准备-searxng-连接) |

上述 Lares 工作流通过 Router 使用 SearXNG，其他工作流则直接连接 SearXNG。Router 的 `default-search` 是路由名称，不能用作 SearXNG URL。

## 常见问题

### 为什么没有搜索结果，或只返回部分结果？

搜索引擎可能拒绝请求、要求验证码或发生超时。SearXNG 仍可返回其他正常响应的引擎提供的结果。

1. 打开 SearXNG，搜索相同的关键词，确认问题是否也出现在 AI 应用之外。
2. 查看结果页面中的引擎错误，并在 **Preferences** > **Engines** 中确认所需引擎已启用。
3. 如果出现验证码、限流或超时，尝试其他可用引擎，或稍后重试。如果 Wikipedia、Wikidata 或 OpenStreetMap 不可用，请让管理员检查 `SEARXNG_CONTACT_URL`。
4. 如果 SearXNG 能返回结果，但 AI 应用不能，请按照上方对应的接入指南检查该应用的 SearXNG 地址和连接配置。

### 为什么升级后 DuckDuckGo 仍要求验证码？

SearXNG `2026.12.6-8db8dcca1` 修复了默认请求头可能触发 DuckDuckGo 验证码的问题。DuckDuckGo 仍可能因其他原因要求验证或限制请求。可以尝试其他可用引擎，或稍后重试。修改默认搜索语言不能保证消除验证码。

### 为什么引擎列表中没有 ecosyste.ms？

当前捆绑的 SearXNG 版本包含用于搜索软件包的 `ecosystems` 引擎，但该引擎默认未激活，并要求配置专用的 `contact_email`。当前 Olares 应用包的环境变量表单没有提供此配置项。仅将 `ecosystems` 加入 `SEARXNG_ENABLED_ENGINES` 还不足以使用它，`SEARXNG_CONTACT_URL` 也不能替代 `contact_email`。

## 了解更多

- [将 SearXNG 迁移到新架构](searxng-migration.md)：替换旧版应用时保留浏览器偏好设置。
- [管理应用环境变量](../manual/olares/settings/manage-app-env.md)：编辑并应用配置。
- [共享应用](../manual/olares/market/shared-apps.md)：了解管理员和成员的访问方式。
- [SearXNG 搜索语法](https://docs.searxng.org/user/search-syntax.html)：使用语言、分类和引擎选择器缩小搜索范围。
