---
connectionVersion: "1.12.7"
connectionLatestPath: /zh/use-cases/tradingagents
outline: [2, 3]
description: 在 Olares 上让 TradingAgents 通过 Router 调用本地 Glimmer 1.5 NVFP4 (Basalt)，使用历史行情进行对比分析，并导出 PDF 报告或 Markdown 对话记录。
head:
  - - meta
    - name: keywords
      content: Olares, TradingAgents, AI trading, multi-agent, local LLM, Glimmer 1.5, Basalt, market analysis, financial research
app_version: "1.0.14"
doc_version: "3.0"
doc_updated: "2026-12-31"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/tradingagents.md)为准。
:::

# 使用 TradingAgents 分析金融市场

<VersionRouteSelect />

TradingAgents 是一款在终端中使用的金融研究工具。你可以用自然语言提问，让多个 AI 智能体调用工具、分析行情，并在回答中查看数据来源。

:::warning 免责声明
TradingAgents 是一个开源的 AI 交易和市场分析辅助工具。它不提供经过认证的金融投资建议或任何收益保证。

Olares 提供运行 TradingAgents 的平台，但不运营、认可或控制 TradingAgents 软件或通过它进行的任何交易活动。Olares 对软件的分析结果不承担任何责任。

金融市场具有高风险，市场波动可能导致资金部分或全部损失。本指南中的策略、参数和示例仅用于技术演示，不代表交易建议。在交易前请确保您充分了解风险，并对基于这些 AI 生成报告的交易决策承担全部后果。

TradingAgents 项目开发者、贡献者和 Olares 对因使用本项目而导致的任何直接或间接损失不承担责任。
:::

## 开始前的准备

本指南适用于 Olares 应用包 1.0.14 中的 TradingAgents 1.0.4。你将使用历史行情对比两只证券，并将结果导出为 PDF。

本例通过 [Olares Router](./olares-router.md) 的 `default-chat` 路由在本机运行 Glimmer 1.5 NVFP4。模型推理在设备上完成，获取 Yahoo 历史行情仍然需要联网。

| 模型类型 | 模型 | 获取方式 |
| :--- | :--- | :--- |
| 聊天 | [Glimmer 1.5 NVFP4 (Basalt)](https://www.olares.com/market/app/market.olares/basaltmuseglimmer15nvfp4) | 从 Market 安装 |

1. 确认设备满足 [Basalt 的硬件要求](./llm-base-apps.md#basalt)，包括配备 24 GB 显存的 NVIDIA Blackwell GPU 和 R580 或更高版本的驱动。使用 GPU 独占模式时，先暂停占用 GPU 的其他模型。
2. 在应用市场搜索并安装 **Glimmer 1.5 NVFP4 (Basalt)**。从启动台打开该模型的控制台，等待模型下载完成且 **Engine** 显示 **Running**。

## 安装 TradingAgents

1. 打开应用市场（Market），搜索 **TradingAgents**。
2. 点击 **Get**，再点击 **Install**。安装时无需填写模型名称或 API Key。

:::warning 从旧版升级
如果连接信息只保存在旧安装页或 `Data/tradingagents/.env` 中，请在升级前妥善备份。升级会保留历史报告和应用内保存的配置。启动器不再读取旧文件，也会忽略在终端中通过 `export` 设置的模型参数和密钥。

请在首次设置时重新填写缺失的信息，或使用 `/model` 和 `/login` 配置。确认新配置可用后，可以删除可能含有明文密钥的旧 `.env` 文件。如果你在旧容器的 `~/.agents/skills` 中添加过技能，请在升级前备份，升级后恢复。
:::

## 通过 Router 连接 Glimmer {#连接本地模型}

### 确认模型和服务地址

1. 从启动台打开 **Router**，在 **Default models** 中找到 `default-chat`。记下原来的设置，更改这条路由会影响使用它的其他应用。
2. 如果当前目标不是 Glimmer，点击 **Edit route**，在 **Target model** 中选择本地的 `jesdga/Muse-Glimmer-1.5-Basalt:NVFP4`，点击 **Save**。确认路由指向该模型且显示 **Callable**。
3. <!--@include: ../reusables/ai-service-connections.md#router-openai-base-url-->

### 配置 TradingAgents

1. 从启动台打开 **TradingAgents**，网页终端会自动启动交互式命令行。如果已进入对话界面，输入 `/model`。
2. 在 **Where should answers come from?** 中选择 **OpenAI-compatible server**。
3. 依次填写以下信息，每填一项按一次 **Enter**。

   | 提示项 | 填写内容 |
   | --- | --- |
   | 服务地址 | 以 `/v1` 结尾的 Router 地址 |
   | 模型名称 | `default-chat` |
   | 服务端 API Key | 直接按 **Enter** 跳过。Olares 会向 Router 提供设备上运行的应用身份。 |
   | Tauric API Key（如有提示） | 本例可按 **Enter** 跳过。之后可输入 `/login`，选择 **Tauric** 补充密钥。 |

4. 输入 `/status`，确认模型为 `default-chat (openai-compatible)`。没有配置 Tauric 密钥时，显示 **Yahoo prices only**，仍可完成本例。如果上下文显示 **32.8k**，且启动时提示无法识别上下文窗口，请先[检查上下文窗口](#context-window)。

:::tip 其他连接方式
如需直连 DeepSeek 等服务商，请输入 `/model`，选择相应服务商并按提示操作。直连 Ollama 或 Muse 时，选择 **OpenAI-compatible server**，填写该服务的地址、准确的模型 ID 和所需的密钥。用 `/login` 可以更新服务商密钥。
:::

## 运行市场分析

在对话框中输入以下问题，按 **Enter** 提交。

```text
使用历史行情对比 AAPL 和 SPY 在 2026 年 1 月 5 日至 1 月 30 日的表现。用表格列出日期、收盘价和涨跌幅，注明数据来源。如果无法获取数据，请明确说明，不要编造价格。
```

留意终端是否为两只证券分别调用了 `price_history`。查看回答中的日期、数据来源和价格口径，例如收盘价是否已根据拆股和分红进行调整。注意区分每日涨跌幅和整个区间的涨跌幅。

你可以在同一会话中追问，例如“整个区间内，哪只证券的涨幅更大？”输入 `/new` 可开始新会话，输入 `/resume` 可恢复历史会话。

## 导出和查看报告 {#查看分析报告}

1. 确认要保存的内容是最近一次回答，输入 `/export`。
2. 在 **Export what?** 中选择 **PDF report**，将最近一次回答导出为 PDF。选择 **Markdown** 可保存完整对话，选择 **Both** 会生成两个文件。
3. 在 **Save to** 提示下按 **Enter**，接受建议的保存路径。新打开的网页终端默认将 PDF 保存到 `/app/data/reports/tradingagents-<会话 ID>.pdf`。
4. 等待终端提示保存成功。打开文件管理器（Files），进入 **Data** > **tradingagents** > **reports**，打开 PDF，核对问题、表格和数据来源。

如需恢复原来的模型，完成示例后再次编辑路由，选择原来的目标模型或 **Automatic**。

## 常见问题

### 第一次提问就提示上下文不足 {#context-window}

如果服务没有返回所选模型 ID 对应的上下文窗口，TradingAgents 会按 32,768 个 token 计算。请求还包含工具定义和系统指令，因此即使问题很短也可能超限，新建会话也未必有效。

1. 确认 `default-chat` 当前指向的模型。使用本地模型时，在 **Router** > **LLM** 中打开 **Model card**，查看单次请求可用的上下文长度。使用 Glimmer 时，还可以在 Basalt 应用的 [ENGINE_ARGS](./llm-base-apps.md#basalt-tuning) 中查看 `--max-context`。本例的服务端上限为 `262144`，客户端使用较小的窗口 `131072`。
2. 输入 `/exit` 退出命令行应用。打开 Files，备份 **Data** > **tradingagents** > **tradingagents** > **config.json**。
3. 在已有的 `providers` > `openai-compatible` 对象中添加或更新 `contextWindow` 字段，保留原有的 `baseURL` 和其他字段。以下为配置结构示例，请保留自己的 Router 地址。

   ```json
   {
     "providers": {
       "openai-compatible": {
         "baseURL": "https://router.laresprime.olares.com/v1",
         "contextWindow": 131072
       }
     }
   }
   ```

   只有后端单次请求支持至少 128K 个 token 时，才可使用示例值 `131072`。该设置仅影响客户端的计算，不会扩大服务端的容量。更换服务地址或切换 `default-chat` 背后的模型后，请重新核对该值。
4. 保存文件，回到 Bash 终端，运行 `tradingagents`。进入对话界面后输入 `/status`，本例应显示 **131k tokens**。重新提交问题。

### 终端显示 Process exited

点击 **Restart bash** 或打开新的终端标签页。如果看到 Bash 提示符，请运行 `tradingagents`。需要继续之前的对话时，输入 `/resume`。
