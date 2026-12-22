# Open WebUI 嵌入配置

<!-- #region configure-embeddings -->
Open WebUI 使用嵌入模型将文档文本转换成向量，以便检索。`default-embedding` 会调用 Router 中设置的默认嵌入模型。

以后更换 Router 的默认嵌入模型时，请先为已有文档重新建立索引，再进行检索。

1. 从启动台打开 Router。在 **Default models** 页面将 EmbeddingGemma 设为默认嵌入模型，等待同一页面中的 `default-embedding` 行显示为 **Callable**。
2. <!--@include: ./ai-service-connections.md#router-openai-base-url-->

3. 在 Open WebUI 中点击头像图标，进入 **Admin Panel** > **Settings**。
4. 在左侧边栏找到 **Capabilities**，选择 **Documents**。
5. 在 **Embedding** 区域填写以下设置：

   | 字段 | 值 |
   | :--- | :--- |
   | **Embedding Model Engine** | **OpenAI** |
   | **API Base URL** | 步骤 2 中的 Router Base URL，包含 `/v1` |
   | **Embedding Model** | `default-embedding` |
   | **Embedding Concurrent Requests** | `1` |

   如果 API 密钥字段要求必填，填写 `olares`。将并发请求数设为 `1`，可避免批量处理文档时同时向本地模型发送过多请求。

6. 点击 **Save**。
7. 如果已有文档使用其他嵌入模型建立了索引，滚动到 **Danger Zone**，点击 **Reindex Vectors** 旁的 **Reindex** 并确认。等待显示 **Reindex complete** 后，再检索这些文档。
<!-- #endregion configure-embeddings -->
