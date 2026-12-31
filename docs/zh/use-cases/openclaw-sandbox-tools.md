---
outline: [2, 3]
title: 管理 OpenClaw 沙盒工具
description: 允许 OpenClaw 在 SSH 沙盒中使用指定工具，在不再需要时撤销权限，并在沙盒中安装技能所需的软件。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, SSH 沙盒, 工具权限, PDF, 技能, 依赖
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-sandbox-tools.md)为准。
:::

# 管理 OpenClaw 沙盒工具

当你在对话中让 OpenClaw 完成一项任务时，它可能会调用工具或执行命令。在 Olares 上，这些命令会在一个独立的环境中运行，这个环境称为 SSH 沙盒。

SSH 沙盒与 **OpenClaw CLI (SSH)** 终端各有独立的文件系统。在终端中安装的软件，OpenClaw 在对话中不一定能用。

你可以指定 OpenClaw 能在沙盒中使用哪些工具，也可以根据需要在沙盒中安装其他软件。

## 学习目标

- 允许 OpenClaw 在沙盒中使用指定工具，并在不再需要时撤销权限。
- 在沙盒中安装技能所需的软件。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，可以[在浏览器中对话](openclaw.md#与-openclaw-对话)。

## 允许在沙盒中使用工具

如果 OpenClaw 在对话中无法使用某个工具，请先[检查沙盒权限](openclaw-common-issues.md#为什么-openclaw-在对话中无法使用某个工具)。下面以允许 OpenClaw 使用 `pdf` 工具分析 PDF 文档为例。要添加其他工具，将 `pdf` 替换为相应的工具 ID 即可。

这项更改也会影响使用同一套沙盒设置的群聊。模型本身需要支持这个工具，明确禁止使用该工具的规则仍然有效。

:::warning 只运行你信任的命令
SSH 沙盒隔离了文件，但其中运行的代码仍能访问局域网内的服务。在 OpenClaw 终端中执行不可信的命令可能会泄露你的凭据或更改你的设置。
:::

1. 从启动台打开 **OpenClaw CLI (SSH)**，运行以下命令，保存输出结果，以便日后撤销更改。

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. 将 `pdf` 添加到允许列表。命令会替换整个列表，请根据第 1 步的输出选择相应的命令。

   - 如果返回了一个列表，参考下面的示例。第一个列表保留所有现有工具，并在末尾加上 `"pdf"`。`--expect-current-json` 后的列表必须与当前列表完全一致，顺序也要相同。如果你的列表与示例不同，请先修改命令中的两个列表，再执行命令。

     ```bash
     openclaw config set tools.sandbox.tools.alsoAllow \
       '["web_search","web_fetch","memory_search","memory_get","pdf"]' \
       --strict-json \
       --expect-current-json '["web_search","web_fetch","memory_search","memory_get"]'
     ```

   - 如果显示 `Config path is valid but unset`，运行以下命令创建一个只包含 `pdf` 的列表。

     ```bash
     openclaw config set tools.sandbox.tools.alsoAllow '["pdf"]' --strict-json --expect-current-absent
     ```

   如果命令提示当前值已更改，请重新执行第 1 步，再根据最新列表调整命令。

3. 检查配置和沙盒权限。

   ```bash
   openclaw config validate
   openclaw sandbox explain
   ```

4. 确认 `allow` 下列出了 `pdf` 和原先保留的工具。此次更改无需重启 Gateway。

## 撤销工具权限

不再需要某个工具时，从最新的列表中移除它。这样可以保留之后添加的其他工具权限。

1. 在 **OpenClaw CLI (SSH)** 中获取最新列表。

   ```bash
   openclaw config get tools.sandbox.tools.alsoAllow --json
   ```

2. 将当前列表填在 `--expect-current-json` 后。在第一个列表中，只移除 `"pdf"`。如果列表中原来只有 `pdf`，第一个列表请填写 `'[]'`。

   ```bash
   openclaw config set tools.sandbox.tools.alsoAllow \
     '["web_search","web_fetch","memory_search","memory_get"]' \
     --strict-json \
     --expect-current-json '["web_search","web_fetch","memory_search","memory_get","pdf"]'
   ```

3. 再次运行 `openclaw config validate` 和 `openclaw sandbox explain`。确认 `allow` 下不再列出 `pdf`，其他工具仍在列表中。

## 在沙盒中安装依赖

如果在对话中使用技能时提示找不到某个命令，可以让 OpenClaw 在 SSH 沙盒中安装所需的工具。

1. [查看技能的要求](openclaw-skills.md#查看可用技能)，在技能说明中找到相应工具的安装命令。
2. 把安装命令粘贴到对话中，让 OpenClaw 在 SSH 沙盒中执行。只安装你信任的软件包。
3. 安装完成后，[再次使用该技能](openclaw-skills.md#在对话中使用技能)，检查它能否完成任务。
