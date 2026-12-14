// Single source of truth for the use-cases gallery on /use-cases/.
// Each entry maps an application to its category and a short description.
// The gallery (UseCaseGallery.vue) is locale-aware: on the Chinese site it
// uses titleZh/descriptionZh when present and falls back to the English fields.

export interface UseCase {
  title: string;
  titleZh?: string;
  link: string;
  category: string;
  description: string;
  descriptionZh?: string;
  // Omit to show an entry in both languages.
  locales?: ("en" | "zh")[];
}

// Display order of the category filter pills (canonical English keys).
export const useCaseCategories: string[] = [
  "AI agent",
  "AI workbench",
  "Model services",
  "Embodied AI",
  "Creative media",
  "Virtual machine",
  "Entertainment",
  "Games",
  "Productivity",
  "Developer tools",
  "Utilities",
];

// Localized category labels, keyed by the canonical English category above.
export const categoryLabelsZh: Record<string, string> = {
  "AI agent": "AI Agent",
  "AI workbench": "AI 工作台",
  "Creative media": "创意媒体",
  "Model services": "模型服务",
  "Embodied AI": "具身智能",
  "Virtual machine": "虚拟机",
  Entertainment: "娱乐",
  Games: "游戏",
  Productivity: "生产力",
  "Developer tools": "开发者工具",
  Utilities: "实用工具",
};

export const useCases: UseCase[] = [
  { title: "Hermes Workspace", link: "/use-cases/hermes-workspace", category: "AI workbench", description: "Chat, save files, and take actions", descriptionZh: "对话、存文件、执行操作" },
  { title: "OpenClaw", link: "/use-cases/openclaw", category: "AI agent", description: "Personal AI assistant that integrates with Discord and runs tasks", descriptionZh: "可集成 Discord 并执行任务的个人 AI 助手" },
  { title: "Hermes Agent", link: "/use-cases/hermes", category: "AI agent", description: "Self-directed agent with Olares skills and a Gateway API", descriptionZh: "具备 Olares 技能和 Gateway API 的自主智能体" },
  { title: "MemPalace", link: "/use-cases/mempalace", category: "AI agent", description: "Keep original project notes and share local memory between AI agents", descriptionZh: "保留项目原文，通过 MCP 在不同 AI Agent 之间共享本地记忆" },
  { title: "OpenCode", link: "/use-cases/opencode", category: "AI agent", description: "AI coding agent driven by natural language", descriptionZh: "通过自然语言驱动的 AI 编程智能体" },
  { title: "Claude Code", link: "/use-cases/claude-code", category: "AI agent", description: "Write, test, and manage code through natural language", descriptionZh: "通过自然语言编写、测试和管理代码" },
  { title: "Codex CLI", link: "/use-cases/codex-cli", category: "AI agent", description: "Read, edit, and test code from an Olares terminal", descriptionZh: "在 Olares 终端中读取、编辑和测试代码" },
  { title: "Goose", link: "/use-cases/goose", category: "AI agent", description: "Run conversations and file tasks on Olares with AI Router", descriptionZh: "通过 AI Router 在 Olares 上进行对话和文件处理" },
  { title: "Pool CLI", link: "/use-cases/pool-cli", category: "AI agent", description: "Read code, run commands, and edit files via natural language", descriptionZh: "用自然语言读取代码、运行命令并编辑文件" },
  { title: "Paperclip", link: "/use-cases/paperclip", category: "AI agent", description: "Coordinate multiple AI agents on the same tasks", descriptionZh: "协调多个 AI 智能体协作处理同一任务" },
  { title: "DeerFlow 2.0", link: "/use-cases/deerflow2", category: "AI agent", description: "AI-powered deep research with a local model", descriptionZh: "基于本地模型的 AI 深度研究" },
  { title: "Suparagent", link: "/use-cases/suparagent", category: "AI agent", description: "Delegate meeting notes to AI agents and review action items", descriptionZh: "让 AI 智能体分工整理会议记录，核对待办事项" },
  { title: "TradingAgents", link: "/use-cases/tradingagents", category: "AI agent", description: "Multi-agent financial market analysis", descriptionZh: "多智能体金融市场分析" },
  { title: "NOFX", link: "/use-cases/nofx", category: "AI agent", description: "Autonomous AI trading agent", descriptionZh: "自主 AI 交易智能体" },
  { title: "Open WebUI", link: "/use-cases/openwebui", category: "AI workbench", description: "Full-featured web chat for local LLMs", descriptionZh: "面向本地 LLM 的全功能 Web 聊天界面" },
  { title: "LobeHub (LobeChat)", link: "/use-cases/lobechat", category: "AI workbench", description: "Build local custom AI assistants", descriptionZh: "构建本地自定义 AI 助手" },
  { title: "AnythingLLM", link: "/use-cases/anythingllm", category: "AI workbench", description: "Local knowledge base with RAG over your documents", descriptionZh: "基于文档 RAG 的本地知识库" },
  { title: "Cognee", link: "/use-cases/cognee", category: "AI workbench", description: "Build and explore connected knowledge from documents", descriptionZh: "从文档构建并浏览相互关联的知识" },
  { title: "Local Deep Research", link: "/use-cases/local-deep-research", category: "AI workbench", description: "Research questions with cited sources through AI Router", descriptionZh: "通过 AI Router 生成带来源引用的研究报告" },
  { title: "Open Notebook", link: "/use-cases/open-notebook", category: "AI workbench", description: "Research notebook with AI insights and podcasts", descriptionZh: "支持 AI 洞察和播客的研究笔记本" },
  { title: "TrustGraph", link: "/use-cases/trustgraph", category: "AI workbench", description: "Ask questions about documents and explore their connections", descriptionZh: "围绕文档提问，探索内容之间的联系" },
  { title: "Vane (Perplexica)", link: "/use-cases/perplexica", category: "AI workbench", description: "Private, AI-powered search and Q&A", descriptionZh: "注重隐私的 AI 搜索与问答" },
  { title: "Dify", link: "/use-cases/dify", category: "AI workbench", description: "Build AI apps and agents with a shared workspace", descriptionZh: "在共享工作空间中构建 AI 应用与智能体" },
  { title: "Unsloth", link: "/use-cases/unsloth", category: "AI workbench", description: "Run, fine-tune, and export open models locally", descriptionZh: "在本地运行、微调和导出开源模型" },
  { title: "Blender", link: "/use-cases/blender", category: "Creative media", description: "Run Blender and save projects on Olares", descriptionZh: "在 Olares 上运行 Blender 并保存项目" },
  { title: "ComfyUI", link: "/use-cases/comfyui", category: "Creative media", description: "Node-based AI image generation", descriptionZh: "节点式 AI 图像生成" },
  { title: "Concat", link: "/use-cases/concat", category: "Creative media", description: "Edit videos in your browser or through MCP", descriptionZh: "在浏览器中剪辑视频，或通过 MCP 对话式编辑" },
  { title: "FastH3", link: "/use-cases/fasth3", category: "Creative media", description: "Generate videos with sound from text, frames, and references", descriptionZh: "根据文本、首尾帧和参考素材生成带声音的视频" },
  { title: "FlowStudio", link: "/use-cases/flowstudio", category: "Creative media", description: "Generate images and videos with reusable AI workflows", descriptionZh: "使用可复用的 AI 工作流生成图像和视频" },
  { title: "MiniMax H3", link: "/use-cases/minimax-h3", category: "Creative media", description: "Create videos with sound from text, frames, and references", descriptionZh: "通过文字、首尾帧和参考素材生成有声视频" },
  { title: "Music Studio", link: "/use-cases/music-studio", category: "Creative media", description: "Create songs from lyrics and musical ideas", descriptionZh: "将歌词和音乐灵感变成歌曲" },
  { title: "Open Design", link: "/use-cases/open-design", category: "Creative media", description: "Turn prompts into prototypes, pages, and slide decks", descriptionZh: "将提示词转化为原型、页面和幻灯片" },
  { title: "H3 Image", link: "/use-cases/h3-image", category: "Creative media", description: "Generate and edit product images with H3 Image", descriptionZh: "使用 H3 Image 生成和编辑产品图" },
  { title: "Qwen Image 2.1", link: "/use-cases/qwen-image-2.1", category: "Creative media", description: "Generate and edit images locally with text and references", descriptionZh: "通过文字和参考图，在本地生成与编辑图片" },
  { title: "Whisper-WebUI", link: "/use-cases/whisper-webui", category: "Creative media", description: "Speech-to-text, subtitles, and translation", descriptionZh: "语音转文字、字幕生成与翻译" },
  { title: "Presenton", link: "/use-cases/presenton", category: "Creative media", description: "Generate, edit and export presentations with AI Router", descriptionZh: "使用 AI Router 生成、编辑并导出演示文稿" },
  { title: "Speaches", link: "/use-cases/speaches", category: "Creative media", description: "Speech-to-text, text-to-speech, and voice chat", descriptionZh: "语音转文字、文字转语音与语音对话" },
  { title: "IndexTTS2", link: "/use-cases/indextts2", category: "Creative media", description: "Text-to-speech with zero-shot voice cloning", descriptionZh: "支持零样本声音克隆的文字转语音" },
  { title: "YuE2 Studio", link: "/use-cases/yue2-studio", category: "Creative media", description: "Generate, edit, and restyle songs locally", descriptionZh: "在本地生成、编辑歌曲并改变曲风" },
  { title: "Bifrost", link: "/use-cases/bifrost", category: "Model services", description: "AI gateway that aggregates models behind one endpoint", descriptionZh: "将多个模型聚合到单一端点的 AI 网关" },
  { title: "Colibri", link: "/use-cases/colibri", category: "Model services", description: "Run a larger MoE model locally in Colibri", descriptionZh: "在 Colibri 中本地运行较大的 MoE 模型" },
  { title: "LiteLLM", link: "/use-cases/litellm", category: "Model services", description: "Unify model providers behind one OpenAI-compatible API", descriptionZh: "用统一的 OpenAI 兼容 API 整合多家模型提供商" },
  { title: "TensorZero", link: "/use-cases/tensorzero", category: "Model services", description: "AI model gateway and observability platform", descriptionZh: "AI 模型网关与可观测性平台" },
  { title: "LLMFit", link: "/use-cases/llmfit", category: "Model services", description: "Benchmark your hardware to find the best models", descriptionZh: "对硬件进行基准测试以找到最合适的模型" },
  { title: "Engine Base apps", titleZh: "引擎基座应用", link: "/use-cases/llm-base-apps", category: "Model services", description: "Deploy local models with your choice of inference engine", descriptionZh: "选择推理引擎，部署并连接本地大模型" },
  { title: "Xinference", link: "/use-cases/xinference", category: "Model services", description: "Deploy and serve models on Olares", descriptionZh: "在 Olares 上部署和提供模型服务" },
  { title: "Isaac Lab", link: "/use-cases/isaac-lab", category: "Embodied AI", description: "GPU-accelerated robot simulation training", descriptionZh: "GPU 加速的机器人仿真训练" },
  { title: "macOS", link: "/use-cases/macos", category: "Virtual machine", description: "Run a macOS VM with browser-based VNC", descriptionZh: "通过浏览器 VNC 运行 macOS 虚拟机" },
  { title: "QEMU Server", link: "/use-cases/qemu", category: "Virtual machine", description: "Run independent Linux servers with SSH and VPN access", descriptionZh: "运行独立 Linux 服务器，通过 SSH 与 VPN 连接" },
  { title: "Windows", link: "/use-cases/windows", category: "Virtual machine", description: "Run a Windows VM with VNC or Remote Desktop", descriptionZh: "通过 VNC 或远程桌面运行 Windows 虚拟机" },
  { title: "Immich", link: "/use-cases/immich", category: "Entertainment", description: "Back up and organize photos with AI search", descriptionZh: "备份整理照片，支持 AI 搜索" },
  { title: "Immich NAS storage", titleZh: "Immich NAS 存储", link: "/use-cases/immich-store-uploads-on-nas", category: "Entertainment", description: "Store Immich uploads directly on your NAS", descriptionZh: "将通过 Immich 上传的照片和视频直接存储到 NAS" },
  { title: "Jellyfin", link: "/use-cases/jellyfin", category: "Entertainment", description: "Private media streaming server", descriptionZh: "私人流媒体服务器" },
  { title: "Steam", link: "/use-cases/steam-direct-play", category: "Games", description: "Play Steam games locally or stream them", descriptionZh: "本地游玩 Steam 游戏或串流到其他设备" },
  { title: "Komga", link: "/use-cases/komga", category: "Entertainment", description: "Self-hosted comic and manga library", descriptionZh: "自托管的漫画书库" },
  { title: "Minecraft", link: "/use-cases/minecraft", category: "Games", description: "Host Vanilla or modded Minecraft Java servers for friends", descriptionZh: "搭建原版或模组 Minecraft Java 服务器，与好友联机" },
  { title: "Valheim", link: "/use-cases/valheim", category: "Games", description: "Host a persistent Valheim world for friends", descriptionZh: "搭建英灵神殿专用服务器，与好友共建世界" },
  { title: "Navidrome", link: "/use-cases/navidrome", category: "Entertainment", description: "Private music streaming server", descriptionZh: "私人音乐流媒体服务器" },
  { title: "Plex", link: "/use-cases/plex", category: "Entertainment", description: "Organize and stream your personal videos and music", descriptionZh: "整理并串流播放个人视频和音乐" },
  { title: "Palworld", link: "/use-cases/palworld", category: "Games", description: "Play Palworld with friends on Olares", descriptionZh: "与好友在 Olares 上联机游玩 Palworld" },
  { title: "Pterodactyl Panel", link: "/use-cases/pterodactyl", category: "Games", description: "Manage game servers, permissions, schedules, and world backups", descriptionZh: "集中管理游戏服务器、权限、计划任务和世界备份" },
  { title: "TREK (NOMAD)", link: "/use-cases/trek", category: "Entertainment", description: "Plan trips collaboratively", descriptionZh: "协作规划行程" },
  { title: "*Arrs", link: "/use-cases/arrs", category: "Entertainment", description: "Automated media management with Sonarr, Radarr, and more", descriptionZh: "使用 Sonarr、Radarr 等实现媒体自动化管理" },
  { title: "wger", link: "/use-cases/wger", category: "Productivity", description: "Plan workouts and keep weight and nutrition journals", descriptionZh: "制定训练计划，记录体重与营养摄入" },
  { title: "Excalidraw", link: "/use-cases/excalidraw", category: "Productivity", description: "Hand-drawn style diagrams and whiteboarding", descriptionZh: "手绘风格的图表与白板" },
  { title: "Karakeep", link: "/use-cases/karakeep", category: "Productivity", description: "Save and organize bookmarks, notes, and PDFs", descriptionZh: "保存并整理书签、笔记与 PDF" },
  { title: "Linkwarden", link: "/use-cases/linkwarden", category: "Productivity", description: "Collect, organize and preserve useful web pages", descriptionZh: "收集、整理和保存实用网页" },
  { title: "n8n", link: "/use-cases/n8n", category: "Productivity", description: "Build self-hosted visual workflow automations", descriptionZh: "构建自托管的可视化自动化工作流" },
  { title: "NocoDB", link: "/use-cases/nocodb", category: "Productivity", description: "Manage data in a self-hosted smart spreadsheet", descriptionZh: "使用自托管智能表格管理数据" },
  { title: "Obsidian LiveSync", link: "/use-cases/obsidian-livesync", category: "Productivity", description: "Sync Markdown notes across devices", descriptionZh: "跨设备同步 Markdown 笔记" },
  { title: "Penpot", link: "/use-cases/penpot", category: "Productivity", description: "Self-hosted design workspace, with Cursor via MCP", descriptionZh: "自托管设计工作空间，可通过 MCP 接入 Cursor" },
  { title: "Plane", link: "/use-cases/plane", category: "Productivity", description: "Self-hosted project management", descriptionZh: "自托管的项目管理" },
  { title: "RNA Sequencing", link: "/use-cases/rna-sequencing", category: "Productivity", description: "GPU-accelerated single-cell RNA analysis", descriptionZh: "GPU 加速的单细胞 RNA 测序分析" },
  { title: "Sim", link: "/use-cases/sim", category: "Productivity", description: "Build workflows and call them from Lares", descriptionZh: "搭建工作流并通过 Lares 调用" },
  { title: "OnlyOffice", link: "/use-cases/onlyoffice", category: "Productivity", description: "Edit documents in your browser", descriptionZh: "在浏览器中编辑文档" },
  { title: "JupyterHub", link: "/use-cases/jupyterhub", category: "Developer tools", description: "Multi-user Jupyter notebook environment", descriptionZh: "多用户 Jupyter Notebook 环境" },
  { title: "Supabase", link: "/use-cases/supabase", category: "Developer tools", description: "Prepare a private app backend with Lares and MCP", descriptionZh: "通过 Lares 和 MCP 配置应用的私有后端" },
  { title: "PDFMathTranslate", link: "/use-cases/pdfmathtranslate", category: "Utilities", description: "Translate scientific PDFs while preserving layout", descriptionZh: "翻译科学 PDF 并保留排版" },
  { title: "Context7", link: "/use-cases/context7", category: "Utilities", description: "Give AI coding assistants up-to-date docs via MCP", descriptionZh: "通过 MCP 为 AI 编程助手提供最新文档" },
  { title: "Hindsight", link: "/use-cases/hindsight", category: "Utilities", description: "Store and recall agent memories across conversations", descriptionZh: "让智能体跨对话保存和检索记忆" },
  { title: "Falco", link: "/use-cases/falco", category: "Utilities", description: "Runtime security monitoring for hosts and containers", descriptionZh: "面向主机和容器的运行时安全监控" },
  { title: "Firecrawl", link: "/use-cases/firecrawl", category: "Utilities", description: "Web page loader and scraper for apps", descriptionZh: "面向应用的网页加载与抓取工具" },
  { title: "FlareSolverr", link: "/use-cases/flaresolverr", category: "Utilities", description: "Set up FlareSolverr with Prowlarr to bypass Cloudflare", descriptionZh: "设置 FlareSolverr 与 Prowlarr，绕过 Cloudflare" },
  { title: "RustDesk Server", link: "/use-cases/rustdesk", category: "Utilities", description: "Access your home computer through your own RustDesk server", descriptionZh: "通过自托管 RustDesk 服务远程操作家里的电脑" },
  { title: "SearXNG", link: "/use-cases/searxng", category: "Utilities", description: "Search the web and connect AI applications", descriptionZh: "搜索网页，为 AI 应用提供搜索服务" },
  { title: "Home Assistant", link: "/use-cases/home-assistant", category: "Utilities", description: "Build your smart home hub with local device discovery and automation", descriptionZh: "搭建智能家居中枢，支持本地设备发现与自动化" },
];

