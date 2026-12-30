---
outline: [2, 3]
description: Audiobookshelf 可以扫描 Home 或外部存储中的有声书。扫描前，请将每本书的音频文件放入单独的文件夹。
head:
  - - meta
    - name: keywords
      content: "Olares, Audiobookshelf, 有声书, 媒体库目录, 外部存储"
app_version: "1.0.20"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/audiobookshelf.md)为准。
:::

# 在 Audiobookshelf 中添加有声书库

Audiobookshelf 可以扫描 Home 或外部存储中的有声书。扫描前，请将每本书的音频文件放入单独的文件夹。

安装 Audiobookshelf 需要 Olares 1.12.7 或更高版本。

## 选择书库目录

:::info 升级已有媒体库
升级前，请确认磁盘有足够空间复制设置、元数据和需要迁移的媒体文件。如果升级后媒体库仍为只读，请检查剩余空间和目录权限，然后重启 Audiobookshelf。
:::

1. 在应用市场安装 **Audiobookshelf**。从启动台打开应用，按提示完成管理员初始化。
2. 在媒体库设置中添加媒体库，选择书籍类型并命名。
3. 添加存放各本书的上级目录。文件管理器中的 `Home/Audiobooks` 对应 `/home/Audiobooks`。使用外部硬盘时，请在 `/external` 下找到已挂载的硬盘，再选择书库目录。

## 扫描并播放有声书

1. 保存媒体库并开始扫描。打开书库，选择一本书播放。
2. 如果多本书被合并为一项，请确认每本书都在独立的子目录中，然后重新扫描。

## 了解更多

- [了解 Audiobookshelf 的媒体库组织方式](https://audiobookshelf.org/docs/documentation/libraries/common-content/overview/)
