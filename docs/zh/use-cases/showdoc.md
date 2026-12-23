---
outline: [2, 3]
description: 使用 ShowDoc 用户令牌和独立的 MCP 入口，让 AI 助手读取 Olares 上的项目文档。
head:
  - - meta
    - name: keywords
      content: "Olares, ShowDoc, MCP, 项目文档, 访问令牌"
app_version: "1.0.21"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/showdoc.md)为准。
:::

# 将 ShowDoc 接入 MCP 客户端

从 **ShowDoc** 网页入口管理文档，通过独立的 **ShowDoc MCP** 入口让 AI 助手访问令牌授权的项目。

## 获取 ShowDoc 令牌和 MCP 端点

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **ShowDoc**，从启动台打开应用，按提示完成初始化并登录。
2. 创建一个测试项目，添加一个页面。进入用户中心的令牌管理，创建 AI 访问令牌，只授予助手需要的权限。
3. 打开 Olares **设置** > **应用** > **ShowDoc**，在**入口**下选择 **ShowDoc MCP**，复制**端点**中的 HTTPS 地址。这个入口在启动台没有单独的图标。

## 测试连接

1. 在运行 MCP 客户端的电脑上开启 [LarePass VPN](../manual/larepass/private-network.md)。
2. 添加 Streamable HTTP 服务器，地址填 `https://<showdoc-mcp-host>/mcp.php`，将域名替换为 **ShowDoc MCP** 端点的域名。如果 ShowDoc 自动生成的地址使用了网页域名，也需要替换。
3. 将 `Authorization` 请求头设为 `Bearer <user-token>`，把 `<user-token>` 替换为刚创建的令牌，保存连接。
4. 请助手用 `list_items` 列出可访问的项目，确认其中有刚创建的测试项目。

## 了解更多

- [使用 ShowDoc 访问令牌配置 MCP 客户端](https://www.showdoc.com.cn/p/d974cb91609ffecba40153354794bd75)
