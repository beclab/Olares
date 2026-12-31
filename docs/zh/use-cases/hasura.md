---
outline: [2, 3]
description: Hasura 提供用于查询数据的 GraphQL 控制台。建表前可以用内置字段检查连接。
head:
  - - meta
    - name: keywords
      content: "Olares, Hasura, GraphQL, 控制台, 管理密钥"
app_version: "1.0.20"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hasura.md)为准。
:::

# 在 Hasura 中运行 GraphQL 查询

Hasura 提供用于查询数据的 GraphQL 控制台。建表前可以用内置字段检查连接。

## 打开控制台

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Hasura。此安装包使用预设管理密钥，请保留[私有入口](../manual/olares/settings/manage-entrance.md)。
2. 从启动台打开 Hasura。在管理密钥提示处填写 [Hasura 应用详情页](https://www.olares.com/market/app/market.olares/hasura)提供的值。请勿将管理密钥写入分发给其他人的前端应用。

## 查询根类型

1. 在 API 浏览器中将示例查询替换为以下只读查询。

   ```graphql
   query CheckConnection {
     __typename
   }
   ```
2. 运行查询，在响应中查看 `data.__typename`。接下来可以向架构中添加数据表。

## 了解更多

- [在 Hasura 控制台中建表并查询数据](https://hasura.io/docs/2.0/getting-started/docker-simple/)
