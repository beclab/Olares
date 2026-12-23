---
outline: [2, 3]
description: Netdata 读取 Olares 主机的系统指标。你可以比对 CPU 或内存用量突增的时间与同期告警。
head:
  - - meta
    - name: keywords
      content: "Olares, Netdata, 监控, 告警, SMTP"
app_version: "1.0.19"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/netdata.md)为准。
:::

# 用 Netdata 查看资源用量和告警

Netdata 读取 Olares 主机的系统指标。你可以比对 CPU 或内存用量突增的时间与同期告警。

## 查看资源用量变化

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Netdata。从启动台打开本地监控面板。
2. 打开 CPU 和内存图表，选择包含设备变慢时段的时间范围。刚安装时，请等待图表出现采样数据。

## 排查告警

1. 打开告警页面，选择当前告警或同一时段内的历史事件。
2. 查看指标、阈值和发生时间。打开关联图表，判断数值是否已恢复正常。

## 配置邮件通知前的检查

:::warning SMTP 传输安全
此版本的 `msmtp` 配置关闭了 TLS。请勿通过未加密的连接发送凭据。如果邮件服务要求 TLS，或没有受保护的邮件中继，请在面板中查看告警。
:::

安装包从 [Olares 发信设置](../manual/configure-smtp.md)读取 SMTP 服务器和发件人，收件人由 Netdata 单独管理。使用兼容的中继时，请参照 [Netdata 邮件配置和测试步骤](https://learn.netdata.cloud/docs/alerts-&-notifications/notifications/agent-dispatched-notifications/email)，在 `health_alarm_notify.conf` 中设置 `DEFAULT_RECIPIENT_EMAIL`，从 Netdata 容器发送测试通知并检查目标邮箱。

## 了解更多

- [了解 Netdata 图表操作](https://learn.netdata.cloud/docs/dashboards-and-charts/charts)
