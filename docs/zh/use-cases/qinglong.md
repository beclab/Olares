---
outline: [2, 3]
description: 青龙面板在 Olares 应用环境中运行脚本。可以先用一段打印时间的脚本熟悉定时任务和日志。
head:
  - - meta
    - name: keywords
      content: "Olares, Qinglong, 定时任务, JavaScript, 运行日志"
app_version: "0.0.16"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/qinglong.md)为准。
:::

# 用青龙面板定时运行脚本

青龙面板在 Olares 应用环境中运行脚本。可以先用一段打印时间的脚本熟悉定时任务和日志。

## 保存脚本

1. 在 Olares 1.12.6 或更高版本的应用市场安装 Qinglong。从启动台打开面板，按提示设置管理员账号和密码。
2. 在面板的脚本管理页面中，在脚本根目录新建 `clock.js`，写入以下内容并保存。

   ```js
   console.log(new Date().toISOString())
   ```

## 设置并运行任务

1. 新建定时任务，填写名称，将命令设为 `task clock.js`，定时规则设为 `0 9 * * *`，按面板时区每天 09:00 运行。
2. 保存并手动运行一次。打开日志查看脚本输出的 UTC 时间。无需继续运行时，请禁用该定时任务。

## 了解更多

- [在青龙面板中创建和管理任务](https://qinglong.online/guide/getting-started/first-task)
