# Open WebUI embedding setup

<!-- #region configure-embeddings -->
Open WebUI uses an embedding model to turn document text into vectors for retrieval. `default-embedding` uses the default embedding model selected in Router.

If you change Router's default embedding model later, reindex your existing documents before searching them.

1. Open Router from Launchpad. On **Default models**, set EmbeddingGemma as the default embedding model. Wait until the `default-embedding` row on the same page shows **Callable**.
2. <!--@include: ./ai-service-connections.md#router-openai-base-url-->

3. In Open WebUI, select your profile icon, then go to **Admin Panel** > **Settings**.
4. On the left sidebar, find **Capabilities** and select **Documents**.
5. Under **Embedding**, enter the following settings:

   | Field | Value |
   | :--- | :--- |
   | **Embedding Model Engine** | **OpenAI** |
   | **API Base URL** | The Router Base URL from step 2, including `/v1` |
   | **Embedding Model** | `default-embedding` |
   | **Embedding Concurrent Requests** | `1` |

   If the API key field requires a value, enter `olares`. Setting concurrent requests to `1` limits the load on your local model while processing documents.

6. Click **Save**.
7. If you already indexed documents with another embedding model, scroll to **Danger Zone**, click **Reindex** beside **Reindex Vectors**, and confirm. Wait for **Reindex complete** before searching those documents.
<!-- #endregion configure-embeddings -->
