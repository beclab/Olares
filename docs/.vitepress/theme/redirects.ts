export const redirects = {
    // The legacy Hermes guide follows the app name across Olares releases.
    '/use-cases/hermes-1.12.7': '/use-cases/hermes-legacy',
    '/zh/use-cases/hermes-1.12.7': '/zh/use-cases/hermes-legacy',

    // Retired Vault overview pages point directly to the Vault basics guides.
    '/manual/olares/vault': '/manual/olares/vault/vault-items',
    '/manual/olares/vault/': '/manual/olares/vault/vault-items',
    '/manual/olares/vault/index': '/manual/olares/vault/vault-items',
    '/zh/manual/olares/vault': '/zh/manual/olares/vault/vault-items',
    '/zh/manual/olares/vault/': '/zh/manual/olares/vault/vault-items',
    '/zh/manual/olares/vault/index': '/zh/manual/olares/vault/vault-items',

    // Normalize Wise index aliases to the canonical directory URLs.
    '/manual/olares/wise/index': '/manual/olares/wise/',
    '/zh/manual/olares/wise/index': '/zh/manual/olares/wise/',

    // Retired custom-domain guides and legacy Space URLs point to the full tutorial.
    '/manual/larepass/create-org-account': '/manual/best-practices/set-custom-domain',
    '/manual/space/host-domain': '/manual/best-practices/set-custom-domain',
    '/manual/space/manage-domain': '/manual/best-practices/set-custom-domain',
    '/space/host-domain': '/manual/best-practices/set-custom-domain',
    '/space/manage-domain': '/manual/best-practices/set-custom-domain',
    '/zh/manual/larepass/create-org-account': '/zh/manual/best-practices/set-custom-domain',
    '/zh/manual/space/host-domain': '/zh/manual/best-practices/set-custom-domain',
    '/zh/manual/space/manage-domain': '/zh/manual/best-practices/set-custom-domain',
    '/zh/space/host-domain': '/zh/manual/best-practices/set-custom-domain',
    '/zh/space/manage-domain': '/zh/manual/best-practices/set-custom-domain',

    // Retired AI app connection guides, including the 1.12.6 versions.
    '/manual/best-practices/connect-ai-apps': '/use-cases/olares-router',
    '/manual/best-practices/connect-ai-apps-1.12.6': '/use-cases/olares-router',
    '/zh/manual/best-practices/connect-ai-apps': '/zh/use-cases/olares-router',
    '/zh/manual/best-practices/connect-ai-apps-1.12.6': '/zh/use-cases/olares-router',

    // Retired NemoClaw tutorials → the closest live OpenClaw guides.
    '/use-cases/nemoclaw': '/use-cases/openclaw',
    '/use-cases/nemoclaw-1.12.6': '/use-cases/openclaw',
    '/use-cases/nemoclaw-google-workspace': '/use-cases/openclaw-skills',
    '/use-cases/nemoclaw-olares-cli': '/use-cases/openclaw-olares-skills',
    '/use-cases/nemoclaw-common-issues': '/use-cases/openclaw-common-issues',
    '/zh/use-cases/nemoclaw': '/zh/use-cases/openclaw',
    '/zh/use-cases/nemoclaw-1.12.6': '/zh/use-cases/openclaw',
    '/zh/use-cases/nemoclaw-google-workspace': '/zh/use-cases/openclaw-skills',
    '/zh/use-cases/nemoclaw-olares-cli': '/zh/use-cases/openclaw-olares-skills',
    '/zh/use-cases/nemoclaw-common-issues': '/zh/use-cases/openclaw-common-issues',

    // Retired Control Hub host terminal pages.
    '/manual/olares/controlhub/terminal': '/manual/access-olares-terminal',
    '/zh/manual/olares/controlhub/terminal': '/zh/manual/access-olares-terminal',
    '/one/access-terminal-control-hub': '/one/access-terminal-ssh',
    '/zh/one/access-terminal-control-hub': '/zh/one/access-terminal-ssh',

    // Move the Hindsight app tutorial to Use cases.
    '/manual/tutorial/hindsight': '/use-cases/hindsight',
    '/zh/manual/tutorial/hindsight': '/zh/use-cases/hindsight',

    // Root → default docs landing
    '/': '/manual/overview',

    // Studio docs are hidden; redirect legacy Studio URLs to the docs overview.
    '/manual/olares/studio/': '/manual/overview',
    '/manual/olares/studio/deploy': '/manual/overview',
    '/manual/olares/studio/develop': '/manual/overview',
    '/manual/olares/studio/package-upload': '/manual/overview',
    '/manual/olares/studio/assets': '/manual/overview',
    '/developer/develop/tutorial/studio': '/manual/overview',
    '/zh/developer/develop/tutorial/studio': '/zh/manual/overview',

    // Hidden Studio docs → docs overview
    '/developer/develop/tutorial/': '/manual/overview',
    '/developer/develop/tutorial/deploy': '/manual/overview',
    '/developer/develop/tutorial/develop': '/manual/overview',
    '/developer/develop/tutorial/package-upload': '/manual/overview',
    '/developer/develop/tutorial/assets': '/manual/overview',
    '/developer/develop/tutorial/note/': '/manual/overview',
    '/developer/develop/tutorial/note/create': '/manual/overview',
    '/developer/develop/tutorial/note/backend': '/manual/overview',
    '/developer/develop/tutorial/note/frontend': '/manual/overview',
    '/developer/contribute/system-app/overview': '/manual/overview',
    '/developer/contribute/system-app/deployment': '/manual/overview',
    '/developer/contribute/system-app/olares-manifest': '/manual/overview',
    '/developer/contribute/system-app/install': '/manual/overview',
    '/developer/contribute/system-app/other': '/manual/overview',
    '/one/deploy': '/manual/overview',
    '/zh/developer/develop/tutorial/': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/deploy': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/develop': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/package-upload': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/assets': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/note/': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/note/create': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/note/backend': '/zh/manual/overview',
    '/zh/developer/develop/tutorial/note/frontend': '/zh/manual/overview',
    '/zh/developer/contribute/system-app/overview': '/zh/manual/overview',
    '/zh/developer/contribute/system-app/deployment': '/zh/manual/overview',
    '/zh/developer/contribute/system-app/olares-manifest': '/zh/manual/overview',
    '/zh/developer/contribute/system-app/install': '/zh/manual/overview',
    '/zh/developer/contribute/system-app/other': '/zh/manual/overview',
    '/zh/one/deploy': '/zh/manual/overview',

    // Refactor: /space/** → /manual/space/** (the /manual/space/ hub was removed;
    // manage-accounts is the section entry point)
    '/space/': '/manual/space/manage-accounts',
    '/space/billing': '/manual/space/billing',
    '/space/manage-accounts': '/manual/space/manage-accounts',
    '/space/backup-restore': '/manual/olares/settings/backup',
    '/space/create-olares': '/manual/space/create-olares',
    '/space/manage-olares': '/manual/space/manage-olares',
    '/manual/space/': '/manual/space/manage-accounts',

    // Refactor: /zh/space/** → /zh/manual/space/**
    '/zh/space/': '/zh/manual/space/manage-accounts',
    '/zh/space/billing': '/zh/manual/space/billing',
    '/zh/space/manage-accounts': '/zh/manual/space/manage-accounts',
    '/zh/space/backup-restore': '/zh/manual/olares/settings/backup',
    '/zh/space/create-olares': '/zh/manual/space/create-olares',
    '/zh/space/manage-olares': '/zh/manual/space/manage-olares',
    '/zh/manual/space/': '/zh/manual/space/manage-accounts',

    // Rename: deerflow → deerflow2 (permanent: old name is retired)
    '/use-cases/deerflow': '/use-cases/deerflow2',
    '/zh/use-cases/deerflow': '/zh/use-cases/deerflow2',

    // Retired: standalone Ollama guide → Engine Base apps
    '/use-cases/ollama': '/use-cases/llm-base-apps',
    '/zh/use-cases/ollama': '/zh/use-cases/llm-base-apps',

    // Retired: ACE-Step and Music Studio guides → ACE Music
    '/use-cases/music-studio': '/use-cases/ace-music',
    '/zh/use-cases/music-studio': '/zh/use-cases/ace-music',
    '/use-cases/ace-step': '/use-cases/ace-music',
    '/zh/use-cases/ace-step': '/zh/use-cases/ace-music',
    '/use-cases/ace-step-1.5': '/use-cases/ace-music',
    '/zh/use-cases/ace-step-1.5': '/zh/use-cases/ace-music',

    // Retired: FlowStudio guides → Studio apps
    '/use-cases/flowstudio': '/use-cases/qwen-image-2.1',
    '/zh/use-cases/flowstudio': '/zh/use-cases/qwen-image-2.1',
    '/use-cases/flowstudio-create': '/use-cases/qwen-image-2.1',
    '/zh/use-cases/flowstudio-create': '/zh/use-cases/qwen-image-2.1',
    '/use-cases/flowstudio-lares': '/use-cases/lares-creative-studio',
    '/zh/use-cases/flowstudio-lares': '/zh/use-cases/lares-creative-studio',

    // Refactor: openwebui-ollama → openwebui (merged: Ollama is now Option A in the unified quick start)
    '/use-cases/openwebui-ollama': '/use-cases/openwebui',
    '/zh/use-cases/openwebui-ollama': '/zh/use-cases/openwebui',

    // Rename: descriptive slugs → brand slugs (permanent: old names retired)
    '/use-cases/stream-media': '/use-cases/jellyfin',
    '/zh/use-cases/stream-media': '/zh/use-cases/jellyfin',
    '/use-cases/stream-game': '/use-cases/steam-stream',
    '/zh/use-cases/stream-game': '/zh/use-cases/steam-stream',
    '/use-cases/play-games-directly': '/use-cases/steam-direct-play',
    '/zh/use-cases/play-games-directly': '/zh/use-cases/steam-direct-play',

    // Removed: host-cloud-android use case → docs overview.
    '/use-cases/host-cloud-android': '/manual/overview',
    '/zh/use-cases/host-cloud-android': '/zh/manual/overview',

    // Refactor: /manual/concepts/** → /developer/concepts/**
    '/manual/system-architecture': '/developer/concepts/system-architecture',
    '/manual/concepts/': '/developer/concepts/',
    '/manual/concepts/account': '/developer/concepts/account',
    '/manual/concepts/application': '/developer/concepts/application',
    '/manual/concepts/architecture': '/developer/concepts/architecture',
    '/manual/concepts/data': '/developer/concepts/data',
    '/manual/concepts/did': '/developer/concepts/did',
    '/manual/concepts/network': '/developer/concepts/network',
    '/manual/concepts/olares-id': '/developer/concepts/olares-id',
    '/manual/concepts/registry': '/developer/concepts/registry',
    '/manual/concepts/reputation': '/developer/concepts/reputation',
    '/manual/concepts/secrets': '/developer/concepts/secrets',
    '/manual/concepts/self-sovereign-network': '/developer/concepts/self-sovereign-network',
    '/manual/concepts/system-architecture': '/developer/concepts/system-architecture',
    '/manual/concepts/vc': '/developer/concepts/vc',
    '/manual/concepts/wallet': '/developer/concepts/wallet',

    // Rename: /developer/install/cli/olares-* → /developer/install/cli/*
    '/developer/install/cli/olares-info': '/developer/install/cli/info',
    '/developer/install/cli/olares-start': '/developer/install/cli/start',
    '/developer/install/cli/olares-stop': '/developer/install/cli/stop',
    '/developer/install/cli/olares-uninstall': '/developer/install/cli/uninstall',
    '/developer/install/cli/olares-release': '/developer/install/cli/release',
    '/developer/install/cli/olares-change-ip': '/developer/install/cli/change-ip',
    '/developer/install/cli/olares-download': '/developer/install/cli/download',
    '/developer/install/cli/olares-logs': '/developer/install/cli/logs',
    '/developer/install/cli/olares-backups': '/developer/install/cli/backups',

    // Rename: /zh/developer/install/cli/olares-* → /zh/developer/install/cli/*
    '/zh/developer/install/cli/olares-info': '/zh/developer/install/cli/info',
    '/zh/developer/install/cli/olares-start': '/zh/developer/install/cli/start',
    '/zh/developer/install/cli/olares-stop': '/zh/developer/install/cli/stop',
    '/zh/developer/install/cli/olares-uninstall': '/zh/developer/install/cli/uninstall',
    '/zh/developer/install/cli/olares-release': '/zh/developer/install/cli/release',
    '/zh/developer/install/cli/olares-change-ip': '/zh/developer/install/cli/change-ip',
    '/zh/developer/install/cli/olares-download': '/zh/developer/install/cli/download',
    '/zh/developer/install/cli/olares-logs': '/zh/developer/install/cli/logs',
    '/zh/developer/install/cli/olares-backups': '/zh/developer/install/cli/backups',

    // Consolidated Olares CLI onboarding: login now lives in the AI agent tutorial.
    '/developer/cli-log-in': '/developer/cli-install#log-in-to-olares',
    '/zh/developer/cli-log-in': '/zh/developer/cli-install#登录-olares',

    // Refactor: /zh/manual/concepts/** → /zh/developer/concepts/**
    '/zh/manual/system-architecture': '/zh/developer/concepts/system-architecture',
    '/zh/manual/concepts/': '/zh/developer/concepts/',
    '/zh/manual/concepts/account': '/zh/developer/concepts/account',
    '/zh/manual/concepts/application': '/zh/developer/concepts/application',
    '/zh/manual/concepts/architecture': '/zh/developer/concepts/architecture',
    '/zh/manual/concepts/data': '/zh/developer/concepts/data',
    '/zh/manual/concepts/did': '/zh/developer/concepts/did',
    '/zh/manual/concepts/network': '/zh/developer/concepts/network',
    '/zh/manual/concepts/olares-id': '/zh/developer/concepts/olares-id',
    '/zh/manual/concepts/registry': '/zh/developer/concepts/registry',
    '/zh/manual/concepts/reputation': '/zh/developer/concepts/reputation',
    '/zh/manual/concepts/secrets': '/zh/developer/concepts/secrets',
    '/zh/manual/concepts/self-sovereign-network': '/zh/developer/concepts/self-sovereign-network',
    '/zh/manual/concepts/system-architecture': '/zh/developer/concepts/system-architecture',
    '/zh/manual/concepts/vc': '/zh/developer/concepts/vc',
    '/zh/manual/concepts/wallet': '/zh/developer/concepts/wallet',

    // Refactor: /manual/docs-home → /manual/overview
    '/manual/docs-home': '/manual/overview',
    
    // Refactor: /zh/manual/docs-home → /zh/manual/overview
    '/zh/manual/docs-home': '/zh/manual/overview',

    // Consolidated LarePass account-management guides
    '/manual/larepass/import-account': '/manual/larepass/manage-accounts',
    '/manual/larepass/switch-account': '/manual/larepass/manage-accounts',
    '/zh/manual/larepass/import-account': '/zh/manual/larepass/manage-accounts',
    '/zh/manual/larepass/switch-account': '/zh/manual/larepass/manage-accounts',

    // Removed: legacy developer install-step pages (onboarding docs that once lived
    // under /developer/install/) → the real Get started install overview. Note:
    // /developer/install/ is now the "Cluster management" (olares-cli) page, so these
    // must NOT redirect there. No zh installation-troubleshooting: it never existed in zh.
    '/developer/install/activate-olares': '/manual/get-started/install-olares',
    '/developer/install/install-and-activate-olares': '/manual/get-started/install-olares',
    '/developer/install/log-in-to-olares': '/manual/get-started/install-olares',
    '/developer/install/installation-troubleshooting': '/manual/get-started/install-olares',
    '/developer/install/reusables': '/manual/get-started/install-olares',
    '/zh/developer/install/activate-olares': '/zh/manual/get-started/install-olares',
    '/zh/developer/install/install-and-activate-olares': '/zh/manual/get-started/install-olares',
    '/zh/developer/install/log-in-to-olares': '/zh/manual/get-started/install-olares',
    '/zh/developer/install/reusables': '/zh/manual/get-started/install-olares',

    // Removed: empty advanced-dev stub pages → develop section overview
    // (/developer/develop/advanced/ has no index page; the stubs were removed in an earlier cleanup)
    '/developer/develop/advanced/rss': '/developer/develop/',
    '/developer/develop/advanced/frontend': '/developer/develop/',
    '/developer/develop/advanced/notification': '/developer/develop/',
    '/zh/developer/develop/advanced/rss': '/zh/developer/develop/',
    '/zh/developer/develop/advanced/frontend': '/zh/developer/develop/',
    '/zh/developer/develop/advanced/notification': '/zh/developer/develop/',

    // Removed: empty contribute overview stub → contribute landing
    '/developer/contribute/overview': '/developer/contribute/olares',
    '/zh/developer/contribute/overview': '/zh/developer/contribute/olares',

    // Retired protocol development docs → live concepts in the same locale.
    '/developer/contribute/olares-id/': '/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/': '/zh/developer/concepts/olares-id',
    '/developer/contribute/olares-id/contract/architecture': '/developer/concepts/olares-id',
    '/developer/contribute/olares-id/contract/contract-reputation': '/developer/concepts/reputation',
    '/developer/contribute/olares-id/contract/contract': '/developer/concepts/olares-id',
    '/developer/contribute/olares-id/contract/did/design': '/developer/concepts/did',
    '/developer/contribute/olares-id/contract/did/faq': '/developer/concepts/did',
    '/developer/contribute/olares-id/contract/did/official-taggers': '/developer/concepts/did',
    '/developer/contribute/olares-id/contract/did/release-history': '/developer/concepts/did',
    '/developer/contribute/olares-id/contract/manage/contract': '/developer/concepts/olares-id',
    '/developer/contribute/olares-id/contract/manage/environment': '/developer/concepts/olares-id',
    '/developer/contribute/olares-id/contract/manage/sdk': '/developer/concepts/olares-id',
    '/developer/contribute/olares-id/verifiable-credential/issuer': '/developer/concepts/vc',
    '/developer/contribute/olares-id/verifiable-credential/olares': '/developer/concepts/vc',
    '/developer/contribute/olares-id/verifiable-credential/overview': '/developer/concepts/vc',
    '/developer/contribute/olares-id/verifiable-credential/verifer': '/developer/concepts/vc',
    '/zh/developer/contribute/olares-id/contract/architecture': '/zh/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/contract/contract-reputation': '/zh/developer/concepts/reputation',
    '/zh/developer/contribute/olares-id/contract/contract': '/zh/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/contract/did/design': '/zh/developer/concepts/did',
    '/zh/developer/contribute/olares-id/contract/did/faq': '/zh/developer/concepts/did',
    '/zh/developer/contribute/olares-id/contract/did/official-taggers': '/zh/developer/concepts/did',
    '/zh/developer/contribute/olares-id/contract/did/release-history': '/zh/developer/concepts/did',
    '/zh/developer/contribute/olares-id/contract/manage/contract': '/zh/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/contract/manage/environment': '/zh/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/contract/manage/sdk': '/zh/developer/concepts/olares-id',
    '/zh/developer/contribute/olares-id/verifiable-credential/issuer': '/zh/developer/concepts/vc',
    '/zh/developer/contribute/olares-id/verifiable-credential/olares': '/zh/developer/concepts/vc',
    '/zh/developer/contribute/olares-id/verifiable-credential/overview': '/zh/developer/concepts/vc',
    '/zh/developer/contribute/olares-id/verifiable-credential/verifer': '/zh/developer/concepts/vc',

    // Removed: single-gpu/multi-gpu were noindex include-only fragments of gpu-resource → consolidated page
    '/manual/olares/settings/single-gpu': '/manual/olares/settings/gpu-resource',
    '/manual/olares/settings/multi-gpu': '/manual/olares/settings/gpu-resource',
    '/zh/manual/olares/settings/single-gpu': '/zh/manual/olares/settings/gpu-resource',
    '/zh/manual/olares/settings/multi-gpu': '/zh/manual/olares/settings/gpu-resource',

    // Removed: /one/ software-feature duplicates consolidated into /manual/ and /use-cases/
    // (hardware/device docs under /one/ are kept). See docs cleanup for SEO consolidation.
    '/one/files': '/manual/olares/files/',
    '/one/vault': '/manual/olares/vault/vault-items',
    '/one/market': '/manual/olares/market/market',
    '/one/dashboard': '/manual/olares/resources-usage',
    '/one/gpu': '/manual/olares/settings/gpu-resource',
    '/one/backup-restore': '/manual/olares/settings/backup',
    '/one/customize': '/manual/olares/settings/language-appearance',
    '/one/space': '/manual/space/manage-olares',
    '/one/windows': '/use-cases/windows',
    '/one/steam-stream': '/use-cases/steam-stream',
    '/one/steam-direct-play': '/use-cases/steam-direct-play',
    '/one/wise-download': '/manual/olares/wise/',
    '/manual/olares/wise/recommend': '/manual/olares/wise/',
    '/one/open-webui': '/use-cases/openwebui',
    '/one/comfyui': '/use-cases/comfyui',
    '/one/deerflow': '/use-cases/deerflow2',
    '/one/ace-step': '/use-cases/ace-music',
    '/one/create-users': '/manual/olares/settings/manage-team',
    '/one/config-app-access': '/manual/olares/settings/manage-entrance',
    '/zh/one/files': '/zh/manual/olares/files/',
    '/zh/one/vault': '/zh/manual/olares/vault/vault-items',
    '/zh/one/market': '/zh/manual/olares/market/market',
    '/zh/one/dashboard': '/zh/manual/olares/resources-usage',
    '/zh/one/gpu': '/zh/manual/olares/settings/gpu-resource',
    '/zh/one/backup-restore': '/zh/manual/olares/settings/backup',
    '/zh/one/customize': '/zh/manual/olares/settings/language-appearance',
    '/zh/one/space': '/zh/manual/space/manage-olares',
    '/zh/one/windows': '/zh/use-cases/windows',
    '/zh/one/steam-stream': '/zh/use-cases/steam-stream',
    '/zh/one/steam-direct-play': '/zh/use-cases/steam-direct-play',
    '/zh/one/wise-download': '/zh/manual/olares/wise/',
    '/zh/manual/olares/wise/recommend': '/zh/manual/olares/wise/',
    '/zh/one/open-webui': '/zh/use-cases/openwebui',
    '/zh/one/comfyui': '/zh/use-cases/comfyui',
    '/zh/one/deerflow': '/zh/use-cases/deerflow2',
    '/zh/one/ace-step': '/zh/use-cases/ace-music',
    '/zh/one/create-users': '/zh/manual/olares/settings/manage-team',
    '/zh/one/config-app-access': '/zh/manual/olares/settings/manage-entrance',

    // Refactor: terminal/SSH how-to moved from developer reference to Olares OS manual
    '/developer/reference/access-olares-terminal': '/manual/access-olares-terminal',
    '/zh/developer/reference/access-olares-terminal': '/zh/manual/access-olares-terminal',

    // Merge: create-account -> create-olares-id (single onboarding topic for first-time identity creation)
    '/manual/larepass/create-account': '/manual/get-started/create-olares-id',
    '/zh/manual/larepass/create-account': '/zh/manual/get-started/create-olares-id',

    // Merge: settings/integrations dissolved (content redistributed: cloud storage -> mount-cloud-storage, SMB -> mount-SMB, cookies -> wise/manage-cookies, Space -> space/)
    '/manual/olares/settings/integrations': '/manual/olares/files/mount-cloud-storage',
    '/zh/manual/olares/settings/integrations': '/zh/manual/olares/files/mount-cloud-storage',
    // Split: settings/my-olares dissolved (hardware -> one/hardware-settings, password/devices -> manual/password-and-devices)
    '/manual/olares/settings/my-olares': '/manual/password-and-devices',
    '/zh/manual/olares/settings/my-olares': '/zh/manual/password-and-devices',
    // Merge: settings/restore and space/backup-restore absorbed into settings/backup (single back up and restore page)
    '/manual/olares/settings/restore': '/manual/olares/settings/backup',
    '/zh/manual/olares/settings/restore': '/zh/manual/olares/settings/backup',
    '/manual/space/backup-restore': '/manual/olares/settings/backup',
    '/zh/manual/space/backup-restore': '/zh/manual/olares/settings/backup',
    // Merge: larepass/integrations -> settings/integrations (single integrations hub; cloud storage tasks live in mount-cloud-storage)
    '/manual/larepass/integrations': '/manual/olares/files/mount-cloud-storage',
    '/zh/manual/larepass/integrations': '/zh/manual/olares/files/mount-cloud-storage',
    // Merge: controlhub/configure-env-var -> settings/manage-app-env (Control Hub advanced editing absorbed)
    '/manual/olares/controlhub/configure-env-var': '/manual/olares/settings/manage-app-env',
    '/zh/manual/olares/controlhub/configure-env-var': '/zh/manual/olares/settings/manage-app-env',

    // Removed: the generic database-status guide is superseded by per-service middleware guides.
    '/manual/olares/controlhub/view-database-status': '/developer/develop/mw-overview',
    '/zh/manual/olares/controlhub/view-database-status': '/zh/developer/develop/mw-overview',

    // Removed: feature-hub index pages with no standalone content (task nav covers their topics)
    '/manual/olares/settings/': '/manual/olares/',
    '/zh/manual/olares/settings/': '/zh/manual/olares/',
    '/manual/best-practices/': '/manual/best-practices/activate-olares-using-cli',
    '/zh/manual/best-practices/': '/zh/manual/best-practices/activate-olares-using-cli',
}

// Temporary redirects (302): content is offline but the URL may be reused later.
// Once the page is restored at its original URL, remove the entry here.
// Once the move is confirmed permanent, promote the entry to `redirects` above.
export const temporaryRedirects = {
}
