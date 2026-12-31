---
outline: [2, 3]
description: 将 AFFiNE 桌面端连接到 Olares 上的自托管服务器，在浏览器和桌面端之间同步同一个工作区。
head:
  - - meta
    - name: keywords
      content: "Olares, AFFiNE, 自托管, 工作区同步"
app_version: "1.0.31"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/affine.md)为准。
:::

# 在桌面端同步 Olares 上的 AFFiNE 工作区

AFFiNE 桌面端可以打开本地工作区，也可以连接 Olares 上的工作区。要让两端都能看到更新，请在浏览器和桌面端打开同一个服务器工作区。

## 初始化服务器

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **AFFiNE**。
2. 打开**设置** > **应用** > **AFFiNE**，选择 **AFFiNE** 入口，复制**端点**中的 HTTPS 地址。
3. 首次配置时，将 `https://<affine-host>/admin/setup` 中的域名替换为端点域名，在浏览器中打开该地址，[创建首个管理员账号](https://docs.affine.pro/self-host-affine/install/after-installation#create-the-first-admin-account)。
4. 从启动台打开 AFFiNE，使用该账号登录，在服务器上创建工作区。

## 连接桌面端

1. 在电脑上开启 [LarePass VPN](../manual/larepass/private-network.md)，让桌面端能够访问内部入口。
2. 打开 AFFiNE 桌面端左上角的[工作区列表](https://docs.affine.pro/self-host-affine/install/after-installation#optional---connect-your-affine-in-desktop-app)，添加自托管服务器。粘贴之前复制的 HTTPS 端点地址，末尾无需加 `/admin/setup`。
3. 使用同一账号登录该服务器，打开刚创建的工作区。
4. 在桌面端新建页面，回到浏览器确认页面已同步。如果看不到新页面，请核对两端选择的服务器和工作区。

## 了解更多

- [导出和导入 AFFiNE 工作区](https://docs.affine.pro/core-concepts/elements-of-affine/workspaces#export-and-import-workspace-data)
