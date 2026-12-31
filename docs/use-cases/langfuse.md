---
outline: [2, 3]
description: Connect the Langfuse Python SDK to your Olares instance and send a test trace using project keys and the internal endpoint.
head:
  - - meta
    - name: keywords
      content: "Olares, Langfuse, Python SDK, LLM tracing, OpenTelemetry"
app_version: "1.0.17"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Send a test trace to Langfuse

Langfuse records how your application handles a request. You can test the connection with a Python script before sending any model inputs or outputs.

:::tip Upgrading an existing installation
Back up your data before [upgrading from v3 to v4](https://langfuse.com/self-hosting/upgrade/upgrade-guides/upgrade-v3-to-v4). For Olares package 1.0.17, allow free space equal to 110% of your MinIO data size plus 512 MiB.
:::

## Connect your project

1. Install **Langfuse** from Market on Olares 1.12.7 or later. Open it from Launchpad, create an account, and set up an organization and project.
2. In project settings, create an API key pair. Save the public and secret keys together.
3. In Olares **Settings** > **Applications** > **Langfuse**, open the entrance and copy its HTTPS **Endpoint**.
4. On your development computer, enable [LarePass VPN](../manual/larepass/private-network.md). In your Python project's environment, set these variables.

   | Variable | Value |
   |:---|:---|
   | `LANGFUSE_BASE_URL` | The HTTPS endpoint without an API path |
   | `LANGFUSE_PUBLIC_KEY` | Project public key |
   | `LANGFUSE_SECRET_KEY` | Project secret key |

## Send a trace

Install the [Python SDK](https://langfuse.com/docs/observability/sdk/instrumentation) with `python -m pip install "langfuse>=4,<5"`. Run this script in the same environment.

```python
from langfuse import get_client

client = get_client()
with client.start_as_current_observation(as_type="span", name="olares-test"):
    print("Sending a test trace")
client.flush()
```

Open **Tracing** in the project and look for `olares-test`. If it's missing, check that both keys belong to this project and the base URL points to Olares.

## Learn more

- [Trace model calls with Langfuse](https://langfuse.com/docs/observability/get-started#ingest-your-first-trace)
