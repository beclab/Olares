---
outline: [2, 3]
description: 在 Olares 上用 Sim 搭建问题分级工作流，查看每次判断的依据，并邀请同事一起调整规则。
head:
  - - meta
    - name: keywords
      content: "Olares, Sim, 可视化工作流, 问题分级, 运行日志, 团队协作"
app_version: "0.1.6"
doc_version: "1.0"
doc_updated: "2026-12-10"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/sim.md)为准。
:::

# 用 Sim 和团队一起给问题排优先级

团队共用一个问题列表时，可以约定一条简单的规则：影响客户的问题优先处理。在 Sim 中，你可以把规则放在工作流画布上，用两条样例查看判断结果，再邀请同事一起调整。示例使用本地运行的 JavaScript 模块，无需配置模型或 API 密钥。

## 学习目标

- 根据问题标题和对客户的影响生成优先级。
- 比较两次运行记录，找到决定优先级的步骤。
- 按照分工为同事分配工作区权限。
- 将分级规则发布为 MCP 工具，并检查 Lares 是否能访问它。
- 将 Olares 文件中的故障报告添加到团队工作区。

## 搭建分级规则

使用 Olares 1.12.7 或更高版本。从启动台打开已安装的 Sim，并登录 Sim 账号。首次使用时可以先注册。

1. 在 Sim 工作区新建一个工作流，命名为 **Issue triage**。
2. 选中 **Start** 模块，在 **Inputs** 中添加两个输入：字符串类型的 `title`（问题标题）和布尔类型的 `affectsCustomers`（是否影响客户）。名称和大小写需要与下一步的代码一致。
3. 在画布上添加 **Function** 模块，把 **Start** 的输出端连接到 **Function** 的输入端。
4. 在 Function 模块中选择 **JavaScript**，输入以下代码。尖括号中的表达式分别读取 Start 的两个输入。

   ```javascript
   return {
     title: <start.title>,
     priority: <start.affectsCustomers> ? "urgent" : "normal"
   }
   ```

## 运行工作流，查看判断结果

1. 点击 **Run**，在标题中填写“客户无法结账”，将 `affectsCustomers` 设为 true，提交表单。
2. 在工作区打开 **Logs**，选择 **Issue triage** 的最新运行记录。在 **Log Details** 中打开 **Trace**，再选中 Function 步骤，即可看到问题标题和优先级 `urgent`。
3. 再运行一次，将标题改为“更新帮助页面”，把 `affectsCustomers` 设为 false。这次的优先级应为 `normal`。如果列表还没显示新记录，可以刷新日志列表。

如果优先级与预期不同，在该次运行的 Trace 中查看 Start 的输出。先确认 `affectsCustomers` 的实际值，再决定是修改提交的内容，还是调整 Function 中的规则。

## 邀请同事一起修改规则

要发送邀请邮件，请先为 Olares 账号配置 SMTP。收件人也需要能访问 Olares 上的 Sim 私有入口。

1. 以工作区管理员身份，在工作区顶部打开 **Invite teammates**，输入同事的邮箱。
2. 如果需要一起修改规则，选择 **Write**。只需查看工作流的同事可以使用 **Read**；需要管理成员的同事可以使用 **Admin**。选好权限后发送邀请。
3. 请同事打开邮件链接。如果出现 Sim 登录页，使用收件邮箱登录即可。首次使用 Sim 的同事需要用该邮箱注册。如果登录后没有进入目标工作区，再次打开邮件链接并接受邀请。
4. 两人打开同一个 **Issue triage** 工作流。有编辑权限的同事可以修改 Function 中的优先级名称。再次运行后，即可在新日志里看到修改后的结果。

## 将工作流发布给 MCP 客户端

Sim 可以通过模型上下文协议（MCP）提供已部署的工作流。客户端提交问题标题和客户影响，Sim 根据你在编辑器里验证过的规则计算优先级。

Olares 版提供两个入口。打开私有的 **Sim** 工作台来编辑工作流；连接 Lares 时使用独立的 **Sim Workflow MCP** 内部入口，并通过 Sim API 密钥认证。

### 把工作流发布为工具

1. 以 Sim 工作区管理员身份打开 **Issue triage**。在 **Start** > **Inputs** 中为 `affectsCustomers` 添加说明，例如“客户当前已经受到影响时为 true”。Lares 可以根据这段说明填写参数。
2. 先运行一次工作流，然后打开 **Deploy** > **General**，点击 **Deploy**。Sim 会发布当前版本。今后修改规则或输入字段后，回到这里点击 **Update**，调用方才能使用新版本。
3. 在 Sim 的 **Settings** > **MCP Servers** 中点击 **Add**，将服务命名为 `team_triage`，选择 **Access → Private**，然后点击 **Add Server**。打开 **Details** 并复制服务地址。保留其中从 `/api/mcp/serve/` 开始的完整路径，包括服务 ID。
4. 回到 **Issue triage**，打开 **Deploy** > **MCP**。将工具命名为 `triage_issue`，描述填写“按团队当前的规则给上报的问题分配优先级”。确认参数包含 `title` 和 `affectsCustomers`，选中 `team_triage`，点击 **Save Tool**。
5. 打开 **Deploy** > **API** > **Generate API Key**，创建一个有权调用此工作流的 Sim 密钥，供 MCP 客户端连接时使用。

### 检查 Lares 能否访问工具

在 Olares **设置** > **应用** > **Sim** 中选择 **Sim Workflow MCP**，复制其 **Endpoint** 地址，再拼上刚从 Sim 复制的服务路径。完整地址形如 `https://<MCP 入口域名>/api/mcp/serve/<服务 ID>`。先参考 [Lares 入门](lares.md)，选择支持工具调用的模型。

1. 在 Lares 打开 **Settings** > **MCP** > **Add server**。服务名填写 `team_triage`，传输方式选择 **Streamable HTTP**，在 **MCP URL** 中粘贴拼好的完整地址。
2. 在 **Headers** 中填入以下 JSON，将占位符替换为 Sim 密钥。点击 **Save**，检查工具列表中是否出现 `triage_issue`。如果没有，先停在这一步。服务显示已启用仅表示 Lares 接受了配置。

   ```json
   {"X-API-Key": "<你的 Sim API 密钥>"}
   ```

3. 新建 Lares 对话，输入：“有客户反馈现在无法结账。请调用 triage_issue 工具，标题填写‘客户无法结账’，告诉我工具返回的优先级。”如果 Lares 请求执行工具，核对参数后允许此次调用。
4. 打开 Sim 的 **Logs**，找到刚产生的 **Issue triage** 运行记录。将 Start 的输入和 Function 的结果与 Lares 中的调用对照。找到对应记录，才能确认这次分级确实经过了 Sim。如果工具能调用但仍使用旧规则，请检查 Sim 当前部署的版本。

在问题标题中加入容易辨认的编号。在 **Logs** 中找到触发类型为 **MCP**、状态为已完成的记录，然后核对输入标题和返回的优先级。如果同一标题出现两次，分别打开两条记录，对比执行 ID 和各步骤的时间，再检查是否有另一条 Lares 对话提交了相同标题。每次测试使用新的标题，便于区分。

如果看到 Olares 登录页，检查域名是否来自 **Sim Workflow MCP** 入口。如果工作流端点返回 401，检查密钥和请求头。直接访问 MCP 入口根路径会返回 404，请使用包含服务 ID 的完整路径。

## 将 Olares 文件中的故障报告放入工作区

如果问题附有故障报告，可以把它放入 Sim 工作区，方便同事查看同一份材料。

1. 在 **Olares 文件**中将报告下载到当前设备。
2. 打开 Sim 工作区的 **Files**，上传刚下载的文件，核对列表中的文件名和大小。Sim 保存的是一份副本；原报告更新后，需要重新上传修订版。
3. 如果只是留存或查阅较大的报告，可以直接使用工作区文件。如果要把报告作为执行附件，或导入知识库，请将每个文件控制在 **100 MiB 以内（含）**。更大的文档可以按章节拆分后导入。工作区的 Files 支持上传超过这个大小的文件。

示例中的分级规则只读取 Start 的两个输入。如果希望根据报告正文判断优先级，还需要给工作流增加文件输入和相应的处理步骤。
