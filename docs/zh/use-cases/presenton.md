---
connectionVersion: "1.12.7"
connectionLatestPath: /zh/use-cases/presenton
outline: [2, 3]
description: 在 Olares 上用 Presenton 制作一页幻灯片，对照素材核对内容，再导出为可编辑的 PowerPoint 文件或 PDF。
head:
  - - meta
    - name: keywords
      content: "Olares, Presenton, 自托管, 演示文稿, PowerPoint, PDF, AI Router, MCP, Lares, Hermes Agent"
app_version: "0.0.13"
doc_version: "2.0"
doc_updated: "2026-12-04"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/presenton.md)为准。
:::

# 使用 Presenton 创建可编辑的演示文稿

Presenton 使用 Olares Router 中配置的默认对话模型，将提示词或文档转换为幻灯片。本例将为社区花园制作一页志愿者招募公告。你可以在 PowerPoint 中继续编辑，也可以导出为 PDF 分享。

## 前提条件

- 一台运行 Olares 1.12.7 或更高版本的 amd64 设备。
- 已在 Router 的 **Default models** 页面选好可用的对话模型。Presenton 通过 `default-chat` 调用该模型。参见[从 Router 获取连接信息](./olares-router.md#从-router-获取连接信息)。

## 安装 Presenton

1. 打开应用市场，搜索 Presenton。
   <!-- ![应用市场中的 Presenton](/images/manual/use-cases/presenton.png#bordered) -->
2. 点击**获取**，再点击**安装**，等待安装完成。

:::info 首次设置
从启动台打开 Presenton，创建管理员账号。密码至少需要 8 个字符。创建完成后，使用该账号登录。
:::

## 根据提示词制作幻灯片

### 填写演示要求并选择模板

1. 在 Presenton 的 Dashboard 页面，点击 **Create new Presentation**。
2. 选择演示模式。

   - **Standard**：适合想自己挑选模板的场景。先选模板，再检查大纲。本例使用此模式。
   - **Smart**：适合希望 Presenton 根据每页内容自动设计布局的场景。

3. 在 **Presentation brief** 中说明想展示的内容。本例使用以下提示词：

   ```text
   Create one introductory slide for the Portland Library Community Garden.
   Volunteers meet on Saturdays at 9 AM. Maya Chen coordinates the group.
   The garden welcomes new volunteers. Use a short title and readable English text.
   ```

4. 点击 **Auto slides**，设置需要的页数。可以选择列表中的建议值，也可以在列表上方输入数字，再按回车键。本例的公告只需一页，输入 `1`。

   ![Standard 模式下的社区花园提示词，页数已设为 1](/images/manual/use-cases/presenton-slide-count.png#bordered)

5. 选择幻灯片的语言。本例选择 **English**。点击提示词输入框右下角的箭头继续。
6. 在 **Select Template** 页面，点击适合演示主题的模板，生成大纲。本例使用 **Verdant**。

   ![模板选择页面，Verdant 位于第二行中间](/images/manual/use-cases/presenton-select-template.png#bordered)

### 检查大纲并生成幻灯片

1. 确认页数，并对照提示词检查大纲。点击需要修改的文字即可编辑。
2. 点击 **Continue**，生成幻灯片并打开编辑器。

   ![社区花园幻灯片的大纲，页面下方有 Continue 按钮](/images/manual/use-cases/presenton-garden-outline.png#bordered)

## 编辑并导出幻灯片

1. 对照提示词检查幻灯片内容，确认文字能完整显示。双击需要修改的文字，编辑完成后点击文本框外的空白处。

   ![正在编辑志愿者招募公告的文字，右上角有 Export 按钮](/images/manual/use-cases/presenton-edit-slide-text.png#bordered)

2. 点击右上角的 **Export**。如需在 PowerPoint 中继续编辑，选择 **PPTX**；如需分享给他人阅读，选择 **PDF**。

## （可选）用 AI 助手创建演示文稿

本例将 Lares 连接到 Presenton，再让 Lares 根据文本文件生成演示文稿。生成后，可以在 Presenton 中查看和编辑。

### 前提条件

- 已安装 Presenton 0.0.10 或更高版本，并拥有 Presenton 管理员账号。
- 已在同一台 Olares 设备上配置 [Lares](./lares.md)，并为其选好支持工具调用的对话模型。

### 获取 Presenton 服务地址和 API 密钥

**服务地址**

1. 打开 Olares **设置**，进入**应用** > **Presenton**。
2. 在**入口**下选择 **Presenton Agent API**。
3. 在**端点配置**下，点击**端点**旁的复制图标，复制 URL。

   ![Olares 设置中的 mcp 页面，高亮处为端点 URL 和复制图标](/images/manual/use-cases/presenton-agent-entrance.png#bordered)

**API 密钥**

1. 在 Presenton 中，进入 **Settings** > **Admin**，在 **Manage access** 下选择 **API keys**。
2. 在 **Generate API key** 下，选择用于创建和保存幻灯片的账号，填写密钥名称（例如 `Lares`），选择有效期，然后点击 **Generate key**。
3. 在 **API keys** 列表中，点击新密钥旁的复制图标。

### 在 Lares 中配置 MCP 连接

1. 打开 Lares，点击左下角的 **Settings**，选择 **MCP**，再点击 **Add server**。
2. 在 **Server name** 中输入 `presenton`，在 **Transport** 中选择 **Streamable HTTP**。
3. 在 **MCP URL** 中粘贴刚才复制的 **Presenton Agent API** 端点地址，并在末尾加上 `/mcp`。例如，如果复制的地址为 `https://api.alice123.olares.com`，则填写 `https://api.alice123.olares.com/mcp`。
4. 将以下 JSON 粘贴到 **Headers**，把 `<your-presenton-api-key>` 替换为从 Presenton 复制的密钥。保留 `Bearer` 后面的空格。

   ```json
   {"Authorization": "Bearer <your-presenton-api-key>"}
   ```

5. 点击 **Save**。`presenton` 会出现在 **MCP servers** 列表中。
6. 在 Lares 中新建对话，发送以下提示词。如果 Lares 请求允许运行 Presenton 工具，点击 **Allow once**。看到回复中列出 **Verdant** 等模板，即可确认连接成功。

   ```text
   列出 Presenton 的内置模板。可以使用 Verdant 吗？
   ```

   ![Lares 列出 Presenton 的内置模板，并确认 Verdant 可用](/images/manual/use-cases/presenton-lares-templates.png#bordered)

### 根据文本文件生成幻灯片

1. 将素材保存为纯文本文件。如果素材来自 PDF，先把相关文字复制到文本文件中。本例将以下内容保存为 `garden-brief.txt`：

   ```text
   Portland Library Community Garden
   Coordinator: Maya Chen
   Volunteer meeting: every Saturday at 9 AM
   New volunteers are welcome.
   ```

2. 在同一个 Lares 对话中，点击输入框旁的 **+**，选择 **File**，添加 TXT 文件。将附件和以下提示词一起发送：

   ```text
   把附件 garden-brief.txt 上传到 Presenton。保留 Presenton 返回的文件路径，稍后用它生成幻灯片。
   ```

   等待 Lares 确认上传成功，并显示 Presenton 返回的文件路径。

   ![Lares 确认 garden-brief.txt 已上传，并显示 Presenton 返回的文件路径](/images/manual/use-cases/presenton-lares-attachment.png#bordered)

3. 让 Lares 根据已上传的文件生成幻灯片：

   ```text
   根据已上传的文件，用 Verdant 模板生成一页英文幻灯片。
   生成后，请把编辑器链接发给我。
   ```

4. 打开 Lares 返回的编辑器链接，对照 TXT 文件核对幻灯片内容，再[编辑并导出幻灯片](#编辑并导出幻灯片)。

## 了解更多

- [Presenton 官方文档](https://docs.presenton.ai/)：使用 Presenton API 创建演示文稿。
- [Lares](./lares.md)：在对话中管理 Olares 应用并开展研究。
- [Hermes Agent](./hermes.md)：在 Olares 上配置 Hermes 并开始首次对话。
