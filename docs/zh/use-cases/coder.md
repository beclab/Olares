---
outline: [2, 3]
description: 在 Olares 上使用 Coder 的 Docker 模板创建开发工作区，在网页终端中保存项目文件并重新打开。
head:
  - - meta
    - name: keywords
      content: "Olares, Coder, Docker, 开发环境"
app_version: "1.0.23"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/coder.md)为准。
:::

# 在 Coder 中创建开发工作区

Coder 可以在 Olares 设备上运行开发环境。应用市场提供的安装包已包含 Docker 服务，并会自动配置 Coder 的访问地址。

## 配置 Docker 工作区模板

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Coder**，从启动台打开应用。
2. 首次使用时，创建管理员账号并登录 Coder 控制台。
3. 打开 **Templates**。如果还没有 Docker 模板，请[使用 Docker 示例创建模板](https://coder.com/docs/templates/managing-templates)，检查配置后发布。

## 打开工作区

1. 选择 Docker 模板，点击 **Create Workspace**，为工作区命名。
2. 等待工作区启动，打开网页终端。Docker 示例模板将用户主目录保存在持久卷中。在终端中运行以下命令。

   ```sh
   mkdir -p ~/projects
   echo "Hello from Olares" > ~/projects/hello.txt
   ```

3. 关闭终端，在 **Workspaces** 中找到同一个工作区，重新打开终端，运行 `cat ~/projects/hello.txt` 查看文件内容。

不同模板保存文件的位置可能不同。删除工作区前，请先确认项目文件的存储位置并做好备份。

## 了解更多

- [启动和停止 Coder 工作区](https://coder.com/docs/workspaces/workspace-management#start-and-stop-workspaces)
