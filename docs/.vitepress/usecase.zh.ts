import { defineConfig, type DefaultTheme } from "vitepress";

export const useCaseSidebar: DefaultTheme.Sidebar = {
    "/zh/use-cases/": [
        {
          text: "Olares 必备",
          collapsed: false,
          items: [
            {
              text: "本地大模型",
              link: "/zh/use-cases/llm-base-apps",
            },
            {
              text: "Olares Router",
              link: "/zh/use-cases/olares-router",
            },
            {
              text: "Lares",
              link: "/zh/use-cases/lares",
              collapsed: true,
              items: [
                {
                  text: "开展联网研究",
                  link: "/zh/use-cases/lares-web-research",
                },
                {
                  text: "使用 Blender",
                  link: "/zh/use-cases/blender-lares",
                },
                {
                  text: "生成图片和视频",
                  link: "/zh/use-cases/lares-creative-studio",
                },
                {
                  text: "使用 YuE2 Studio",
                  link: "/zh/use-cases/yue2-studio-lares",
                },
              ],
            },
          ],
        },
        {
          text: "AI",
          collapsed: false,
          items: [
            {
              text: "AI Agent",
              collapsed: false,
              items: [
                {
                  text: "OpenClaw",
                  link: "/zh/use-cases/openclaw",
                  collapsed: true,
                  items: [
                    {
                      text: "连接 Discord",
                      link: "/zh/use-cases/openclaw-integration",
                    },
                    {
                      text: "处理文件",
                      link: "/zh/use-cases/openclaw-files",
                    },
                    {
                      text: "使用 OpenClaw 管理 Olares",
                      link: "/zh/use-cases/openclaw-olares-skills",
                    },
                    {
                      text: "启用网页搜索",
                      link: "/zh/use-cases/openclaw-web-access",
                    },
                    {
                      text: "管理技能和插件",
                      link: "/zh/use-cases/openclaw-skills",
                    },
                    {
                      text: "管理沙盒工具",
                      link: "/zh/use-cases/openclaw-sandbox-tools",
                    },
                    {
                      text: "从旧版迁移数据",
                      link: "/zh/use-cases/openclaw-migration",
                    },
                    {
                      text: "常见问题",
                      link: "/zh/use-cases/openclaw-common-issues",
                    },
                    {
                      text: "OpenClaw (Legacy)",
                      link: "/zh/use-cases/openclaw-legacy/openclaw",
                      collapsed: true,
                      items: [
                        {
                          text: "使用 OpenClaw 移动客户端连接",
                          link: "/zh/use-cases/openclaw-mobile",
                        },
                        {
                          text: "集成聊天应用",
                          items: [
                            {
                              text: "集成 Discord",
                              link: "/zh/use-cases/openclaw-legacy/openclaw-integration",
                            },
                            {
                              text: "集成 WhatsApp",
                              link: "/zh/use-cases/openclaw-channel-whatsapp",
                            },
                          ],
                        },
                        {
                          text: "启用网页搜索",
                          link: "/zh/use-cases/openclaw-legacy/openclaw-web-access",
                        },
                        {
                          text: "管理技能和插件",
                          link: "/zh/use-cases/openclaw-legacy/openclaw-skills",
                        },
                        {
                          text: "使用 OpenClaw 管理 Olares",
                          link: "/zh/use-cases/openclaw-legacy/openclaw-olares-skills",
                        },
                        {
                          text: "启用沙盒",
                          link: "/zh/use-cases/openclaw-enable-sandbox",
                        },
                        {
                          text: "升级 OpenClaw",
                          link: "/zh/use-cases/openclaw-upgrade",
                        },
                        {
                          text: "常见问题",
                          link: "/zh/use-cases/openclaw-legacy/openclaw-common-issues",
                        }
                      ]
                    },
                  ],
                },
                {
                  text: "Hermes Agent",
                  link: "/zh/use-cases/hermes",
                  collapsed: true,
                  items: [
                    {
                      text: "处理文件",
                      link: "/zh/use-cases/hermes-files",
                    },
                    {
                      text: "管理技能和插件",
                      link: "/zh/use-cases/hermes-skills",
                    },
                    {
                      text: "使用 Hermes Agent 管理 Olares",
                      link: "/zh/use-cases/hermes-olares-skills",
                    },
                    {
                      text: "通过 SSH 管理局域网主机",
                      link: "/zh/use-cases/hermes-ssh",
                    },
                    {
                      text: "从旧版迁移数据",
                      link: "/zh/use-cases/hermes-migration",
                    },
                    {
                      text: "常见问题",
                      link: "/zh/use-cases/hermes-common-issues",
                    },
                    {
                      text: "Hermes Agent (Legacy)",
                      link: "/zh/use-cases/hermes-legacy",
                    },
                  ],
                },
                {
                  text: "MemPalace",
                  link: "/zh/use-cases/mempalace",
                },
                {
                  text: "OpenCode",
                  link: "/zh/use-cases/opencode",
                  collapsed: true,
                  items: [
                    {
                      text: "使用 oh-my-openagent 编排多 Agent",
                      link: "/zh/use-cases/opencode-omo",
                    },
                    {
                      text: "包管理",
                      link: "/zh/use-cases/opencode-packages",
                    },
                    {
                      text: "技能与插件",
                      link: "/zh/use-cases/opencode-extensions",
                    },
                    {
                      text: "使用 Olares CLI 管理 Olares",
                      link: "/zh/use-cases/opencode-olares-cli",
                    },
                    {
                      text: "常见问题",
                      link: "/zh/use-cases/opencode-issues",
                    },
                  ]
                },
                {
                  text: "OpenMausBot",
                  link: "/zh/use-cases/openmausbot",
                },
                {
                  text: "Rerun",
                  link: "/zh/use-cases/rerun",
                },
                {
                  text: "Claude Code",
                  link: "/zh/use-cases/claude-code",
                },
                {
                  text: "Codex CLI",
                  link: "/zh/use-cases/codex-cli",
                },
                {
                  text: "Agent Zero",
                  link: "/zh/use-cases/agent-zero",
                },
                {
                  text: "Goose",
                  link: "/zh/use-cases/goose",
                },
                {
                  text: "Pool CLI",
                  link: "/zh/use-cases/pool-cli",
                },                
                {
                  text: "DeerFlow 2.0",
                  link: "/zh/use-cases/deerflow2",
                },
                // {
                //   text: "DeerFlow",
                //   link: "/zh/use-cases/deerflow",
                // },
                {
                  text: "TradingAgents",
                  link: "/zh/use-cases/tradingagents",
                },
                {
                  text: "NOFX",
                  link: "/zh/use-cases/nofx",
                },
              ],
            },
            {
              text: "智能体团队",
              collapsed: true,
              items: [
                {
                  text: "Multica",
                  link: "/zh/use-cases/multica",
                },
                {
                  text: "Paperclip",
                  link: "/zh/use-cases/paperclip",
                },
                {
                  text: "Suparagent",
                  link: "/zh/use-cases/suparagent",
                },
              ],
            },
            {
              text: "AI 工作台",
              collapsed: true,
              items: [
                {
                  text: "Hermes Workspace",
                  link: "/zh/use-cases/hermes-workspace",
                },
                {
                  text: "Open WebUI",
                  collapsed: true,
                  link: "/zh/use-cases/openwebui",
                  items: [
                    {
                      text: "设置多用户访问",
                      link: "/zh/use-cases/openwebui-multiuser",
                    },
                    {
                      text: "配置语音交互",
                      link: "/zh/use-cases/openwebui-audio",
                    },
                    {
                      text: "启用网页搜索",
                      link: "/zh/use-cases/openwebui-search",
                    },
                    {
                      text: "在聊天中查询文档",
                      link: "/zh/use-cases/openwebui-knowledge",
                    },
                    {
                      text: "常见问题",
                      link: "/zh/use-cases/openwebui-common-issues",
                    },
                  ]
                },
                {
                  text: "LibreChat",
                  link: "/zh/use-cases/librechat",
                },
                {
                  text: "LobeHub (LobeChat)",
                  link: "/zh/use-cases/lobechat",
                },
                {
                  text: "AnythingLLM",
                  link: "/zh/use-cases/anythingllm",
                },
                {
                  text: "Cognee",
                  link: "/zh/use-cases/cognee",
                },
                {
                  text: "Local Deep Research",
                  link: "/zh/use-cases/local-deep-research",
                },
                {
                  text: "Open Notebook",
                  link: "/zh/use-cases/open-notebook",
                },
                {
                  text: "BISHENG",
                  link: "/zh/use-cases/bisheng",
                },
                {
                  text: "MaxKB",
                  link: "/zh/use-cases/maxkb",
                },
                {
                  text: "RAGFlow",
                  link: "/zh/use-cases/ragflow",
                },
                {
                  text: "TrustGraph",
                  link: "/zh/use-cases/trustgraph",
                },
                {
                  text: "Vane (Perplexica)",
                  link: "/zh/use-cases/perplexica",
                },
                {
                  text: "ChatGPT Web Midjourney Proxy",
                  link: "/zh/use-cases/chatgpt-web-midjourney-proxy",
                },
                {
                  text: "SillyTavern",
                  link: "/zh/use-cases/sillytavern",
                },
                {
                  text: "AstrBot",
                  link: "/zh/use-cases/astrbot",
                },
                {
                  text: "LangBot",
                  link: "/zh/use-cases/langbot",
                },
                {
                  text: "FastGPT",
                  link: "/zh/use-cases/fastgpt",
                },
                {
                  text: "Dify",
                  link: "/zh/use-cases/dify",
                },
                {
                  text: "LLaMA Factory",
                  link: "/zh/use-cases/llama-factory",
                },
                {
                  text: "Unsloth",
                  link: "/zh/use-cases/unsloth",
                },
              ],
            },
            {
              text: "模型服务",
              collapsed: true,
              items: [
                {
                  text: "Bifrost",
                  link: "/zh/use-cases/bifrost",
                },
                {
                  text: "Colibri",
                  link: "/zh/use-cases/colibri",
                },
                {
                  text: "LiteLLM",
                  link: "/zh/use-cases/litellm",
                },
                {
                  text: "LocalAI",
                  link: "/zh/use-cases/localai",
                },
                {
                  text: "TensorZero",
                  link: "/zh/use-cases/tensorzero",
                },
                {
                  text: "LLMFit",
                  link: "/zh/use-cases/llmfit",
                },
                {
                  text: "Xinference",
                  link: "/zh/use-cases/xinference",
                },
                // {
                //   text: "Dify",
                //   link: "/zh/use-cases/dify",
                // },
              ],
            },
            {
              text: "具身智能",
              collapsed: true,
              items: [
                {
                  text: "Isaac Lab",
                  link: "/zh/use-cases/isaac-lab",
                },
              ],
            },
          ],
        },
        {
          text: "创意媒体",
          collapsed: false,
          items: [
            {
              text: "图像",
              collapsed: true,
              items: [
                {
                  text: "ComfyUI",
                  link: "/zh/use-cases/comfyui",
                  collapsed: true,
                  items: [
                    {
                      text: "管理 ComfyUI",
                      link: "/zh/use-cases/comfyui-launcher",
                    },
                    {
                      text: "在 Krita 中使用 ComfyUI",
                      link: "/zh/use-cases/comfyui-for-krita",
                    },
                    {
                      text: "常见问题",
                      link: "/zh/use-cases/comfyui-common-issues",
                    },
                  ]
                },
                {
                  text: "H3 Image",
                  link: "/zh/use-cases/h3-image",
                },
                {
                  text: "Rembg",
                  link: "/zh/use-cases/rembg",
                },
                {
                  text: "Qwen Image 2.1",
                  link: "/zh/use-cases/qwen-image-2.1",
                },
                // {
                //   text: "Stable Diffusion",
                //   link: "/zh/use-cases/stable-diffusion",
                // },
              ],
            },
            {
              text: "视频",
              collapsed: true,
              items: [
                {
                  text: "FaceFusion",
                  link: "/zh/use-cases/facefusion",
                },
                {
                  text: "Concat",
                  link: "/zh/use-cases/concat",
                },
                {
                  text: "FastH3",
                  link: "/zh/use-cases/fasth3",
                },
                {
                  text: "MiniMax H3",
                  link: "/zh/use-cases/minimax-h3",
                },
                {
                  text: "OpenTV",
                  link: "/zh/use-cases/opentv",
                },
                /*{
                  text: "Duix.Avatar",
                  link: "/zh/use-cases/duix-avatar",
                },*/
              ],
            },
            {
              text: "音乐",
              collapsed: true,
              items: [
                {
                  text: "ACE Music",
                  link: "/zh/use-cases/ace-music",
                },
                {
                  text: "YuE2 Studio",
                  link: "/zh/use-cases/yue2-studio",
                  collapsed: true,
                  items: [
                    {
                      text: "启用 MCP 令牌认证",
                      link: "/zh/use-cases/yue2-studio-mcp-auth",
                    },
                  ],
                },
              ],
            },
            {
              text: "音频",
              collapsed: true,
              items: [
                {
                  text: "Fish Speech",
                  link: "/zh/use-cases/fish-speech",
                },
                {
                  text: "Breeze TTS 2",
                  link: "/zh/use-cases/breeze-tts",
                },
                {
                  text: "IndexTTS2",
                  link: "/zh/use-cases/indextts2",
                },
                {
                  text: "Qwen3-TTS",
                  link: "/zh/use-cases/qwen3-tts",
                },
                {
                  text: "Speaches",
                  link: "/zh/use-cases/speaches",
                },
                {
                  text: "Whisper-WebUI",
                  link: "/zh/use-cases/whisper-webui",
                },
              ],
            },
            {
              text: "3D",
              collapsed: true,
              items: [
                {
                  text: "Blender",
                  link: "/zh/use-cases/blender",
                },
              ],
            },
            {
              text: "设计",
              collapsed: true,
              items: [
                {
                  text: "Open Design",
                  link: "/zh/use-cases/open-design",
                },
                {
                  text: "Presenton",
                  link: "/zh/use-cases/presenton",
                },
              ],
            },
          ],
        },
        {
          text: "虚拟机",
          collapsed: false,
          items: [
            {
              text: "macOS",
              link: "/zh/use-cases/macos",
            },
            {
              text: "QEMU Server",
              link: "/zh/use-cases/qemu",
            },
            {
              text: "Windows",
              link: "/zh/use-cases/windows",
              collapsed: true,
              items:[
                {
                  text: "启用 Intel 集成显卡直通",
                  link: "/zh/use-cases/windows-intel-gpu-passthrough",
                },
                {
                  text: "已知问题",
                  link: "/zh/use-cases/windows-issues",
                },
              ]
            },
            // {
            //   text: "Redroid",
            //   link: "/zh/use-cases/host-cloud-android",
            // },
          ]
        },
        {
          text: "娱乐",
          collapsed: false,
          items: [
            {
              text: "Immich",
              link: "/zh/use-cases/immich",
              collapsed: true,
              items: [
                {
                  text: "从 NAS 导入照片",
                  link: "/zh/use-cases/immich-import-from-nas",
                },
                {
                  text: "将上传媒体存储到 NAS",
                  link: "/zh/use-cases/immich-store-uploads-on-nas",
                },
              ]
            },
            {
              text: "Audiobookshelf",
              link: "/zh/use-cases/audiobookshelf",
            },
            {
              text: "Jellyfin",
              link: "/zh/use-cases/jellyfin",
            },
            {
              text: "Komga",
              link: "/zh/use-cases/komga",
            },
            {
              text: "Navidrome",
              link: "/zh/use-cases/navidrome",
            },
            {
              text: "PhotoPrism",
              link: "/zh/use-cases/photoprism",
            },
            {
              text: "Owncast",
              link: "/zh/use-cases/owncast",
            },
            {
              text: "Photoview",
              link: "/zh/use-cases/photoview",
            },
            {
              text: "Plex",
              link: "/zh/use-cases/plex",
            },
            {
              text: "TREK (NOMAD)",
              link: "/zh/use-cases/trek",
              collapsed: true,
              items: [
                {
                  text: "高级设置",
                  link: "/zh/use-cases/trek-advanced-settings",
                }
              ]
            },
            {
              text: "*Arrs",
              link: "/zh/use-cases/arrs",
              collapsed: true,
              items: [
                {
                  text: "*Arr 应用更新说明",
                  link: "/zh/use-cases/arrs-upgrade",
                },
                {
                  text: "下载客户端更新说明",
                  link: "/zh/use-cases/download-clients-upgrade",
                },
              ]
            },
          ]
        },
        {
          text: "游戏",
          collapsed: false,
          items: [
            {
              text: "Minecraft",
              link: "/zh/use-cases/minecraft",
            },
            {
              text: "Palworld",
              link: "/zh/use-cases/palworld",
            },
            {
              text: "Pterodactyl Panel",
              link: "/zh/use-cases/pterodactyl",
            },
            {
              text: "Steam",
              collapsed: true,
              items: [
                {
                  text: "在 Olares 本机游玩",
                  link: "/zh/use-cases/steam-direct-play",
                },
                {
                  text: "串流到其他设备",
                  link: "/zh/use-cases/steam-stream",
                },
                {
                  text: "常见问题",
                  link: "/zh/use-cases/steam-common-issues",
                }
              ]
            },
            {
              text: "Valheim",
              link: "/zh/use-cases/valheim",
            },
          ]
        },
        {
          text: "生产力",
          collapsed: false,
          items: [
            {
              text: "Plane",
              link: "/zh/use-cases/plane",
            },
            {
              text: "AFFiNE",
              link: "/zh/use-cases/affine",
            },
            {
              text: "Cloudreve",
              link: "/zh/use-cases/cloudreve",
            },
            {
              text: "Answer",
              link: "/zh/use-cases/answer",
            },
            {
              text: "Blinko",
              link: "/zh/use-cases/blinko",
            },
            {
              text: "Docmost",
              link: "/zh/use-cases/docmost",
            },
            {
              text: "Documenso",
              link: "/zh/use-cases/documenso",
            },
            {
              text: "Excalidraw",
              link: "/zh/use-cases/excalidraw",
            },
            {
              text: "Global Situation Dashboard",
              link: "/zh/use-cases/global-situation-dashboard",
            },
            {
              text: "Formbricks",
              link: "/zh/use-cases/formbricks",
            },
            {
              text: "Firefly III",
              link: "/zh/use-cases/firefly-iii",
            },
            {
              text: "FreshRSS",
              link: "/zh/use-cases/freshrss",
            },
            {
              text: "Halo",
              link: "/zh/use-cases/halo",
            },
            {
              text: "Miniflux",
              link: "/zh/use-cases/miniflux",
            },
            {
              text: "Ghost",
              link: "/zh/use-cases/ghost",
            },
            {
              text: "HomeBox",
              link: "/zh/use-cases/homebox",
            },
            {
              text: "Karakeep",
              link: "/zh/use-cases/karakeep",
            },
            {
              text: "Leantime",
              link: "/zh/use-cases/leantime",
            },
            {
              text: "Linkwarden",
              link: "/zh/use-cases/linkwarden",
            },
            {
              text: "Listmonk",
              link: "/zh/use-cases/listmonk",
            },
            {
              text: "Mastodon",
              link: "/zh/use-cases/mastodon",
            },
            {
              text: "Mattermost",
              link: "/zh/use-cases/mattermost",
            },
            {
              text: "Mautic",
              link: "/zh/use-cases/mautic",
            },
            {
              text: "n8n",
              link: "/zh/use-cases/n8n",
            },
            {
              text: "Nextcloud",
              link: "/zh/use-cases/nextcloud",
            },
            {
              text: "Mealie",
              link: "/zh/use-cases/mealie",
            },
            {
              text: "Memos",
              link: "/zh/use-cases/memos",
            },
            {
              text: "Medusa",
              link: "/zh/use-cases/medusa",
            },
            {
              text: "Odoo",
              link: "/zh/use-cases/odoo",
            },
            {
              text: "Teable",
              link: "/zh/use-cases/teable",
            },
            {
              text: "NocoBase",
              link: "/zh/use-cases/nocobase",
            },
            {
              text: "NocoDB",
              link: "/zh/use-cases/nocodb",
            },
            {
              text: "ntfy",
              link: "/zh/use-cases/ntfy",
            },
            {
              text: "Novel",
              link: "/zh/use-cases/novel",
            },
            {
              text: "Obsidian LiveSync",
              link: "/zh/use-cases/obsidian-livesync",
            },
            {
              text: "Penpot",
              link: "/zh/use-cases/penpot",
            },
            {
              text: "Rallly",
              link: "/zh/use-cases/rallly",
            },
            {
              text: "Radicale",
              link: "/zh/use-cases/radicale",
            },
            {
              text: "RNA Sequencing",
              link: "/zh/use-cases/rna-sequencing",
            },
            {
              text: "ShowDoc",
              link: "/zh/use-cases/showdoc",
            },
            {
              text: "SimpleMindMap",
              link: "/zh/use-cases/simple-mind-map",
            },
            {
              text: "Sim",
              link: "/zh/use-cases/sim",
            },
            {
              text: "Twenty",
              link: "/zh/use-cases/twenty",
            },
            {
              text: "solidtime",
              link: "/zh/use-cases/solidtime",
            },
            {
              text: "WeChat Markdown Editor",
              link: "/zh/use-cases/wechat-markdown-editor",
            },
            {
              text: "WordPress",
              link: "/zh/use-cases/wordpress",
            },
            {
              text: "OnlyOffice",
              link: "/zh/use-cases/onlyoffice",
              collapsed: true,
              items: [
                {
                  text: "迁移指南",
                  link: "/zh/use-cases/onlyoffice-migration",
                },
              ],
            },
            {
              text: "wger",
              link: "/zh/use-cases/wger",
            },
            // {
            //   text: "Stirling PDF",
            //   link: "/zh/use-cases/stirling-pdf",
            // },
          ],
        },
        {
          text: "开发者工具",
          collapsed: false,
          items: [
            {
              text: "Code Server",
              link: "/zh/use-cases/code-server",
            },
            {
              text: "Appsmith",
              link: "/zh/use-cases/appsmith",
            },
            {
              text: "Coder",
              link: "/zh/use-cases/coder",
            },
            {
              text: "Jupyter Notebook",
              link: "/zh/use-cases/jupyter-notebook",
            },
            {
              text: "Directus",
              link: "/zh/use-cases/directus",
            },
            {
              text: "Hasura",
              link: "/zh/use-cases/hasura",
            },
            {
              text: "Hoppscotch",
              link: "/zh/use-cases/hoppscotch",
            },
            {
              text: "Gitea",
              link: "/zh/use-cases/gitea",
            },
            {
              text: "GitLab",
              link: "/zh/use-cases/gitlab",
            },
            {
              text: "JupyterHub",
              link: "/zh/use-cases/jupyterhub",
            },
            {
              text: "Langfuse",
              link: "/zh/use-cases/langfuse",
            },
            {
              text: "Supabase",
              link: "/zh/use-cases/supabase",
            },
          ],
        },
        {
          text: "实用工具",
          collapsed: false,
          items: [
            {
              text: "AdGuard Home 和 Unbound",
              link: "/zh/use-cases/adguard-home-unbound",
            },
            {
              text: "MTranServer",
              link: "/zh/use-cases/mtranserver",
            },
            {
              text: "DeepSeek-OCR2 WebUI V3",
              link: "/zh/use-cases/deepseek-ocr",
            },
            {
              text: "PDFMathTranslate",
              link: "/zh/use-cases/pdfmathtranslate",
            },
            {
              text: "Chromium",
              link: "/zh/use-cases/chromium",
            },
            {
              text: "Context7",
              link: "/zh/use-cases/context7",
            },
            {
              text: "Hindsight",
              link: "/zh/use-cases/hindsight",
            },
            {
              text: "Falco",
              link: "/zh/use-cases/falco",
            },
            {
              text: "Crawl4AI",
              link: "/zh/use-cases/crawl4ai",
            },
            {
              text: "Firefox",
              link: "/zh/use-cases/firefox",
            },
            {
              text: "Firecrawl",
              link: "/zh/use-cases/firecrawl",
            },
            {
              text: "FlareSolverr",
              link: "/zh/use-cases/flaresolverr",
            },
            {
              text: "Metube",
              link: "/zh/use-cases/metube",
            },
            {
              text: "JDownloader 2",
              link: "/zh/use-cases/jdownloader-2",
            },
            {
              text: "Netdata",
              link: "/zh/use-cases/netdata",
            },
            {
              text: "LibreSpeed",
              link: "/zh/use-cases/librespeed",
            },
            {
              text: "Uptime Kuma",
              link: "/zh/use-cases/uptime-kuma",
            },
            {
              text: "Qinglong",
              link: "/zh/use-cases/qinglong",
            },
            {
              text: "RustDesk Server",
              link: "/zh/use-cases/rustdesk",
            },
            {
              text: "SearXNG",
              link: "/zh/use-cases/searxng",
              collapsed: true,
              items: [
                {
                  text: "迁移指南",
                  link: "/zh/use-cases/searxng-migration",
                },
              ],
            },
            {
              text: "Frigate NVR",
              link: "/zh/use-cases/frigate",
            },
            {
              text: "Home Assistant",
              link: "/zh/use-cases/home-assistant",
            },
          ],
        },
      ],
    };
