---
outline: [2, 3]
description: Uptime Kuma 从 Olares 设备发起网站检查。请选择应用无需借助你的浏览器登录状态即可访问的地址。
head:
  - - meta
    - name: keywords
      content: "Olares, Uptime Kuma, 可用性, HTTP, 通知"
app_version: "1.0.12"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/uptime-kuma.md)为准。
:::

# 用 Uptime Kuma 监控网站

Uptime Kuma 从 Olares 设备发起网站检查。请选择应用无需借助你的浏览器登录状态即可访问的地址。

## 添加监控项

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Uptime Kuma，从启动台打开应用并创建管理员账号。
2. 添加 HTTP(S) 监控项，填写名称和你管理的页面的完整 HTTPS 地址。首次检查可保留默认间隔并保存。

## 确认监控结果

1. 打开监控项，查看首次状态和响应时间。登录页面也可能返回成功状态码，即使目标内容并未加载。
2. 如果需要检查实际内容，请选择 HTTP(S) 关键词监控，填写目标页面特有的短语。如需告警，请配置并测试通知渠道，再将其关联到监控项。

## 了解更多

- [了解 Uptime Kuma 的监控和通知类型](https://github.com/louislam/uptime-kuma#-features)
