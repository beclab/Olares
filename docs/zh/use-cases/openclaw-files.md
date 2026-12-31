---
outline: [2, 3]
title: 使用 OpenClaw 处理文件
description: 在 OpenClaw 中上传文件、分析内容并下载结果，或授权 OpenClaw 直接访问 Olares 首页和外部设备中的文件。
head:
  - - meta
    - name: keywords
      content: Olares, OpenClaw, 文件分析, 上传, 下载, 外部存储, CSV, 文件访问权限
app_version: "3.0.2"
doc_version: "1.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/openclaw-files.md)为准。
:::

<script setup>
import { withBase } from 'vitepress'
</script>

# 使用 OpenClaw 处理文件

如果只想针对某个文件提问，可以单独上传该文件，无需共享整个文件夹。要处理 Olares 上已有的文件，可以授权 OpenClaw 直接访问首页或外部设备中的文件。

## 学习目标

- 分析上传的文件并下载处理结果。
- 授予和撤销 OpenClaw 对首页或外部设备的访问权限。

## 前提条件

- Olares 1.12.8 或更高版本。
- 已安装 [OpenClaw](openclaw.md#安装-openclaw)，并能使用支持工具调用的模型[在浏览器中对话](openclaw.md#与-openclaw-对话)。

## 上传文件到 OpenClaw

OpenClaw 可以回答有关文件内容的问题、总结要点或分析数据。你可以直接在对话中查看结果，也可以让 OpenClaw 把结果保存为文件，供你下载。

你可以使用自己的文件，也可以下载 <a :href="withBase('/examples/openclaw/picnic-rsvp.csv')" download="picnic-rsvp.csv">picnic-rsvp.csv</a> 跟着操作。下面以一份野餐报名表为例，统计午餐订餐人数和饮食需求。

1. 在浏览器的对话界面中，点击右下角的 **Attachments**。
2. 点击 **Choose File** 选择文件，再点击 **Upload to sandbox**。单个文件最大为 8 MiB。
3. 点击 **Copy path** 复制文件路径，再点击 **Close** 返回对话。
4. 把路径粘贴到消息中，告诉 OpenClaw 你想做什么。

   ```text
   我要为野餐订午餐。参加的成人和儿童各有多少人？
   需要多少份素餐和多少份不含乳制品的餐食？
   只统计已确认参加的家庭。

   /home/sandbox/workspace/exchange/picnic-rsvp.csv
   ```

5. 在对话中查看结果。如果 OpenClaw 仍在处理任务时显示 `Couldn't read`，请等待最终回复。OpenClaw 可能会尝试用其他方式读取文件。

6. 继续提问，查看各家的订餐明细，了解还有哪些家庭没有回复。

   ```text
   请用一张表列出所有确认参加的家庭和各家的订餐数量，在表格末尾列出合计。
   表格下方只列出还没回复的家庭。
   ```

   ![OpenClaw 列出六个确认参加的家庭、各家订餐数量、合计和未回复的家庭](/images/manual/use-cases/openclaw-picnic.png#bordered)

7. 为了把统计结果发给供餐方，让 OpenClaw 把结果保存到原文件所在的文件夹。

   ```text
   请为供餐方生成一份 CSV 文件。每个确认参加的家庭占一行，最后加一行合计。
   列出成人和儿童人数、素餐份数和不含乳制品的餐食份数。
   将文件命名为 picnic-meals.csv，保存在原文件所在的文件夹。
   ```

8. 文件保存后，打开 **Attachments**，在 **Retrieve a generated file** 下只输入文件名，例如 `picnic-meals.csv`，点击 **Download**。

同一个 OpenClaw 实例中的所有对话都能访问 `/home/sandbox/workspace/exchange/` 下的文件。要在其他对话中使用已上传或生成的文件，点击 **New session**，在消息中附上文件路径即可。

## 访问 Olares 上已有的文件

OpenClaw 可以处理文件管理器中**首页**或**外部设备**下的文件。例如，备份照片前，你可以让它找出最占空间的文件。

:::warning 访问范围
默认情况下，OpenClaw 无法直接访问这两个目录。开启**首页**或**外部设备**的访问权限后，OpenClaw 可以读写所选目录及其子目录中的所有文件。你无法将访问范围限定到某个子文件夹。
:::

1. 打开 Olares 设置，进入**应用** > **OpenClaw** > **管理环境变量**。
2. 根据要访问的目录找到对应的环境变量。本例使用 `ALLOW_HOME_DIR_ACCESS`。

   | 文件管理器中的目录 | 环境变量 | 对话中使用的路径 |
   | --- | --- | --- |
   | **首页**（Home） | `ALLOW_HOME_DIR_ACCESS` | `/home/userdata/home/` |
   | **外部设备**（External） | `ALLOW_EXTERNAL_DIR_ACCESS` | `/home/userdata/external/` |

3. 点击环境变量旁的 <i class="material-symbols-outlined">edit_square</i>，选择 `true`，点击**确认**。
4. 点击**应用**，等待 OpenClaw 重启。
5. 在浏览器对话中，使用上表中的路径指定要查询的文件夹。本例使用**首页** > **图片**（Pictures）> **Picnic Photos**。请替换为你自己的文件夹名称。

   ```text
   我要备份野餐照片。这个文件夹里最大的五个文件是哪些？
   它们一共占用了多少空间？请不要修改任何文件。

   /home/userdata/home/Pictures/Picnic Photos/
   ```

6. 在回复中查看文件名和大小。
7. 要撤销访问权限，将同一个环境变量改为 `false`，点击**确认**，再点击**应用**，等待 OpenClaw 重启。
