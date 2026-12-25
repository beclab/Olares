---
outline: [2, 3]
description: 用 Hermes Agent 分析上传的文件、下载处理结果，并访问 Olares 文件管理器中首页和外部设备下的文件。
head:
  - - meta
    - name: keywords
      content: Olares, Hermes Agent, 文件分析, 文件上传, 外部存储, CSV
app_version: "1.0.4"
doc_version: "1.0"
doc_updated: "2026-12-25"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/hermes-files.md)为准。
:::

<script setup>
import { withBase } from 'vitepress'
</script>

# 使用 Hermes Agent 处理文件

如果只想针对某个文件提问，可以单独上传该文件，无需让 Hermes 访问整个文件夹。要处理 Olares 上已有的文件，你也可以授权 Hermes 直接访问文件管理器中的**首页**（Home）或**外部设备**（External）。

## 学习目标

- 针对上传的文件提问，下载处理结果。
- 允许 Hermes 访问**首页**或**外部设备**下的文件。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [Hermes Agent](hermes.md#安装-hermes-agent)，可以[在浏览器中对话](hermes.md#方式一-在浏览器中对话)。

## 上传文件到 Hermes Agent

Hermes 可以回答有关文件内容的问题、总结要点或分析数据。你可以直接在对话中查看结果，也可以让 Hermes 将结果保存为文件以供下载。

你可以使用自己的文件，也可以下载 <a :href="withBase('/examples/hermes/expenses.csv')" download>expenses.csv</a> 跟着操作。下面以这份消费记录为例，让 Hermes 按类别汇总 12 月的支出。

1. 在浏览器的对话界面中，点击右下角的 **Attachments**。
2. 点击 **Choose File** 选择文件，再点击 **Upload to sandbox**。单个文件最大为 8 MiB。
3. 点击 **Copy path** 复制文件路径，再点击 **Close** 返回对话。
4. 把文件路径粘贴到消息中，告诉 Hermes 你想做什么。如果需要下载结果，可以像下面这样让 Hermes 把结果保存到同一文件夹。

   ```text
   根据 /home/sandbox/workspace/exchange/expenses.csv，我在 12 月一共花了多少钱？
   请按类别汇总，告诉我哪类支出最多。
   将各类支出的合计金额保存到 /home/sandbox/workspace/exchange/spending-summary.csv。
   请保留原文件，不要修改。
   ```

5. 如果出现 **Approval needed**，检查待执行的命令，然后点击 **Run**。
6. 在对话中查看分析结果。

   ![Hermes 按类别汇总 12 月的支出，并给出 spending-summary.csv 的保存路径](/images/manual/use-cases/hermes-spending-summary.jpg#bordered)

7. （可选）要下载结果，打开 **Attachments**，在 **Retrieve a generated file** 下输入文件名，点击 **Download**。本例中的文件名为 `spending-summary.csv`。

在同一个 Hermes 实例中，你可以在任意对话里使用 `exchange` 文件夹中的文件，无需重复上传。

<span id="创建和复用技能"></span>如果经常分析类似的文件，你可以[将操作步骤保存为技能](hermes.md#创建和复用技能)，在新对话中复用。

## 访问 Olares 上已有的文件

Hermes 可以处理**首页**下的文件，也可以处理 U 盘等**外部设备**中的文件。

默认情况下，Hermes 无法直接访问这两个目录。开启其中一个目录的访问权限后，Hermes 可以读写整个目录及其子目录中的所有文件。此设置无法将访问范围限定到某个子文件夹。

1. 打开 Olares 设置，进入**应用** > **Hermes Agent** > **管理环境变量**。
2. 根据要访问的目录找到对应的环境变量。本例使用 `ALLOW_HOME_DIR_ACCESS`。

   | 文件管理器中的目录 | 环境变量 | 对话中使用的路径 |
   | --- | --- | --- |
   | **首页**（Home） | `ALLOW_HOME_DIR_ACCESS` | `/home/userdata/home/` |
   | **外部设备**（External） | `ALLOW_EXTERNAL_DIR_ACCESS` | `/home/userdata/external/` |

3. 点击环境变量旁的 <i class="material-symbols-outlined">edit_square</i>，选择 `true`，点击**确认**。
4. 点击**应用**，等待 Hermes Agent 重启。
5. 在浏览器对话中，先把上表中对应的路径告诉 Hermes，再针对你感兴趣的文件夹提问。本例使用**首页** > **文档**（Documents）> **Travel**。请将文件夹名称替换为你自己的。

   ```text
   我的 Olares 首页目录是 /home/userdata/home/。
   帮我看看 Documents 里的 Travel 文件夹，哪类文件最占空间？
   按文件类型统计数量和总大小，不统计子文件夹。
   ```

6. 如果出现 **Approval needed**，检查待执行的命令，然后点击 **Run**。
7. 在对话中查看结果。
