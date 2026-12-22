---
outline: [2, 3]
description: 从 Olares 文件管理器准备模型文件，在 LLaMA Factory 中填写模型路径并试聊，了解训练数据和输出目录。
head:
  - - meta
    - name: keywords
      content: "Olares, LLaMA Factory, 模型微调, 模型文件, WebUI"
app_version: "1.0.24"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/llama-factory.md)为准。
:::

# 在 LLaMA Factory 中加载本地模型

LLaMA Factory 支持在浏览器中测试和微调模型。应用市场提供的安装包适用于配备 NVIDIA 显卡的 AMD64 设备。请根据可用显存选择受支持的小型对话模型。训练时还需要额外显存。

## 准备模型文件

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **LLaMA Factory**，从启动台打开 **LLaMA Factory** 网页界面。
2. 在文件管理器中，将完整的 Hugging Face 格式模型文件夹放到主目录的 `Documents/Models` 下。文件夹应包含配置、分词器和全部权重文件。

## 加载模型并测试对话

1. 在 [WebUI](https://llamafactory.readthedocs.io/zh-cn/latest/getting_started/webui.html) 中选择对应的**模型名称**，再按应用内的路径填写**模型路径**。

   | 文件管理器中的位置 | 应用内的模型路径 |
   |:---|:---|
   | `Home/Documents/Models/my-chat` | `/home/Documents/Models/my-chat` |

2. 打开**对话**，点击**加载模型**。输入框可用后，发送一个简短问题。测试结束后卸载模型，释放显存。

## 准备训练目录

应用内的 `/app/data` 用于存放数据集，`/app/output` 可用于保存训练结果。这两个目录都保存在 Olares 应用数据中。建议为每次训练单独指定输出目录，方便以后查找检查点。

## 了解更多

- [为 LLaMA Factory 准备训练数据集](https://llamafactory.readthedocs.io/zh-cn/latest/getting_started/data_preparation.html)
