---
outline: [2, 3]
description: 在 Olares 上使用 SearXNG 搜索网页、连接 AI 应用，并配置默认搜索语言和搜索引擎。
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, 网页搜索, 自托管搜索, Lares, Vane, Open WebUI, 搜索语言
app_version: "1.1.15"
doc_version: "2.0"
doc_updated: "2026-12-14"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/searxng.md)为准。
:::

# 使用 SearXNG 搜索网页

SearXNG 是一个自托管元搜索引擎，可以汇总多个搜索服务的结果。在 Olares 上，你可以直接通过网页界面搜索，也可以将它连接到需要网页来源的 AI 应用。

## 学习目标

通过本指南，你将学会：

- 安装 SearXNG，并通过网页界面搜索。
- 设置浏览器偏好和共享服务默认值。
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

   ![SearXNG 中 Olares documentation 的搜索结果](/images/manual/use-cases/searxng-search-result.png#bordered){width=95%}

3. 打开搜索结果，访问来源网页。使用分类标签切换结果类型。

## 设置搜索偏好

打开 **Preferences**，调整 SearXNG 的搜索方式和结果显示。所选偏好会保存在浏览器的 Cookie 中。

1. 在 SearXNG 中打开 **Preferences**。
2. 按需调整以下设置：

   | 标签页 | 用途 |
   |:---|:---|
   | **General** | 设置默认搜索分类、搜索语言和搜索行为。 |
   | **User interface** | 调整界面语言和外观。 |
   | **Privacy** | 配置搜索请求和图片的处理方式。 |
   | **Engines** | 选择各分类使用的搜索引擎。 |
   | **Special Queries** | 查看内置查询命令和示例。 |
   | **Cookies** | 查看已保存的偏好设置，或复制和恢复偏好设置字符串。 |

3. 修改设置后，点击 **Save**。

## 设置共享服务默认值

管理员还可以按需在 Olares 设置中配置共享实例的默认搜索语言、默认引擎和公开联系信息。

语言代码可以在 SearXNG 的 **Preferences** > **General** > **Search language** 中查看，每种语言后的方括号中会显示对应代码，例如 `en-US` 或 `zh-CN`。引擎名称列在 **Preferences** > **Engines** 中。

1. 打开 Olares 设置，进入**应用** > **SearXNG** > **管理环境变量**。
2. 点击变量旁的编辑图标，按以下格式填写：

   | 变量 | 填写格式和作用 | 示例 |
   |:---|:---|:---|
   | `SEARXNG_DEFAULT_LANGUAGE` | 填写支持的语言代码，作为默认搜索语言。默认值为 `all`，表示不限定语言。留空也使用 `all`。 | `en-US` |
   | `SEARXNG_ENABLED_ENGINES` | 填写默认启用的引擎名称，多个名称用英文逗号分隔。留空则保留应用包中的默认设置。需要凭据或其他设置的引擎需另行配置。 | `bing` |
   | `SEARXNG_DISABLED_ENGINES` | 填写默认禁用的引擎名称，多个名称用英文逗号分隔。留空则不额外禁用引擎。同一引擎同时出现在两个列表中时，禁用优先。 | `duckduckgo,qwant` |
   | `SEARXNG_CONTACT_URL` | 填写公开的管理员联系页面 URL 或 `mailto:` 邮箱地址。SearXNG 会将其显示为联系链接，并附在发送给 Wikimedia 的请求中。当前应用包中的 Wikipedia、Wikidata 和 OpenStreetMap 需要此设置。 | `https://example.com/contact` |

3. 每项编辑完成后点击**确认**，最后点击**应用**。SearXNG 会重启以应用更改，接入应用的搜索会短暂中断。

## 连接 AI 应用 {#connect-ai-applications}

SearXNG 为 AI 应用提供标题、网址和摘要。应用通过语言模型生成回答，需要网页全文时，再调用网页读取工具。

应用可以直接连接 SearXNG，也可以通过 Router 中配置的 SearXNG 搜索服务接入。下方指南展示了这些接入方式的示例。

获取 SearXNG 地址：

1. 打开 Olares 设置，进入**应用** > **SearXNG** > **入口**。
2. 选择 **SearXNG**，复制其 HTTPS 端点 URL。

| 应用 | 指南中的接入示例 | 指南 |
|:---|:---|:---|
| Lares | 在 Router 中添加 SearXNG 搜索服务提供方，再在 Lares 中选择该服务。 | [使用 Lares 研究网页](lares-web-research.md) |
| Vane（Perplexica） | 将实例端点填入 Vane 的 **SearXNG URL**。 | [配置 Vane](perplexica.md#连接-searxng) |
| Open WebUI | 选择 SearXNG 作为网页搜索引擎，并在端点末尾添加 `/search?q=<query>`。 | [在 Open WebUI 中启用网页搜索](openwebui-search.md#启用网络搜索-1) |
| OpenClaw | 配置搜索插件时，将端点填入 **SearXNG Base URL**。 | [在 OpenClaw 中启用网页搜索](openclaw-web-access.md) |
| Local Deep Research | 安装时将端点填入 SearXNG URL。 | [配置 Local Deep Research](local-deep-research.md#准备-searxng-连接) |

## 常见问题

### 为什么没有搜索结果，或只返回部分结果？

搜索引擎可能拒绝请求、要求验证码或发生超时。SearXNG 仍可返回其他正常响应的引擎提供的结果。

1. 打开 SearXNG，搜索相同的关键词，确认问题是否也出现在 AI 应用之外。
2. 查看结果页面中的引擎错误，并在 **Preferences** > **Engines** 中确认所需引擎已启用。
3. 如果出现验证码、限流或超时，尝试其他可用引擎，或稍后重试。如果 Wikipedia、Wikidata 或 OpenStreetMap 不可用，请让管理员检查 `SEARXNG_CONTACT_URL`。
4. 如果 SearXNG 能返回结果，但 AI 应用不能，请按照上方对应的接入指南检查该应用的 SearXNG 地址和连接配置。

### 为什么升级后 DuckDuckGo 仍要求验证码？

SearXNG `2026.12.6-8db8dcca1` 修复了默认请求头可能触发 DuckDuckGo 验证码的问题。DuckDuckGo 仍可能因其他原因要求验证或限制请求。可以尝试其他可用引擎，或稍后重试。

### 为什么引擎列表中没有 ecosyste.ms？

当前捆绑的 SearXNG 版本包含用于搜索软件包的 `ecosystems` 引擎。它默认未激活，使用前需要配置引擎专用的 `contact_email`。当前 Olares 环境变量表单尚未提供此配置项。

## 了解更多

- [将 SearXNG 迁移到新架构](searxng-migration.md)：替换旧版应用时保留浏览器偏好设置。
- [管理应用环境变量](../manual/olares/settings/manage-app-env.md)：编辑并应用配置。
- [共享应用](../manual/olares/market/shared-apps.md)：了解管理员和成员的访问方式。
- [SearXNG 搜索语法](https://docs.searxng.org/user/search-syntax.html)：使用语言、分类和引擎选择器缩小搜索范围。
