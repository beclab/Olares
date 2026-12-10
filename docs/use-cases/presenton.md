---
connectionVersion: "1.12.7"
connectionLatestPath: /use-cases/presenton
outline: [2, 3]
description: Create a one-slide presentation in Presenton on Olares, check it against your brief, and export an editable PowerPoint file or a PDF.
head:
  - - meta
    - name: keywords
      content: "Olares, Presenton, self-hosted, presentations, PowerPoint, PDF, AI Router, MCP, Lares, Hermes Agent"
app_version: "0.0.13"
doc_version: "2.0"
doc_updated: "2026-12-04"
---

# Create an editable presentation with Presenton

Presenton turns a prompt or document into slides using the default chat model configured in Olares Router. In this example, you'll create a one-slide community garden announcement to edit in PowerPoint or share as a PDF.

## Prerequisites

- An amd64 Olares device running Olares 1.12.7 or later.
- A working chat model selected on Router's **Default models** page. Presenton uses it through `default-chat`. See [Get connection details from Router](./olares-router.md#get-connection-details-from-router).

## Install Presenton

1. Open Market and search for "Presenton".
   <!-- ![Presenton in Market](/images/manual/use-cases/presenton.png#bordered) -->
2. Click **Get**, then **Install**, and wait for installation to complete.

:::info First-time setup
Open Presenton from Launchpad and create an admin account with a password of at least eight characters. Then sign in with that account.
:::

## Create a slide from a brief

### Enter the brief and choose a template

1. On the Presenton dashboard, click **Create new Presentation**.
2. Choose a presentation mode.

   - **Standard**: Choose this when you want to pick a template before reviewing the outline. The garden example uses this mode.
   - **Smart**: Choose this when you want Presenton to design each slide's layout around your content.

3. In **Presentation brief**, describe what you want the slides to cover. For example:

   ```text
   Create one introductory slide for the Portland Library Community Garden.
   Volunteers meet on Saturdays at 9 AM. Maya Chen coordinates the group.
   The garden welcomes new volunteers. Use a short title and readable English text.
   ```

4. Open **Auto slides** and choose how many slides you want. Select a suggested count, or type a number in the field above the list and press Enter. For this short garden announcement, enter `1`.

   ![The community garden brief in Standard mode with the slide count set to 1](/images/manual/use-cases/presenton-slide-count.png#bordered)

5. Choose the language you want for your slides. This example uses **English**. Click the arrow in the lower-right corner of the brief to continue.
6. On **Select Template**, click a design that suits your topic to generate the outline. This example uses **Verdant**.

   ![The Select Template gallery with Verdant in the center of the second row](/images/manual/use-cases/presenton-select-template.png#bordered)

### Review the outline and generate the slide

1. Check the slide count and compare the outline with your brief. Click any text you want to edit.
2. Click **Continue** to generate your slides and open the editor.

   ![The community garden outline on the Outline Generation page with the Continue button below](/images/manual/use-cases/presenton-garden-outline.png#bordered)

## Edit and export the slide

1. Check that the slide matches your brief and the text fits. Double-click any text to edit it, then click outside the text box to finish.

   ![The volunteer announcement in edit mode with the Export button in the upper-right corner](/images/manual/use-cases/presenton-edit-slide-text.png#bordered)

2. Click **Export** in the upper-right corner. Choose **PPTX** to keep editing in PowerPoint or **PDF** to share a copy for reading.

## (Optional) Create a presentation with an AI assistant

In this example, you'll connect Lares to Presenton and ask it to create a presentation from a text file. Open the finished deck in Presenton to review and edit it.

### Prerequisites

- Presenton 0.0.10 or later and a Presenton administrator account.
- [Lares](./lares.md) set up on the same Olares device with a chat model that can use tools.

### Get the Presenton service address and API key

**Service address**

1. In Olares **Settings**, open **Applications** > **Presenton**.
2. Under **Entrances**, select **Presenton Agent API**.
3. Under **Endpoint settings**, click the copy icon next to **Endpoint** to copy the URL.

   ![The Endpoint URL and its copy icon highlighted on the mcp page in Olares Settings](/images/manual/use-cases/presenton-agent-entrance.png#bordered)

**API key**

1. In Presenton, go to **Settings** > **Admin**. Under **Manage access**, select **API keys**.
2. Under **Generate API key**, choose the account that will own the slides, enter a label such as `Lares`, and choose when the key expires. Click **Generate key**.
3. In the **API keys** list, click the copy icon next to the new key.

### Configure the MCP connection in Lares

1. Open Lares. Click **Settings** in the lower-left corner, select **MCP**, then click **Add server**.
2. Enter `presenton` in **Server name** and select **Streamable HTTP** for **Transport**.
3. In **MCP URL**, enter the **Presenton Agent API** endpoint with `/mcp` at the end. For example, if you copied `https://api.alice123.olares.com`, enter `https://api.alice123.olares.com/mcp`.
4. In **Headers**, paste the following JSON and replace `<your-presenton-api-key>` with the key you copied from Presenton. Keep the space after `Bearer`.

   ```json
   {"Authorization": "Bearer <your-presenton-api-key>"}
   ```

5. Click **Save**. The **MCP servers** list now includes `presenton`.
6. Start a new Lares chat and send the prompt below. If Lares asks for approval to run the Presenton tool, click **Allow once**. A reply listing templates such as **Verdant** confirms the connection.

   ```text
   List the built-in Presenton templates. Is Verdant available?
   ```

   ![Lares lists the built-in Presenton templates and confirms that Verdant is available](/images/manual/use-cases/presenton-lares-templates.png#bordered)

### Generate a slide from a text file

1. Save your source notes as a plain text file. If your source is a PDF, copy the relevant text into the file first. For this example, save the following as `garden-brief.txt`:

   ```text
   Portland Library Community Garden
   Coordinator: Maya Chen
   Volunteer meeting: every Saturday at 9 AM
   New volunteers are welcome.
   ```

2. In the same Lares chat, click **+** beside the message box, choose **File**, and attach the TXT file. Send this message with the attachment:

   ```text
   Upload the attached garden-brief.txt to Presenton. Keep the file path
   that Presenton returns so you can use it to generate the slide.
   ```

   Wait for Lares to confirm the upload and show the file path returned by Presenton.

   ![Lares confirms that garden-brief.txt was uploaded and shows the file path returned by Presenton](/images/manual/use-cases/presenton-lares-attachment.png#bordered)

3. Ask Lares to generate the slide from the uploaded file:

   ```text
   Create one English slide from the uploaded file using the Verdant template.
   Send me the editor link when the slide is ready.
   ```

4. Open the editor link from Lares. Check the slide against your TXT file, then [edit and export it](#edit-and-export-the-slide).

## Learn more

- [Presenton official documentation](https://docs.presenton.ai/): Create presentations with the Presenton API.
- [Lares](./lares.md): Manage Olares apps and run research tasks in chat.
- [Hermes Agent](./hermes.md): Set up Hermes on Olares and start your first conversation.
