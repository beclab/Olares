# AI service connections

<!-- #region router-openai-base-url -->
Copy the Router address from your browser. Keep only the protocol and domain, then append `/v1`. Replace the domain in this example with your own:

   ```text
   https://router.laresprime.olares.com/v1
   ```
<!-- #endregion router-openai-base-url -->

<!-- #region model-context-window -->
1. In Router, open **LLM**, find the model, and click the information icon at the right end of its row to open **Model card**.

   ![Open a model card from the Router LLM list](/images/manual/use-cases/router-model-card-entry.png#bordered)

2. Review **Context window** and **Engine args**. The llama.cpp model below uses `-c 104448` and `-np 1`: a 104448-token context budget for one request at a time. The card abbreviates this as 102K. For this instance, enter `104448` when a client asks for the token count.

   ![Read the exact llama.cpp context size in Router Engine args](/images/manual/use-cases/router-model-card-context.png#bordered)

:::tip Match the client's context setting
Set the client's context length to the model's effective per-request limit or lower. With parallel requests, llama.cpp's `-c` budget may be divided between slots or shared, depending on its cache settings. Check the per-request context reported by the running engine rather than assuming that each request gets the full budget. Review this setting when changing the model behind `default-chat`.
:::
<!-- #endregion model-context-window -->
