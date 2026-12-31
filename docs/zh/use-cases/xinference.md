---
outline: [2, 3]
description: Xinference 在 Olares 上运行模型，并提供 OpenAI 兼容接口。集群成员共用同一个 Xinference 实例。
head:
  - - meta
    - name: keywords
      content: "Olares, Xinference, 模型 UID, OpenAI 接口, 迁移"
app_version: "1.0.12"
doc_version: "2.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/xinference.md)为准。
:::

# 用 Xinference 部署对话模型

Xinference 在 Olares 上运行模型，并提供 OpenAI 兼容接口。集群成员共用同一个 Xinference 实例。

## 安装共享应用

如果你还在使用 v2 版应用，请先[准备迁移](#开始之前)。如果已安装当前的共享应用，可以直接打开。

1. 请管理员在 Olares 1.12.7 或更高版本的应用市场安装 Xinference。以下示例使用默认关闭的 `XINFERENCE_AUTH_ADVANCED`，请保留 [Olares 入口访问限制](../manual/olares/settings/manage-entrance.md)。
2. 从启动台打开 Xinference，复制浏览器地址中的 HTTPS 协议和域名。后续调用同一实例的 API 时使用这个地址。

如果管理员启用了 [Xinference 身份验证](https://inference.readthedocs.io/zh-cn/latest/user_guide/auth_system.html)，还需登录 Xinference 并使用其 API 密钥授权请求。Olares 入口的访问策略仍然生效。

## 启动模型

1. 在模型目录中选择适合设备内存的对话模型。例如，搜索 `qwen2.5-instruct`，如果有 0.5B 规格，可以先选用它。
2. 从模型提供的选项中选择兼容的推理引擎、格式、大小和量化方式。确认下载来源。Olares 安装包默认使用 ModelScope，也支持 Hugging Face。
3. 启动模型，等待下载和加载完成。在运行中的模型列表里复制模型 UID。它可能与目录中显示的名称不同。

## 发送对话请求

1. 在已登录的浏览器中，打开 Xinference 域名下的 `/docs` 页面。展开 `POST /v1/chat/completions`，点击 **Try it out**。
2. 粘贴以下请求正文，将 `model` 的示例值替换为刚复制的 UID。

   ```json
   {
     "model": "qwen2.5-instruct",
     "messages": [{"role": "user", "content": "Suggest a name for a library."}],
     "stream": false
   }
   ```
3. 点击 **Execute**，在 `choices[0].message.content` 中查看回复。如果提示找不到模型，请确认它仍在运行，并核对 UID。

在 OpenAI 兼容客户端中，模型名称仍填该 UID，基础地址使用实例地址加 `/v1`，例如 `https://xinference.example.com/v1`。请替换为自己的域名，并确认客户端能直接访问入口，无需交互式网页登录。

## 从 v2 版应用迁移

### 开始之前

Olares 1.12.6 引入了新的[共享应用架构](../manual/olares/market/shared-apps.md)。旧版 v2 应用将模型保存在独立缓存中。移除旧版前，请记下模型名称、来源和启动参数，以便重新下载和部署。

如果只是更新现有的共享应用，安装包会在启动时检查快照并导入运行数据。如果导入失败，请保留原文件和快照，查看启动日志后再重试。

### 重新安装 Xinference 并重新下载模型

1. 确认 Olares 版本满足当前安装要求，其他用户也已完成请求。仅卸载旧的 v2 应用，保留本地数据，不要勾选**同时删除所有本地数据**。
2. 按上文安装新版，并逐个重新启动所需模型。Hugging Face 的下载文件存放在[公共目录](../manual/olares/files/files-common.md)的 `huggingface` 下。ModelScope 使用应用自己的数据目录。

### 清理遗留数据

逐个确认新版模型和客户端能正常使用后，备份仍需保留的文件。打开文件管理器，确认 `Cache/xinferencesv2` 属于旧版后再按需删除。删除该文件夹会移除旧版的本地副本。

## 了解更多

- [选择模型启动参数](https://inference.readthedocs.io/zh-cn/latest/user_guide/launch.html)
- [调用 Xinference API](https://inference.readthedocs.io/zh-cn/latest/getting_started/using_xinference.html)
