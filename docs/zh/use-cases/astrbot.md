---
outline: [2, 3]
description: 接入消息平台前，可以先在 AstrBot 网页对话中试用模型。
head:
  - - meta
    - name: keywords
      content: "Olares, AstrBot, 模型提供商, 网页对话"
app_version: "1.0.11"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/astrbot.md)为准。
:::

# 在 AstrBot 中连接对话模型

接入消息平台前，可以先在 AstrBot 网页对话中试用模型。

## 登录管理面板

1. 在 Olares 1.12.6 或更高版本的应用市场安装 AstrBot。设置至少 8 个字符的初始密码，包含大小写字母和数字。新安装时保持密码重置选项关闭。
2. 从启动台打开 AstrBot，使用 `astrbot` 和安装时设置的密码登录，在面板中修改初始密码。

## 选择对话模型

1. 在服务提供商页面的对话补全分类中添加模型服务。使用 OpenAI 兼容服务时，填写名称、服务商提供的 API 基础地址和密钥。
2. 获取模型列表，启用一个对话模型并测试。如果服务商不提供模型列表，请手动填写模型 ID。
3. 打开当前使用的配置，将该模型设为对话模型并保存。新建网页对话，发送问题并查看回复。

## 了解更多

- [配置 AstrBot 模型提供商](https://docs.astrbot.app/providers/start.html)
