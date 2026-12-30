---
outline: [2, 3]
description: 在 Android 手机上订阅 Olares 自托管 ntfy 服务的主题，从网页端发送一条通知并确认收到。
head:
  - - meta
    - name: keywords
      content: "Olares, ntfy, 推送通知, 主题订阅"
app_version: "1.0.17"
doc_version: "1.2"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/ntfy.md)为准。
:::

# 用手机接收 Olares 上的 ntfy 通知

同一台 ntfy 服务器上，订阅同一主题的人都能收到消息。请选择一串足够长的随机字符作为主题名并妥善保管。能访问这台服务器且知道主题名的人可能也能收发消息。

安装 ntfy 需要 Olares 1.12.7 或更高版本。

## 获取 ntfy 服务器地址

:::warning 升级前暂停发布消息
保持 ntfy 运行，暂停所有向 ntfy 发送消息的程序。确认磁盘有足够空间复制数据库和未过期的附件。升级成功后再恢复消息发布。
:::

1. 在应用市场安装 **ntfy**。
2. 打开**设置** > **应用** > **ntfy**，选择应用入口，复制**端点**中的 HTTPS 地址。
3. 在 Android 手机上开启 [LarePass VPN](../manual/larepass/private-network.md)，并允许 [ntfy 客户端](https://docs.ntfy.sh/subscribe/phone/)发送通知。

## 订阅主题并发送消息

1. 在手机客户端添加订阅。填写主题名，选择使用其他服务器，将端点地址粘贴到服务器地址栏。地址中无需加上主题名。
2. 从启动台打开 ntfy，在[网页端](https://docs.ntfy.sh/subscribe/web/)订阅并打开同一个主题。
3. 发送一条简短的测试消息，在手机上确认是否收到。

如果只有网页端收到了消息，请核对两端的服务器域名和主题名。手机可能仍在使用默认的 `ntfy.sh` 服务器。

## 了解更多

- [通过脚本和应用向 ntfy 发送通知](https://docs.ntfy.sh/publish/)
