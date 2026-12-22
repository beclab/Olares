---
outline: [2, 3]
description: MaxKB 使用对话模型回答问题，使用嵌入模型为文档建立检索索引。如果要创建知识库，请分别配置这两类模型。
head:
  - - meta
    - name: keywords
      content: "Olares, MaxKB, 知识库, 嵌入模型"
app_version: "1.0.20"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/maxkb.md)为准。
:::

# 为 MaxKB 配置模型

MaxKB 使用对话模型回答问题，使用嵌入模型为文档建立检索索引。如果要创建知识库，请分别配置这两类模型。

## 修改初始密码

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **MaxKB**。在 [MaxKB 应用详情页](https://www.olares.com/market/app/market.olares/maxkb)查看初始管理员凭据。
2. 从启动台打开 MaxKB。在 `/ui/login` 页面按提示完成 Olares 身份验证，再使用 `admin` 和 MaxKB 初始密码登录。
3. 立即修改初始密码。下次登录时使用新密码。

## 添加模型

1. 在系统设置中打开模型管理页面，添加模型。选择提供商和大语言模型类型，填写提供商给出的模型名称和凭据。
2. 如果提供商要求填写服务地址，请输入 API 基础地址。保存后，在应用编辑器中确认可以选择该模型。
3. 如果需要文档检索，请从支持嵌入服务的提供商添加嵌入模型。创建知识库时先选择该模型，再上传文档。

## 了解更多

- [在 MaxKB 中添加模型并创建知识库](https://docs.maxkb.pro/quick_start/#adding-a-model)
