---
outline: [2, 3]
description: 用项目密钥和 Olares 内部入口连接 Langfuse Python SDK，发送测试记录并在项目中查看。
head:
  - - meta
    - name: keywords
      content: "Olares, Langfuse, Python SDK, 调用追踪, OpenTelemetry"
app_version: "1.0.17"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/langfuse.md)为准。
:::

# 向 Langfuse 发送一条测试记录

Langfuse 可以记录应用处理请求的过程。接入真实模型前，可以先用 Python 脚本测试连接，避免上传实际对话内容。

:::tip 升级现有实例
[从 v3 升级到 v4](https://langfuse.com/self-hosting/upgrade/upgrade-guides/upgrade-v3-to-v4) 前请先备份数据。升级到 Olares 应用包 1.0.17 时，请预留相当于 MinIO 数据量 110% 的可用空间，另加 512 MiB。
:::

## 连接项目

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Langfuse**。从启动台打开应用，注册账号并创建组织和项目。
2. 在项目设置中创建一对 API 密钥，保存公钥和私钥。
3. 打开 Olares **设置** > **应用** > **Langfuse**，选择应用入口，复制**端点**中的 HTTPS 地址。
4. 在开发电脑上开启 [LarePass VPN](../manual/larepass/private-network.md)，在 Python 项目的运行环境中设置以下变量。

   | 变量 | 填写内容 |
   |:---|:---|
   | `LANGFUSE_BASE_URL` | HTTPS 端点地址，无需添加 API 路径 |
   | `LANGFUSE_PUBLIC_KEY` | 项目公钥 |
   | `LANGFUSE_SECRET_KEY` | 项目私钥 |

## 发送测试记录

运行 `python -m pip install "langfuse>=4,<5"` 安装 [Python SDK](https://langfuse.com/docs/observability/sdk/instrumentation)，在同一环境中运行以下脚本。

```python
from langfuse import get_client

client = get_client()
with client.start_as_current_observation(as_type="span", name="olares-test"):
    print("Sending a test trace")
client.flush()
```

回到项目的 **Tracing** 页面，查找 `olares-test`。如果没有看到记录，请核对两项密钥是否属于当前项目，以及基础地址是否指向 Olares 上的实例。

## 了解更多

- [用 Langfuse 追踪模型调用](https://langfuse.com/docs/observability/get-started#ingest-your-first-trace)
