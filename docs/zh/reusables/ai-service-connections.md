# AI 服务连接

<!-- #region router-openai-base-url -->
复制浏览器中的 Router 地址，只保留协议和域名，再加上 `/v1`。将下方示例中的域名替换为你自己的域名：

   ```text
   https://router.laresprime.olares.com/v1
   ```
<!-- #endregion router-openai-base-url -->

<!-- #region model-context-window -->
1. 在 Router 中打开 **LLM** 页面，找到模型，点击所在行最右侧的信息图标，打开 **Model card**。

   ![从 Router 的 LLM 列表打开模型卡片](/images/manual/use-cases/router-model-card-entry.png#bordered)

2. 查看 **Context window** 和 **Engine args**。下图中的 llama.cpp 模型使用 `-c 104448` 和 `-np 1`，每次处理一个请求，上下文预算为 104448 token。模型卡片将它简写为 102K。为这个实例配置客户端时，token 数量填写 `104448`。

   ![在 Router 的 Engine args 中查看 llama.cpp 的精确上下文大小](/images/manual/use-cases/router-model-card-context.png#bordered)

:::tip 同步客户端上下文设置
客户端的上下文长度应设为模型实际的单请求上限或更小。启用并发请求时，llama.cpp 的 `-c` 预算可能按请求槽位分配或共享，具体取决于缓存设置。请检查运行中引擎报告的单请求上下文，不要直接将完整预算填给每个请求。更换 `default-chat` 指向的模型后，同步检查该设置。
:::
<!-- #endregion model-context-window -->
