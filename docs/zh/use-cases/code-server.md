---
outline: [2, 3]
description: Code Server 在浏览器中提供代码编辑器。文件管理器中的 Home/Code 对应编辑器里的 /home/coder。
head:
  - - meta
    - name: keywords
      content: "Olares, Code Server, 工作区, 项目目录"
app_version: "1.0.21"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/code-server.md)为准。
:::

# 用 Code Server 打开 Olares 中的项目

Code Server 在浏览器中提供代码编辑器。文件管理器中的 Home/Code 对应编辑器里的 `/home/coder`。

## 打开项目文件夹

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Code Server**。
2. 在文件管理器中打开 **Home** > **Code**，新建 `demo` 文件夹，或将已有项目复制到这里。
3. 从启动台打开 Code Server，选择 **File** > **Open Folder**，输入 `/home/coder/demo`。如果使用已有项目，请将 `demo` 换成实际文件夹名。

## 确认文件保存位置

1. 在编辑器中新建 `hello.txt`，输入一行文字并保存。
2. 在文件管理器中打开 `Home/Code/demo/hello.txt`，确认能看到刚才输入的内容。两边访问的是同一个文件。

## 了解更多

- [了解 VS Code 中的文件夹和工作区](https://code.visualstudio.com/docs/editing/workspaces/workspaces)
- [了解 code-server 扩展的安装方式](https://coder.com/docs/code-server/FAQ)
- [在 Code Server 中运行 Supabase 笔记示例](supabase.md#在-code-server-中运行笔记应用)
