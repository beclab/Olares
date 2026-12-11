---
outline: [2, 3]
description: 了解如何在升级到 Olares 1.12.6 后，将 SearXNG 设置从旧架构迁移到新的共享应用架构。
head:
  - - meta
    - name: keywords
      content: Olares, SearXNG, 迁移, 共享应用, Olares 1.12.6
app_version: "1.1.15"
doc_version: "1.1"
doc_updated: "2026-12-11"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/searxng-migration.md)为准。
:::

# 将 SearXNG 迁移到新架构

本指南适用于 Olares 1.12.6 之前安装的旧版 SearXNG。从旧版迁移到新的共享应用架构时，需要重新安装 SearXNG 并恢复浏览器偏好设置。

如果是首次安装，或已使用新架构的 SearXNG，请参阅[使用 SearXNG 搜索网页](searxng.md)。

## 学习目标

通过本指南，你将学会：

- 备份并恢复 SearXNG 浏览器偏好设置。
- 替换旧版应用，并重新连接使用它的应用。
- 在迁移完成后清理旧版应用数据。

## 开始之前

升级到 Olares 1.12.6 或更高版本后，由 Olares 管理员执行迁移。

SearXNG 将语言、主题、启用的搜索引擎和插件等浏览器偏好设置保存在 Cookie 中。需要保留偏好设置的成员，都应在管理员卸载旧版应用前，从自己使用的浏览器中复制 preferences hash。

自行修改过的服务端配置需要另外记录。卸载共享应用期间，使用它的其他应用会暂时无法搜索。

:::tip 偏好设置字符串
Preferences hash 是一串包含 SearXNG 浏览器偏好设置的编码字符串。复制该 hash 并粘贴到新版应用中，即可恢复你的偏好设置。
:::

## 迁移你的用户偏好设置

1. 备份 preferences hash。

   a. 打开你之前安装的 SearXNG。

   b. 进入 **Preferences** > **Cookies**。

   c. 滚动到 **Copy preferences hash** 部分，复制 hash code 并保存。

   ![复制 SearXNG preferences hash](/images/manual/use-cases/searxng-copy-preferences-hash.png#bordered)

2. 卸载之前安装的 SearXNG。在提示时，不要勾选**同时删除所有本地数据**。
3. 安装新版 SearXNG。

   a. 打开 Market，搜索 "SearXNG"。

   b. 点击应用卡片，打开应用详情页。

   c. 查看 **Information** 面板。**Compatibility** 字段显示 `Olares >=1.12.6-0` 即为新版本。

   d. 点击 **Get**，然后点击 **Install**，等待安装完成。

4. 恢复偏好设置。

   a. 打开新版 SearXNG。

   b. 进入 **Preferences** > **Cookies**。

   c. 滚动到 **Insert copied preferences hash (without URL) to restore** 部分。

   d. 粘贴之前保存的 hash code，然后点击 **Save**。

你的 SearXNG 浏览器偏好设置已迁移到新版应用。

## 重新连接应用

[复制新版 SearXNG 的端点地址](searxng.md#connect-ai-applications)，并更新仍在使用旧地址的应用。Lares 需要在 Router 中更新 SearXNG 服务提供方的地址。直接连接 SearXNG 的应用则需要更新各自的 SearXNG URL。清理遗留数据前，请在各个接入应用中执行一次搜索。

## 清理遗留数据

确认迁移成功且新版应用运行正常后，你可以手动删除遗留应用的数据文件夹以释放磁盘空间。打开文件管理器，进入 **Application** > **Data** > **searxngv2**，删除该文件夹。

## 了解更多

- [使用 SearXNG 搜索网页](searxng.md)：执行搜索、配置默认设置并连接 AI 应用。
- [共享应用](../manual/olares/market/shared-apps.md)：了解新的共享应用架构。
