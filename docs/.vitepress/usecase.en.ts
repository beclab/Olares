import { defineConfig, type DefaultTheme } from "vitepress";

export const useCaseSidebar: DefaultTheme.Sidebar = {
    "/use-cases/": [
        {
          text: "Olares essentials",
          collapsed: false,
          items: [
            {
              text: "Local LLMs",
              link: "/use-cases/llm-base-apps",
            },
            {
              text: "Olares Router",
              link: "/use-cases/olares-router",
            },
            {
              text: "Lares",
              link: "/use-cases/lares",
              collapsed: true,
              items: [
                {
                  text: "Research the web",
                  link: "/use-cases/lares-web-research",
                },
                {
                  text: "Use Blender",
                  link: "/use-cases/blender-lares",
                },
                {
                  text: "Create images and videos",
                  link: "/use-cases/lares-creative-studio",
                },
                {
                  text: "Use YuE2 Studio",
                  link: "/use-cases/yue2-studio-lares",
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
              text: "AI agent",
              collapsed: false,
              items: [
                {
                  text: "OpenClaw",
                  link: "/use-cases/openclaw",
                  collapsed: true,
                  items: [
                    {
                      text: "Connect to Discord",
                      link: "/use-cases/openclaw-integration",
                    },
                    {
                      text: "Work with files",
                      link: "/use-cases/openclaw-files",
                    },
                    {
                      text: "Manage Olares with OpenClaw",
                      link: "/use-cases/openclaw-olares-skills",
                    },
                    {
                      text: "Enable web search",
                      link: "/use-cases/openclaw-web-access",
                    },
                    {
                      text: "Manage skills and plugins",
                      link: "/use-cases/openclaw-skills",
                    },
                    {
                      text: "Manage sandbox tools",
                      link: "/use-cases/openclaw-sandbox-tools",
                    },
                    {
                      text: "Migrate data from the legacy app",
                      link: "/use-cases/openclaw-migration",
                    },
                    {
                      text: "Common issues",
                      link: "/use-cases/openclaw-common-issues",
                    },
                    {
                      text: "OpenClaw (Legacy)",
                      link: "/use-cases/openclaw-legacy/openclaw",
                      collapsed: true,
                      items: [
                        {
                          text: "Connect using OpenClaw mobile clients",
                          link: "/use-cases/openclaw-mobile",
                        },
                        {
                          text: "Integrate with channels",
                          items: [
                            {
                              text: "Integrate with Discord",
                              link: "/use-cases/openclaw-legacy/openclaw-integration",
                            },
                            {
                              text: "Integrate with WhatsApp",
                              link: "/use-cases/openclaw-channel-whatsapp",
                            },
                          ],
                        },
                        {
                          text: "Enable web search",
                          link: "/use-cases/openclaw-legacy/openclaw-web-access",
                        },
                        {
                          text: "Manage skills and plugins",
                          link: "/use-cases/openclaw-legacy/openclaw-skills",
                        },
                        {
                          text: "Manage Olares with OpenClaw",
                          link: "/use-cases/openclaw-legacy/openclaw-olares-skills",
                        },
                        {
                          text: "Enable sandbox",
                          link: "/use-cases/openclaw-enable-sandbox",
                        },
                        {
                          text: "Upgrade OpenClaw",
                          link: "/use-cases/openclaw-upgrade",
                        },
                        {
                          text: "Common issues",
                          link: "/use-cases/openclaw-legacy/openclaw-common-issues",
                        },
                      ]
                    },
                  ],
                },
                {
                  text: "Hermes Agent",
                  link: "/use-cases/hermes",
                  collapsed: true,
                  items: [
                    {
                      text: "Work with files",
                      link: "/use-cases/hermes-files",
                    },
                    {
                      text: "Manage skills and plugins",
                      link: "/use-cases/hermes-skills",
                    },
                    {
                      text: "Manage Olares with Hermes Agent",
                      link: "/use-cases/hermes-olares-skills",
                    },
                    {
                      text: "Manage LAN computers over SSH",
                      link: "/use-cases/hermes-ssh",
                    },
                    {
                      text: "Migrate data from the legacy app",
                      link: "/use-cases/hermes-migration",
                    },
                    {
                      text: "Common issues",
                      link: "/use-cases/hermes-common-issues",
                    },
                    {
                      text: "Hermes Agent (Legacy)",
                      link: "/use-cases/hermes-legacy",
                    },
                  ],
                },
                {
                  text: "MemPalace",
                  link: "/use-cases/mempalace",
                },
                {
                  text: "OpenCode",
                  link: "/use-cases/opencode",
                  collapsed: true,
                  items: [
                    {
                      text: "Orchestrate with oh-my-openagent",
                      link: "/use-cases/opencode-omo",
                    },
                    {
                      text: "Manage packages",
                      link: "/use-cases/opencode-packages",
                    },
                    {
                      text: "Skills and plugins",
                      link: "/use-cases/opencode-extensions",
                    },
                    {
                      text: "Manage Olares with Olares CLI",
                      link: "/use-cases/opencode-olares-cli",
                    },
                    {
                      text: "Common issues",
                      link: "/use-cases/opencode-issues",
                    },
                  ]
                },
                {
                  text: "OpenMausBot",
                  link: "/use-cases/openmausbot",
                },
                {
                  text: "Rerun",
                  link: "/use-cases/rerun",
                },
                {
                  text: "Claude Code",
                  link: "/use-cases/claude-code",
                },
                {
                  text: "Codex CLI",
                  link: "/use-cases/codex-cli",
                },
                {
                  text: "Agent Zero",
                  link: "/use-cases/agent-zero",
                },
                {
                  text: "Goose",
                  link: "/use-cases/goose",
                },
                {
                  text: "Pool CLI",
                  link: "/use-cases/pool-cli",
                },                
                {
                  text: "DeerFlow 2.0",
                  link: "/use-cases/deerflow2",
                },
                // {
                //   text: "DeerFlow",
                //   link: "/use-cases/deerflow",
                // },
                {
                  text: "TradingAgents",
                  link: "/use-cases/tradingagents",
                },
                {
                  text: "NOFX",
                  link: "/use-cases/nofx",
                },
              ],
            },
            {
              text: "Agent teams",
              collapsed: true,
              items: [
                {
                  text: "Multica",
                  link: "/use-cases/multica",
                },
                {
                  text: "Paperclip",
                  link: "/use-cases/paperclip",
                },
                {
                  text: "Suparagent",
                  link: "/use-cases/suparagent",
                },
              ],
            },
            {
              text: "AI workbench",
              collapsed: true,
              items: [
                {
                  text: "Hermes Workspace",
                  link: "/use-cases/hermes-workspace",
                },
                {
                  text: "Open WebUI",
                  link: "/use-cases/openwebui",
                  collapsed: true,
                  items: [
                    {
                      text: "Set up multi-user access",
                      link: "/use-cases/openwebui-multiuser",
                    },
                    {
                      text: "Configure voice interactions",
                      link: "/use-cases/openwebui-audio",
                    },
                    {
                      text: "Enable web search",
                      link: "/use-cases/openwebui-search",
                    },
                    {
                      text: "Query documents in chat",
                      link: "/use-cases/openwebui-knowledge",
                    },
                    {
                      text: "Common issues",
                      link: "/use-cases/openwebui-common-issues",
                    },
                  ]
                },
                {
                  text: "LibreChat",
                  link: "/use-cases/librechat",
                },
                {
                  text: "LobeHub (LobeChat)",
                  link: "/use-cases/lobechat",
                },
                {
                  text: "AnythingLLM",
                  link: "/use-cases/anythingllm",
                },
                {
                  text: "Cognee",
                  link: "/use-cases/cognee",
                },
                {
                  text: "Local Deep Research",
                  link: "/use-cases/local-deep-research",
                },
                {
                  text: "Open Notebook",
                  link: "/use-cases/open-notebook",
                },
                {
                  text: "BISHENG",
                  link: "/use-cases/bisheng",
                },
                {
                  text: "MaxKB",
                  link: "/use-cases/maxkb",
                },
                {
                  text: "RAGFlow",
                  link: "/use-cases/ragflow",
                },
                {
                  text: "TrustGraph",
                  link: "/use-cases/trustgraph",
                },
                {
                  text: "Vane (Perplexica)",
                  link: "/use-cases/perplexica",
                },
                {
                  text: "ChatGPT Web Midjourney Proxy",
                  link: "/use-cases/chatgpt-web-midjourney-proxy",
                },
                {
                  text: "SillyTavern",
                  link: "/use-cases/sillytavern",
                },
                {
                  text: "AstrBot",
                  link: "/use-cases/astrbot",
                },
                {
                  text: "LangBot",
                  link: "/use-cases/langbot",
                },
                {
                  text: "FastGPT",
                  link: "/use-cases/fastgpt",
                },
                {
                  text: "Dify",
                  link: "/use-cases/dify",
                },
                {
                  text: "LLaMA Factory",
                  link: "/use-cases/llama-factory",
                },
                {
                  text: "Unsloth",
                  link: "/use-cases/unsloth",
                },
              ],
            },
            {
              text: "Model services",
              collapsed: true,
              items: [
                {
                  text: "Bifrost",
                  link: "/use-cases/bifrost",
                },
                {
                  text: "Colibri",
                  link: "/use-cases/colibri",
                },
                {
                  text: "LiteLLM",
                  link: "/use-cases/litellm",
                },
                {
                  text: "LocalAI",
                  link: "/use-cases/localai",
                },
                {
                  text: "TensorZero",
                  link: "/use-cases/tensorzero",
                },
                {
                  text: "LLMFit",
                  link: "/use-cases/llmfit",
                },
                {
                  text: "Xinference",
                  link: "/use-cases/xinference",
                },
                // {
                //   text: "Dify",
                //   link: "/use-cases/dify",
                // },
              ],
            },
            {
              text: "Embodied AI",
              collapsed: true,
              items: [
                {
                  text: "Isaac Lab",
                  link: "/use-cases/isaac-lab",
                },
              ],
            },
          ],
        },
        {
          text: "Creative media",
          collapsed: false,
          items: [
            {
              text: "ComfyUI",
              link: "/use-cases/comfyui",
              collapsed: true,
              items: [
                {
                  text: "Manage ComfyUI",
                  link: "/use-cases/comfyui-launcher",
                },
                {
                  text: "Use ComfyUI in Krita",
                  link: "/use-cases/comfyui-for-krita",
                },
                {
                  text: "Common issues",
                  link: "/use-cases/comfyui-common-issues",
                },
              ]
            },
            {
              text: "Image",
              collapsed: true,
              items: [
                {
                  text: "H3 Image",
                  link: "/use-cases/h3-image",
                },
                {
                  text: "Rembg",
                  link: "/use-cases/rembg",
                },
                {
                  text: "Qwen Image 2.1",
                  link: "/use-cases/qwen-image-2.1",
                },
                // {
                //   text: "Stable Diffusion",
                //   link: "/use-cases/stable-diffusion",
                // },
              ],
            },
            {
              text: "Video",
              collapsed: true,
              items: [
                {
                  text: "FaceFusion",
                  link: "/use-cases/facefusion",
                },
                {
                  text: "Concat",
                  link: "/use-cases/concat",
                },
                {
                  text: "FastH3",
                  link: "/use-cases/fasth3",
                },
                {
                  text: "MiniMax H3",
                  link: "/use-cases/minimax-h3",
                },
                {
                  text: "OpenTV",
                  link: "/use-cases/opentv",
                },
                /*{
                  text: "Duix.Avatar",
                  link: "/use-cases/duix-avatar",
                },*/
              ],
            },
            {
              text: "Music",
              collapsed: true,
              items: [
                {
                  text: "ACE Music",
                  link: "/use-cases/ace-music",
                },
                {
                  text: "YuE2 Studio",
                  link: "/use-cases/yue2-studio",
                  collapsed: true,
                  items: [
                    {
                      text: "Protect the MCP connection",
                      link: "/use-cases/yue2-studio-mcp-auth",
                    },
                  ],
                },
              ],
            },
            {
              text: "Audio",
              collapsed: true,
              items: [
                {
                  text: "Fish Speech",
                  link: "/use-cases/fish-speech",
                },
                {
                  text: "Breeze TTS 2",
                  link: "/use-cases/breeze-tts",
                },
                {
                  text: "IndexTTS2",
                  link: "/use-cases/indextts2",
                },
                {
                  text: "Qwen3-TTS",
                  link: "/use-cases/qwen3-tts",
                },
                {
                  text: "Speaches",
                  link: "/use-cases/speaches",
                },
                {
                  text: "Whisper-WebUI",
                  link: "/use-cases/whisper-webui",
                },
              ],
            },
            {
              text: "3D",
              collapsed: true,
              items: [
                {
                  text: "Blender",
                  link: "/use-cases/blender",
                },
              ],
            },
            {
              text: "Design",
              collapsed: true,
              items: [
                {
                  text: "Open Design",
                  link: "/use-cases/open-design",
                },
                {
                  text: "Presenton",
                  link: "/use-cases/presenton",
                },
              ],
            },
          ],
        },
        {
          text: "Virtual machine",
          collapsed: false,
          items: [
            {
              text: "macOS",
              link: "/use-cases/macos",
            },
            {
              text: "QEMU Server",
              link: "/use-cases/qemu",
            },
            {
              text: "Windows",
              link: "/use-cases/windows",
              collapsed: true,
              items: [
                {
                  text: "Enable Intel integrated GPU passthrough",
                  link: "/use-cases/windows-intel-gpu-passthrough",
                },
                {
                  text: "Known issues",
                  link: "/use-cases/windows-issues",
                }
              ]
            },
            // {
            //   text: "Redroid",
            //   link: "/use-cases/host-cloud-android",
            // },
          ]
        },
        {
          text: "Entertainment",
          collapsed: false,
          items: [
            {
              text: "Immich",
              link: "/use-cases/immich",
              collapsed: true,
              items: [
                {
                  text: "Import photos from NAS",
                  link: "/use-cases/immich-import-from-nas",
                },
                {
                  text: "Store uploads on NAS",
                  link: "/use-cases/immich-store-uploads-on-nas",
                },
              ]
            },
            {
              text: "Audiobookshelf",
              link: "/use-cases/audiobookshelf",
            },
            {
              text: "Jellyfin",
              link: "/use-cases/jellyfin",
            },
            {
              text: "Komga",
              link: "/use-cases/komga",
            },
            {
              text: "Navidrome",
              link: "/use-cases/navidrome",
            },
            {
              text: "PhotoPrism",
              link: "/use-cases/photoprism",
            },
            {
              text: "Owncast",
              link: "/use-cases/owncast",
            },
            {
              text: "Photoview",
              link: "/use-cases/photoview",
            },
            {
              text: "Plex",
              link: "/use-cases/plex",
            },
            {
              text: "TREK (NOMAD)",
              link: "/use-cases/trek",
              collapsed: true,
              items: [
                {
                  text: "Advanced settings",
                  link: "/use-cases/trek-advanced-settings",
                }
              ]
            },
            {
              text: "*Arrs",
              link: "/use-cases/arrs",
              collapsed: true,
              items: [
                {
                  text: "*Arr app update notes",
                  link: "/use-cases/arrs-upgrade",
                },
                {
                  text: "Download client update notes",
                  link: "/use-cases/download-clients-upgrade",
                },
              ]
            },
          ]
        },
        {
          text: "Games",
          collapsed: false,
          items: [
            {
              text: "Minecraft",
              link: "/use-cases/minecraft",
            },
            {
              text: "Palworld",
              link: "/use-cases/palworld",
            },
            {
              text: "Pterodactyl Panel",
              link: "/use-cases/pterodactyl",
            },
            {
              text: "Steam",
              collapsed: true,
              items: [
                {
                  text: "Play directly on Olares",
                  link: "/use-cases/steam-direct-play",
                },
                {
                  text: "Stream to other devices",
                  link: "/use-cases/steam-stream",
                },
                {
                  text: "Common issues",
                  link: "/use-cases/steam-common-issues",
                }
              ]
            },
            {
              text: "Valheim",
              link: "/use-cases/valheim",
            },
          ]
        },
        {
          text: "Productivity",
          collapsed: false,
          items: [
            {
              text: "AFFiNE",
              link: "/use-cases/affine",
            },
            {
              text: "Cloudreve",
              link: "/use-cases/cloudreve",
            },
            {
              text: "Answer",
              link: "/use-cases/answer",
            },
            {
              text: "Blinko",
              link: "/use-cases/blinko",
            },
            {
              text: "Docmost",
              link: "/use-cases/docmost",
            },
            {
              text: "Documenso",
              link: "/use-cases/documenso",
            },
            {
              text: "Excalidraw",
              link: "/use-cases/excalidraw",
            },
            {
              text: "Global Situation Dashboard",
              link: "/use-cases/global-situation-dashboard",
            },
            {
              text: "Formbricks",
              link: "/use-cases/formbricks",
            },
            {
              text: "Firefly III",
              link: "/use-cases/firefly-iii",
            },
            {
              text: "FreshRSS",
              link: "/use-cases/freshrss",
            },
            {
              text: "Halo",
              link: "/use-cases/halo",
            },
            {
              text: "Miniflux",
              link: "/use-cases/miniflux",
            },
            {
              text: "Ghost",
              link: "/use-cases/ghost",
            },
            {
              text: "HomeBox",
              link: "/use-cases/homebox",
            },
            {
              text: "Karakeep",
              link: "/use-cases/karakeep",
            },
            {
              text: "Leantime",
              link: "/use-cases/leantime",
            },
            {
              text: "Linkwarden",
              link: "/use-cases/linkwarden",
            },
            {
              text: "Listmonk",
              link: "/use-cases/listmonk",
            },
            {
              text: "Mastodon",
              link: "/use-cases/mastodon",
            },
            {
              text: "Mattermost",
              link: "/use-cases/mattermost",
            },
            {
              text: "Mautic",
              link: "/use-cases/mautic",
            },
            {
              text: "n8n",
              link: "/use-cases/n8n",
            },
            {
              text: "Nextcloud",
              link: "/use-cases/nextcloud",
            },
            {
              text: "Mealie",
              link: "/use-cases/mealie",
            },
            {
              text: "Memos",
              link: "/use-cases/memos",
            },
            {
              text: "Medusa",
              link: "/use-cases/medusa",
            },
            {
              text: "Odoo",
              link: "/use-cases/odoo",
            },
            {
              text: "Teable",
              link: "/use-cases/teable",
            },
            {
              text: "NocoBase",
              link: "/use-cases/nocobase",
            },
            {
              text: "NocoDB",
              link: "/use-cases/nocodb",
            },
            {
              text: "ntfy",
              link: "/use-cases/ntfy",
            },
            {
              text: "Novel",
              link: "/use-cases/novel",
            },
            {
              text: "Obsidian LiveSync",
              link: "/use-cases/obsidian-livesync",
            },
            {
              text: "Penpot",
              link: "/use-cases/penpot",
            },
            {
              text: "Plane",
              link: "/use-cases/plane",
            },
            {
              text: "Rallly",
              link: "/use-cases/rallly",
            },
            {
              text: "Radicale",
              link: "/use-cases/radicale",
            },
            {
              text: "RNA Sequencing",
              link: "/use-cases/rna-sequencing",
            },
            {
              text: "ShowDoc",
              link: "/use-cases/showdoc",
            },
            {
              text: "SimpleMindMap",
              link: "/use-cases/simple-mind-map",
            },
            {
              text: "Sim",
              link: "/use-cases/sim",
            },
            {
              text: "Twenty",
              link: "/use-cases/twenty",
            },
            {
              text: "solidtime",
              link: "/use-cases/solidtime",
            },
            {
              text: "WeChat Markdown Editor",
              link: "/use-cases/wechat-markdown-editor",
            },
            {
              text: "WordPress",
              link: "/use-cases/wordpress",
            },
            {
              text: "OnlyOffice",
              link: "/use-cases/onlyoffice",
              collapsed: true,
              items: [
                {
                  text: "Migration guide",
                  link: "/use-cases/onlyoffice-migration",
                },
              ],
            },
            {
              text: "wger",
              link: "/use-cases/wger",
            },
            // {
            //   text: "Stirling PDF",
            //   link: "/use-cases/stirling-pdf",
            // },
          ]
        },
        {
          text: "Developer tools",
          collapsed: false,
          items: [
            {
              text: "Code Server",
              link: "/use-cases/code-server",
            },
            {
              text: "Appsmith",
              link: "/use-cases/appsmith",
            },
            {
              text: "Coder",
              link: "/use-cases/coder",
            },
            {
              text: "Jupyter Notebook",
              link: "/use-cases/jupyter-notebook",
            },
            {
              text: "Directus",
              link: "/use-cases/directus",
            },
            {
              text: "Hasura",
              link: "/use-cases/hasura",
            },
            {
              text: "Hoppscotch",
              link: "/use-cases/hoppscotch",
            },
            {
              text: "Gitea",
              link: "/use-cases/gitea",
            },
            {
              text: "GitLab",
              link: "/use-cases/gitlab",
            },
            {
              text: "JupyterHub",
              link: "/use-cases/jupyterhub",
            },
            {
              text: "Langfuse",
              link: "/use-cases/langfuse",
            },
            {
              text: "Supabase",
              link: "/use-cases/supabase",
            },
          ]
        },
        {
          text: "Utilities",
          collapsed: false,
          items: [
            {
              text: "AdGuard Home and Unbound",
              link: "/use-cases/adguard-home-unbound",
            },
            {
              text: "MTranServer",
              link: "/use-cases/mtranserver",
            },
            {
              text: "DeepSeek-OCR2 WebUI V3",
              link: "/use-cases/deepseek-ocr",
            },
            {
              text: "PDFMathTranslate",
              link: "/use-cases/pdfmathtranslate",
            },
            {
              text: "Chromium",
              link: "/use-cases/chromium",
            },
            {
              text: "Context7",
              link: "/use-cases/context7",
            },
            {
              text: "Hindsight",
              link: "/use-cases/hindsight",
            },
            {
              text: "Falco",
              link: "/use-cases/falco",
            },
            {
              text: "Crawl4AI",
              link: "/use-cases/crawl4ai",
            },
            {
              text: "Firefox",
              link: "/use-cases/firefox",
            },
            {
              text: "Firecrawl",
              link: "/use-cases/firecrawl",
            },
            {
              text: "FlareSolverr",
              link: "/use-cases/flaresolverr",
            },
            {
              text: "Metube",
              link: "/use-cases/metube",
            },
            {
              text: "JDownloader 2",
              link: "/use-cases/jdownloader-2",
            },
            {
              text: "Netdata",
              link: "/use-cases/netdata",
            },
            {
              text: "LibreSpeed",
              link: "/use-cases/librespeed",
            },
            {
              text: "Uptime Kuma",
              link: "/use-cases/uptime-kuma",
            },
            {
              text: "Qinglong",
              link: "/use-cases/qinglong",
            },
            {
              text: "RustDesk Server",
              link: "/use-cases/rustdesk",
            },
            {
              text: "SearXNG",
              link: "/use-cases/searxng",
              collapsed: true,
              items: [
                {
                  text: "Migration guide",
                  link: "/use-cases/searxng-migration",
                },
              ],
            },
            {
              text: "Frigate NVR",
              link: "/use-cases/frigate",
            },
            {
              text: "Home Assistant",
              link: "/use-cases/home-assistant",
            },
          ]
        },
      ],
    }
