---
outline: [2, 3]
description: 在 Olares 上用 Radicale 创建日历或通讯录，通过 LarePass VPN 连接 Android 上的 DAVx⁵ 并检查双向同步。
head:
  - - meta
    - name: keywords
      content: "Olares, Radicale, CalDAV, CardDAV, 日历同步"
app_version: "1.0.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/radicale.md)为准。
:::

# 用 Radicale 同步日历和通讯录

Radicale 通过 CalDAV 同步日历，通过 CardDAV 同步通讯录。[DAVx⁵](https://radicale.org/v3.html#davx⁵) 可以通过同一个服务器地址发现这两类数据。

:::warning 添加数据前先检查访问权限
应用市场提供的默认配置接受任意用户名和密码。用户名用于区分数据空间，单靠密码无法保护数据。仅在你信任所有能访问该入口的用户时使用此配置。请勿将入口设为公开。
:::

安装 Radicale 需要 Olares 1.12.7 或更高版本。

## 创建日历或通讯录

:::info 升级后检查同步
升级前，请确认磁盘有足够空间复制日历和通讯录。升级后，在客户端编辑一条日程或联系人，确认更改已同步后再删除 `*.old-owner-backup` 备份目录。
:::

1. 在应用市场安装 **Radicale**，从启动台打开应用。
2. 为这次测试选一个用户名和独立密码。登录后创建名为 `Test` 的日历或通讯录。
3. 打开**设置** > **应用** > **Radicale**，选择 **Radicale** 入口，复制**端点**中的 HTTPS 地址。

## 连接 Android 手机

1. 在手机上开启 [LarePass VPN](../manual/larepass/private-network.md)。后台同步需要客户端能直接访问入口，无需在浏览器中登录。请先了解[内部入口的访问权限](../manual/olares/settings/manage-entrance.md)，确认适用后将认证级别设为**内部**。
2. 在 DAVx⁵ 中选择用基础地址和用户名添加账号。填写端点地址和刚才使用的 Radicale 用户名及密码，勾选 `Test` 进行同步。
3. 在手机的 `Test` 中新建一个测试日程或联系人。用相同账号在另一台设备上同步，找到并修改该条目，再在手机上同步查看变化。

## 了解更多

- [将其他日历和通讯录客户端连接到 Radicale](https://radicale.org/v3.html#supported-clients)
- [了解 Radicale 的访问控制规则](https://radicale.org/v3.html#authorization-and-rights)
