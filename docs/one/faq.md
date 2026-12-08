---
outline: [2,3]
description: Find answers about Olares One hardware, local AI, gaming, operating systems, and everyday use.
head:
  - - meta
    - name: keywords
      content: Olares One, Olares, personal cloud
---
# Olares One FAQs

Find answers about Olares One capabilities, compatibility, and everyday use.

:::tip Olares One support
If you can’t find the answer to your question below, email hi@olares.com for pre-sales inquiries. For after-sales support, [submit a ticket](../manual/help/request-technical-support.md#submit-a-ticket).
:::

## Product & specifications

### What is Olares One?

Olares One is a dedicated personal cloud device designed for local AI. It integrates workstation-grade hardware with Olares OS, an open-source operating system that allows you to run AI agents and store data on hardware you physically control.

### What is a personal cloud?

A personal cloud is a private infrastructure that replicates the utility of public cloud services, such as anywhere-access to files and computing power. It runs entirely on your own hardware to ensure data sovereignty.

### What are the technical specifications for Olares One?

* **Processor**: Intel Ultra 9 275HX
* **GPU**: NVIDIA RTX 5090 Mobile
* **Memory**: 96GB RAM
* **Storage**: 2TB NVMe SSD

For details, see [Olares One specifications](spec).

### How does the RTX 5090 Mobile in Olares One compare with the desktop RTX 5090?

The RTX 5090 Mobile combines 24 GB of GDDR7 memory with NVIDIA's Blackwell architecture and CUDA support in a compact, lower-power design. This makes it a strong fit for running local AI around the clock at home:

- **Lower power and cooling requirements**: Olares One's GPU runs at up to 175 W in Performance mode, compared with the desktop RTX 5090's 575 W power rating. The smaller power budget makes it easier to cool a compact device that stays on throughout the day.
- **24 GB of dedicated GPU memory**: This matches the VRAM capacity of the [desktop RTX 4090](https://www.nvidia.com/en-us/geforce/graphics-cards/40-series/rtx-4090/). It gives you room for larger quantized models and more conversation context than 8 GB or 16 GB GPUs.
- **An established local AI ecosystem**: Community quantized models and deployment guides already cater to 24 GB GPUs, giving you a useful starting point for choosing models and memory settings.

Here is how the two RTX 5090 variants compare:

| Specification | RTX 5090 Mobile in Olares One | Desktop RTX 5090 reference design |
| --- | --- | --- |
| CUDA cores | 10,496 | 21,760 |
| GPU memory | 24 GB GDDR7 | 32 GB GDDR7 |
| Memory interface | 256-bit | 512-bit |
| GPU power | Up to 175 W in Performance mode | 575 W total graphics power |

The desktop RTX 5090 offers more capacity for larger models and more parallel computing resources. The mobile version balances local AI capability with the power and space requirements of an always-on home device.

GPU specifications are from NVIDIA's [laptop GPU comparison](https://www.nvidia.com/en-us/geforce/laptops/compare/) and [desktop RTX 5090 specifications](https://www.nvidia.com/en-us/geforce/graphics-cards/50-series/rtx-5090/). For Olares One power modes, see [Power consumption](#what-is-the-power-consumption).

For measured LLM performance, image and video generation times, and test configurations, see [Olares One AI benchmarks](https://www.olares.com/benchmarks/hardware/olares-one).

### How loud is the device?

Olares One operates quietly even under load. In lab testing, the device generates 19dB when idle and remains under 39dB under maximum load.

### What is the power consumption?

The device consumes 30W in standby. Under load, the GPU power depends on your selected mode:
* **Silent Mode**: GPU 50W
* **Performance Mode**: GPU 175W

When the CPU is fully utilized on its own, power consumption reaches 120W. During combined maximum load, the system balances power distribution with the CPU operating at 55W and the GPU at 175W. The thermal design sustains these performance levels.

### What ports are available?

The device includes the following physical ports:
* 1 × Thunderbolt 5 with 80 Gbps bandwidth
* 1 × RJ45 Ethernet at 2.5 Gbps
* 1 × USB-A 3.2 Gen2 with 10 Gbps speed
* 1 × HDMI 2.1 with 48 Gbps bandwidth

### How is Olares One different from DGX Spark, AI Max+ 395 and other AI PCs?

Olares One combines an x86 processor and NVIDIA CUDA GPU with Olares OS to host local AI models, agents, and apps. Market handles app installation and updates, Router connects apps to models, and LarePass provides access from your phone or computer.

For a comparison of LLM performance and image and video generation times across Olares One, Mac Studio, DGX Spark, and AI Max+ 395 devices, see the [local AI benchmarks](https://www.olares.com/benchmarks/). Each result includes the model and software configuration used for the test.

### How does Olares One compare with building my own AI PC?

A DIY build lets you choose components around your budget, GPU needs, and upgrade plans. You also select and assemble the hardware, install the operating system, and configure your AI software.

Olares One provides a compact system designed for continuous operation. You can complete [initial setup from your phone](first-boot.md), install models and apps from Market, and access them remotely through LarePass.

Olares OS is free and open source, so you can also [install it on compatible hardware you build or already own](../manual/get-started/install-olares.md). When comparing costs, consider GPU memory, power consumption, cooling, and the time you want to spend setting up and maintaining the system.

### Is it possible to upgrade or expand the hardware?

Yes. You can modify the hardware through several internal slots and expansion ports:
* **Storage**: The motherboard includes two M.2 2280 SSD slots, one PCIe 5.0 x4 and one PCIe 4.0 x4. The preinstalled 2TB SSD occupies the PCIe 5.0 slot. The PCIe 4.0 slot remains available for system storage expansion via LVM or for a dual-boot configuration. See [Expand storage with an internal SSD](expand-storage-internal-ssd.md).
* **Memory**: The RAM capacity can be upgraded to a maximum of 128GB.
* **External graphics**: You can connect a compatible Thunderbolt external graphics device. See [Can I use an eGPU with Olares One?](#can-i-use-an-egpu-with-olares-one)

### What SSD can I install in Olares One?

When choosing an internal SSD, check the following requirements:

- **Form factor and interface**: M.2 2280 (22 mm wide and 80 mm long), with a Key M connector and the NVMe protocol.
- **Component layout and thickness**: Choose a single-sided SSD with chips on only one side and a total thickness of no more than 2.38 mm. Double-sided SSDs cannot be installed because their underside chips come into contact with components beneath the drive.
- **Heatsink**: Choose a version without a preinstalled heatsink. Versions with a heatsink exceed the available height and cannot be installed.

Component layout and thickness can vary between capacities and versions within the same SSD series. Check the exact model against the requirements above before buying.

Only the factory-installed SSD has been validated in Olares One. Thermal performance and compatibility of other models remain unverified.

For slot availability, see [Hardware expansion options](#is-it-possible-to-upgrade-or-expand-the-hardware). To add an installed SSD to Olares OS storage, see [Expand storage with an internal SSD](expand-storage-internal-ssd.md).

### Can I use an eGPU with Olares One?

Yes. You can connect a Thunderbolt external graphics device with a GPU already installed, or install a compatible desktop NVIDIA GPU in a powered eGPU dock or enclosure. Hardware compatibility and setup differ between Olares OS and Windows 11.

See [Connect an eGPU to Olares One](egpu.md) for known compatibility, current limitations, and setup instructions.

<span id="is-there-a-way-to-view-the-olares-os-ui-via-hdmi"></span>

### Can I connect a monitor and use Olares OS directly?

You currently access [Olares Desktop](../manual/olares/desktop.md) through a browser on another device. With the standard Olares OS setup, a monitor connected via HDMI displays the host's text-based system console.

Direct graphical access to Olares OS from a connected monitor is on our roadmap.

To play games on a connected monitor, install Steam Headless from Olares Market and complete its initial setup. See [Play Steam games locally on Olares](../use-cases/steam-direct-play.md) for the steps.

### Is Olares One designed for "always-on" operation?

Yes. Olares One functions as a personal AI cloud and reliably supports 24/7 continuous operation for scenarios like Large Language Model (LLM) hosting.

### Does Olares One support out-of-band management?

Support for common out-of-band management capabilities on Olares One is as follows:

- **Automatic startup**: Supported. Olares One can start automatically when AC power is connected or restored after a power outage.
  - On Olares OS, this feature requires Olares OS 1.12.6 or later and EC firmware 1.03 or later. See [Check device status and manage hardware settings](hardware-settings.md#set-automatic-startup).
  - On Ubuntu, configure the setting from the command line. See **Configure automatic startup** in the [Ubuntu Server](install-ubuntu-server.md#configure-automatic-startup) or [Ubuntu Desktop](install-ubuntu-desktop.md#configure-automatic-startup) installation guide.
- **Wake-on-LAN (WOL)**: Supported on Olares One running Olares OS, Ubuntu, or Windows, with EC firmware 1.01 or later and a wired network connection. For setup and wake-up instructions on the same local network, see [Set up Wake-on-LAN for Olares One](wake-on-lan.md). The Windows steps cover waking from sleep.
- **Remote KVM**: Not supported.
- **IPMI**: Not supported.

### Does Olares One require a subscription or other ongoing fees?

Olares One is a one-time hardware purchase with no required subscription. Olares OS, system updates, apps in Olares Market, and local AI inference are free to use.

Your regular running costs are electricity and internet access. If you choose to connect a cloud model API, such as OpenAI or Anthropic, its usage is billed by that provider.

Olares Space offers optional paid plans for two services:

- **Cloud backup**: Integrated cloud storage for your backups. You can also back up to your own external drive or S3-compatible storage.
- **Remote access (FRP)**: Higher traffic allowances and faster connections through Olares-hosted relay servers. You can also access Olares remotely through [LarePass VPN](access-olares-via-vpn.md) or your own FRP server.

Every Olares One purchase includes a complimentary 2-year Olares Space Basic membership. When it expires, your account returns to the Free plan, and you can continue using Olares One and local AI without renewing. For included benefits and activation steps, see [Redeem Olares Space membership](redeem-membership.md).

<span id="is-there-a-way-to-access-the-device-without-the-internet"></span>

### Can I use the device without an internet connection?

Yes. After activation, you can use installed apps and downloaded models that run locally, and access Olares Desktop over your local network without an internet connection. Before going offline, complete activation, download what you need, and [configure local access](access-olares-via-local-domain.md).

App and model downloads, system updates, cloud model APIs, and other features that use external services need an internet connection.

### Does the device prevent data loss during power outages?

Olares One uses the ext4 Linux file system to prevent file system corruption during sudden power loss. The power supply and motherboard design include voltage regulation for hardware protection.

Olares OS also includes a built-in automatic backup mechanism for periodic, encrypted backups to external locations.

We plan to enhance support for UPS devices to ensure graceful shutdowns during power interruptions, alongside native support for snapshot backups similar to Time Machine.

### Does the device support a GPU MUX switch?

Yes. Olares One supports both GPU MUX and Optimus modes. The system defaults to GPU MUX mode to enable a direct connection to the discrete GPU. Change this setting in the BIOS if needed.

## AI & gaming

### Can I use local AI instead of paid AI subscriptions?

Yes. You can run local models for chat, writing, coding, research, and media creation. Choose a setup based on the tasks you use a subscription for:

| Task | Local models or workflow | Example apps |
| --- | --- | --- |
| Chat and writing | A local LLM, such as Qwen, answers questions and drafts text | [LobeHub](../use-cases/lobechat.md) or [Open WebUI](../use-cases/openwebui.md) as the chat interface |
| Document Q&A | A local LLM works with documents retrieved from your knowledge base | [LobeHub](../use-cases/lobechat.md) |
| Research reports with citations | A local LLM analyzes sources retrieved through SearXNG | [Local Deep Research](../use-cases/local-deep-research.md) |
| Writing and testing code | A local model works with an agent that edits files and runs tests | [OpenCode](../use-cases/opencode.md), [Claude Code](../use-cases/claude-code.md), or [Codex CLI](../use-cases/codex-cli.md) |
| Image and video creation | A workflow calls local models to generate or edit images and videos | [FlowStudio](../use-cases/flowstudio.md) or [ComfyUI](../use-cases/comfyui.md) |
| Music creation | Local music models generate songs from lyrics and style prompts | [YuE2 Studio](../use-cases/yue2-studio.md) or [Music Studio](../use-cases/music-studio.md) |

Browse [Olares Market](https://market.olares.com) for more apps and models.

### Can I host always-on AI agents on Olares One?

Yes. Agents hosted on Olares One can run around the clock, independently of your laptop or phone. Install an agent from Market and connect it to a local model. Available agents include:

- **[Lares](../use-cases/lares.md)**: Olares' native agent for managing files, apps, and device settings, with integrations for research and creative tasks.
- **[OpenClaw](../use-cases/openclaw.md)**: A personal agent you can interact with through messaging apps, with tools and skills for tasks such as document handling and web browsing.
- **[Hermes Agent](../use-cases/hermes.md)**: An agent with memory across sessions and reusable skills for managing files, apps, and coding tasks.

### Which local LLMs can I run?

Olares Market provides ready-to-install LLM apps with model-and-engine combinations validated for Olares. The apps include a configured inference engine and download the required model files during setup.

Choose a model by the task you want to perform, such as chat, coding, image understanding, or tool use, and check its memory requirements. Browse [Olares Market](https://market.olares.com) for the current models and supported capabilities, or follow [Run local LLMs](../use-cases/llm-base-apps.md) to get started.

### Can I install newer models or models that are not in Market?

Yes. Install new model apps as they become available in Market. To run a model from Hugging Face or the Ollama library, create an instance from an Engine Base app. Olares provides llama.cpp, Ollama, vLLM, and SGLang Engine Base apps.

Choose an engine that supports the model's architecture and file format, then set its memory and context limits for your device. The [local model guide](../use-cases/llm-base-apps.md) explains engine selection and configuration.

For models tested on Olares One, the [benchmark results](https://www.olares.com/benchmarks/hardware/olares-one) include the quantization, inference engine, and test settings, so you can compare measured performance before choosing a setup.

### How do GPU memory and system memory affect model choice?

Olares One has two separate memory pools: 24 GB of GPU memory (VRAM) and 96 GB of system memory (RAM). VRAM holds model weights and the context cache used during GPU inference. RAM runs the operating system and apps. With an engine that supports CPU and GPU inference, RAM can also hold the part of a larger model processed by the CPU.

Quantization reduces the memory needed for model weights by storing them at lower precision. Leave room for the context cache as well, which grows with longer conversations and more concurrent requests. See [Run local LLMs](../use-cases/llm-base-apps.md) for model and memory settings.

### Can I use coding agents with local models?

Yes. Install [OpenCode](../use-cases/opencode.md), [Claude Code](../use-cases/claude-code.md), or [Codex CLI](../use-cases/codex-cli.md) from Market and connect it to a local model through Router. The model generates responses and tool calls. The agent edits files and runs commands and tests in its development environment.

You can also run OpenCode CLI on your own computer and connect it to the model on Olares. In this setup, files and code execution stay on your computer, while model inference runs on Olares One. See [Use Olares Router as your AI gateway](../use-cases/olares-router.md).

### Which languages does Olares One support?

Language support depends on what you are using:

- **Olares and LarePass interfaces**: English, Simplified Chinese, German, Spanish, Italian, French, and Japanese. See [Olares language settings](../manual/olares/settings/language-appearance.md) and [LarePass language settings](../manual/larepass/index.md#change-the-language).
- **Third-party apps**: Language options are provided by each app.
- **AI models**: Chat, speech recognition, and speech generation models each have their own language support. Select a model that supports the language you want to use.

### Can local AI models understand images?

Yes. A vision-capable model can analyze an uploaded image and answer questions about its contents. Choose a model that supports image input in Market.

Connect the model to a chat app that accepts image attachments, then upload an image with your question. See [Run local LLMs](../use-cases/llm-base-apps.md) for model setup.

### Can local AI models access the internet for research?

Yes. An agent can call search and page-reading tools, then use a local model to analyze the results. Olares Market provides both types of tool:

- **[SearXNG](../use-cases/searxng.md)** searches the web and returns relevant links and snippets.
- **[Firecrawl](../use-cases/firecrawl.md)** reads web pages and turns their content into text the model can process.

Connect these tools to an agent to build a research workflow. For a setup using Lares and Router, see [Research the web with Lares](../use-cases/lares-web-research.md).

### Can I use a NAS for storage and use Olares for AI processing?

Yes, we highly recommend this workflow. You can mount your NAS to Olares One as an SMB share. Olares can then index, sort, and process the photos and videos stored on the NAS via apps like Immich.

### Can I use local AI from my phone?

Yes. You can use mobile-compatible AI apps hosted on Olares One from your phone's browser or the [Apps tab in LarePass](../manual/larepass/manage-apps-with-larepass.md). Local model inference runs on Olares One, while you interact with the app on your phone.

For access away from home, keep Olares One powered on and connected to the internet, then enable [LarePass VPN](access-olares-via-vpn.md) on your phone.

### Can I use LM Studio to manage models on Olares?

LM Studio functions as a client-side desktop application rather than a server-side service, so it cannot be installed directly on Olares One.

However, you have two alternatives:
* Use [LobeHub](../use-cases/lobechat.md) to chat with models hosted on Olares.
* Run a local instance of LM Studio on your computer and configure it to access the AI models hosted on Olares One via API.

### Does performance drop if I load multiple models simultaneously?

Loading multiple models that exceed GPU memory typically causes a crash. Olares addresses this with a time-slicing mechanism.

The system temporarily swaps models not actively in use to the 96GB system memory, and loads the active model into the GPU. This keeps multiple models ready with only about a 5% performance overhead during switching.

Alternatively, you can:
- Split the GPU memory so multiple apps run simultaneously without swapping.
- Assign the entire GPU to a single application for maximum raw performance.

Switch these modes directly from Olares Settings without additional modifications.

### Is the device capable of high-end gaming?

Yes. You can connect a monitor to play directly via Steam, or use the device as a game server to stream titles to your laptop, TV, or phone via Moonlight.

### Can I use Olares One for VR devices such as Quest 3?

We are actively testing compatibility with VR and AR devices, such as Quest 3, to include support in future updates.

### How does gaming performance compare to Windows?

Olares One supports gaming by streaming as a Steam server via Moonlight, or playing directly via a connected monitor.

In direct play scenarios, testing shows Cyberpunk 2077 achieves approximately 90% of the performance compared to the same hardware running Windows. This aligns with other high-end Linux gaming setups. We anticipate further compatibility improvements as SteamOS adoption grows.

## Operating system

### Can I run Windows on Olares One?

Yes. Choose a setup based on how you want to use Windows:

- **Alongside Olares OS**: Install the Windows app from Market and connect to the virtual machine from another computer using Remote Desktop (RDP). Your Olares services keep running. The VM uses Intel integrated graphics on Olares One. NVIDIA GPU passthrough is not supported. See [Run Windows in a virtual machine](../use-cases/windows.md).
- **As a native operating system**: [Install Windows on a second SSD](dual-boot-dual-drive.md) for dual boot, or [replace Olares OS on the primary drive](install-windows-primary-drive.md). Use a connected monitor, keyboard, and mouse, and install the [Olares One Windows drivers](install-nvidia-driver.md) to use the RTX 5090 Mobile. With dual boot, you choose one OS at startup. Olares services are offline while Windows is running.

### Can the Windows VM use the GPU?

Currently, GPU passthrough is not supported. The NVIDIA RTX 5090 Mobile functions as the primary GPU for Olares OS to power local AI applications. Assigning it to a virtual machine would detach it from the host OS and disable these features.

Windows VMs utilize the integrated Intel graphics, which handle lightweight tasks effectively. For GPU-intensive workloads like gaming, we recommend setting up a dual-boot configuration.

### Can I wipe Olares OS and install Linux or Windows natively?

Yes. You have full ownership of the hardware. You can wipe the pre-installed OS to install Windows or any Linux distribution. In this configuration, Olares One functions as a standard high-performance workstation equipped with an NVIDIA RTX 5090 Mobile GPU, allowing you to use a monitor, keyboard, and mouse like a standard desktop computer.

## Clustering

### Is it possible to connect two Olares One units together?

Yes. Olares OS is built on Kubernetes, which allows multiple Olares devices to form a cluster. The system automatically schedules applications within the cluster and loads models across multiple devices.

Forming a cluster currently requires command-line operations. We plan to introduce a fully UI‑based experience to manage this process in future updates.

See [Connect two Olares One devices](connect-two-olares-one.md) for requirements and setup steps.

### Does clustering make a single game or AI task run faster?

No. Clustering improves total system throughput and concurrency, but it does not double the speed of a single task.

For example, by clustering two units:
- You can run Elden Ring on one unit and Cyberpunk 2077 on another simultaneously. However, you cannot combine two units to run a single instance of Cyberpunk 2077 at double the frame rate.
- You can generate two images in 6 seconds, rather than generating a single image in 3 seconds.

### How does clustering benefit AI workloads?

Clustering supports larger models or complex workflows that a single device cannot handle.

For LLMs, the system uses vLLM pipeline parallelism to distribute the model across multiple units. This supports much larger models than a single device handles, though inference speed decreases compared to using multiple GPUs on a single motherboard due to network latency.

It also enables complex pipelines. For example, you can run a digital human application where the LLM runs on one node while the Text-to-Speech (TTS) and Automatic Speech Recognition (ASR) services run on another.

### Does clustering increase the available memory?

Yes. The total available memory capacity roughly doubles when connecting two identical units. The system distributes applications across nodes to maximize available resources.

### Can I cluster with third-party devices like Mac Studio or DGX Spark?

Currently, Olares supports clustering only for devices with the same architecture running the same OS. 

We plan to add clustering compatibility for third-party devices, such as Mac Studio, DGX Spark, and AI MAX 395+, in future updates.

### Can I use a NAS as part of the cluster?

No. Most NAS operating systems use closed environments and cannot run Olares nodes.

However, Olares One can mount NAS directories via the SMB protocol. This allows you to manage files on your NAS as if they were local folders on the Olares One.

### How does GPU scheduling work in a cluster?

Olares OS manages GPU allocation at the operating system level. GPU scheduling falls into four stages of complexity:
1. Single node, single GPU.
2. Single node, multiple GPUs.
3. Multiple nodes, multiple GPUs with the same architecture.
4. Multiple nodes, multiple GPUs with different architectures.

Olares currently operates at Stage 3, clustering multiple devices running the same OS and architecture.

Stage 4 remains partially automated and requires manual intervention, such as pulling the specific container images for the corresponding architecture. We plan to rewrite the scheduling algorithm to automate this support in future updates.

### Is federated learning or shared compute supported?

We are exploring advanced computing models, including federated learning, distributed AI training, and shared compute networks.

While the hardware easily handles these workloads, building a stable, production-ready solution is a long-term goal. Ultimately, these features rely on third-party applications rather than the core operating system.

### Why is the Ethernet port limited to 2.5Gbps if the device is meant for clustering?

We understand that 10Gbps is preferred for clustering to maximize data transfer between nodes. However, the inclusion of a 2.5Gbps Ethernet port is a strict limitation imposed by the hardware platform vendor.

## Purchasing & support

### Where can I check the price, shipping costs, and taxes?

See the [Olares One store page](https://shop.olares.com/products/olares-one) for current pricing, configurations, and promotions. Select your delivery destination and review the shipping and tax information at checkout. The [Shipping Policy](https://shop.olares.com/policies/shipping-policy) explains how duties and taxes are handled for different destinations.

For multi-unit purchases or help with a destination not listed at checkout, contact hi@olares.com.

### Where can I find warranty and return information?

The [Warranty Policy](https://shop.olares.com/pages/warranty-policy) explains coverage, repairs, replacements, and shipping arrangements. The [Return & Refund Policy](https://shop.olares.com/policies/refund-policy) explains return eligibility and regional terms.

For a hardware issue, contact hi@olares.com with your order number, device serial number, and a description of the problem. The support team can help diagnose the issue and provide return instructions if service is needed.

## Using Olares One

### Why do apps stop automatically?

When memory runs low, Olares automatically stops apps to free RAM and keep the system running. This protection takes effect before RAM is completely used up, so Dashboard can still show available memory when an app stops.

See [Memory protection and automatic app stops](../manual/memory-protection.md) for illustrated examples and what to do when an app has stopped.

### Can I update or configure the BIOS?

Yes. You can update the BIOS and Embedded Controller (EC) firmware as new versions release. While the system hides advanced BIOS options by default to maintain stability, you can also unlock them to perform deep hardware configurations according to your needs.

For detailed instructions, see [Manage BIOS](../one/update-firmware.md).

### How to set up a dual-boot system?

Install Windows on a second NVMe SSD to keep the operating systems on separate drives. Follow [Dual-boot Windows on a secondary SSD](dual-boot-dual-drive.md), which explains how to disable the Olares OS drive during installation and set up the boot menu afterward.

### Does the system support switching between Olares OS and Windows?

Yes. Both the UEFI Boot Manager and GRUB support this configuration. You can set Olares OS as the persistent default boot option in the BIOS. To boot into Windows for specific tasks like gaming, select the Windows Boot Manager during the startup sequence.

## Advanced usage and configuration

### Does Olares support multiple users with their own accounts?

Yes. Olares functions as a multi‑user system. You can create separate accounts for friends or family, and they can connect using their own LaresPass app.

The system supports three account roles:
* **Super Admin**: The user who initially activates the system and manages admins.
* **Admin**: Perform cluster‑level tasks.
* **Member**: Access shared services.

### Can I host a mail server on Olares One?

Hosting a mail server is technically possible but complex.

Olares supports open‑source solutions like Mail‑in‑a‑Box, Mailserver, and Mailcow. However, major providers often flag self-hosted email servers as spam, making reliable delivery difficult.

### Is it possible to install a VPN for outbound traffic?

Yes. Olares provides built-in support for Tailscale and Headscale. Configure and use a specific exit node for your outbound traffic.

### Do I need a static IP to host Olares One as a server?

No. Olares provides two external access options: reverse proxy and VPN. These solutions allow you to securely access your device from anywhere without a static IP.

### Can Olares One function as a media server?

Yes. Olares One can function as a Plex server. It supports hardware-accelerated transcoding and utilizes both the CPU and GPU for efficient decoding.

### Can I use SMB to sync or back up files to a NAS?

Yes. Olares One supports SMB sharing, allowing you to sync files with or back up data to an external NAS.

### Is the file system encrypted?

By default, the system does not use full-disk encryption. We plan to make this a standard, user-configurable option in future updates.
