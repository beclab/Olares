---
outline: [2, 3]
description: LibreSpeed 测量浏览器到所选服务器之间的网络速度。选择 Olares 设备时，结果反映当前设备与 Olares 之间的连接情况，可能与宽带接入速度不同。
head:
  - - meta
    - name: keywords
      content: "Olares, LibreSpeed, 带宽, 延迟, 测速记录"
app_version: "1.0.15"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/librespeed.md)为准。
:::

# 用 LibreSpeed 测量网络速度

LibreSpeed 测量浏览器到所选服务器之间的网络速度。选择 Olares 设备时，结果反映当前设备与 Olares 之间的连接情况，可能与宽带接入速度不同。

## 选择测速模式和历史记录设置

1. 在 Olares 1.12.7 或更高版本的应用市场安装 LibreSpeed。保留 `MODE` 的默认值 `dual`，可以选择本地或已配置的远程服务器。只测本地服务器时可以选择 `standalone`。
2. 决定是否保存结果。`TELEMETRY` 默认开启。请设置 `PASSWORD` 保护 `/results/stats.php`，或关闭测速记录。密码留空时，能够访问历史页面的人可以查看结果。

## 开始测速

1. 在待测设备上从启动台打开 LibreSpeed。如果出现服务器列表，选择本地测速点。
2. 开始测速，等待显示下载速度、上传速度和延迟。比较不同网络时，请保持测速服务器不变。

## 了解更多

- [了解 LibreSpeed 测速和记录选项](https://github.com/librespeed/speedtest#features)
