---
outline: [2, 3]
description: Jupyter Notebook 提供个人 Python 工作区。将笔记本保存在 work/Home 下，就能从 Olares 文件管理器中找到它。
head:
  - - meta
    - name: keywords
      content: "Olares, Jupyter Notebook, Python, 内核, GPU"
app_version: "1.0.6"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/jupyter-notebook.md)为准。
:::

# 在 Jupyter Notebook 中运行 Python 笔记本

Jupyter Notebook 提供个人 Python 工作区。将笔记本保存在 `work/Home` 下，就能从 Olares 文件管理器中找到它。

## 选择运行环境

1. 在 Olares 1.12.7 或更高版本的应用市场安装 **Jupyter Notebook**。本例选择 **CPU** 即可。需要 GPU 加速时，请确认设备满足应用市场列出的显存和内存要求，再选择 **NVIDIA GPU**。
2. 从启动台打开应用，在文件列表中进入 `work/Home`。如果当前已经在 `work` 下，直接打开 `Home`。

## 运行代码并保存笔记本

1. 新建笔记本，选择 Python 内核，将笔记本命名为 `hello.ipynb`。
2. 在第一个单元格中输入 `print(6 * 7)`，按 **Shift+Enter**，确认输出为 `42`。
3. 保存笔记本，在文件管理器的 **Home** 下查找 `hello.ipynb`。

## 了解更多

- [创建并运行 Jupyter 笔记本](https://jupyter-notebook.readthedocs.io/en/stable/notebook.html#creating-a-new-notebook-document)
- [用 JupyterHub 管理多用户笔记本环境](jupyterhub.md)
