---
outline: [2, 3]
description: Build a shared issue triage workflow in Sim on Olares, inspect its output, and invite a teammate to edit the rules.
head:
  - - meta
    - name: keywords
      content: "Olares, Sim, visual workflows, issue triage, execution history, team collaboration"
app_version: "0.1.6"
doc_version: "1.0"
doc_updated: "2026-12-10"
---

# Triage issues with your team in Sim

When a team shares an issue queue, it helps to agree on which reports need attention first. In Sim, you can put that rule on a workflow canvas, try it with sample issues, and let a teammate refine it. This example uses a JavaScript block that runs locally and requires no model or API key.

## Learning objectives

- Turn an issue title and a customer-impact flag into a priority.
- Compare two runs and locate the block that assigned each priority.
- Invite a teammate with the access they need.
- Publish the rule as an MCP tool and check whether Lares can reach it.
- Bring a report from Olares Files into the shared workspace.

## Build the triage rule

Use Sim on Olares 1.12.7 or later. Open the installed app from Launchpad and sign in to Sim, or create a Sim account if this is your first visit.

1. In your Sim workspace, create a workflow named **Issue triage**.
2. Select the **Start** block. Under **Inputs**, add a string named `title` and a boolean named `affectsCustomers`. Keep these names exactly as written so the next block can read them.
3. Add a **Function** block to the canvas. Connect the output of **Start** to the input of **Function**.
4. Select **JavaScript** in the Function block and enter the following code. The expressions in angle brackets refer to the two Start inputs.

   ```javascript
   return {
     title: <start.title>,
     priority: <start.affectsCustomers> ? "urgent" : "normal"
   }
   ```

## Run the workflow and inspect a decision

1. Click **Run**. Enter `Checkout fails` as the title, set `affectsCustomers` to true, and submit the form.
2. Open **Logs** in the workspace and select the latest **Issue triage** run. In **Log Details**, open **Trace** and select the Function step. Its result contains the issue title and the priority `urgent`.
3. Run the workflow again with `Update the help page` and set `affectsCustomers` to false. Open the new run to see the priority change to `normal`. If it does not appear immediately, refresh the log list.

If a run produces an unexpected priority, inspect the Start output in its trace. The value of `affectsCustomers` tells you whether to change the submitted input or the rule in the Function block.

## Invite a teammate to refine the rule

To send invitations by email, configure SMTP for your Olares account. The recipient also needs access to the private Sim entrance on Olares.

1. As a workspace admin, open **Invite teammates** in the workspace header and enter your teammate’s email address.
2. Choose **Write** so they can edit the rule with you. Choose **Read** for someone who only needs to review the workflow, or **Admin** if they will also manage membership. Send the invitation.
3. Ask your teammate to open the email link. If it leads to the Sim sign-in page, they should sign in with the invited email address, or create a Sim account with that address first. If the workspace does not open after sign-in, open the invitation link again and accept it.
4. Open **Issue triage** together. A teammate with write access can change the priority labels in the Function block. Run the workflow again to see the revised result in the log.

## Publish the workflow for an MCP client

Sim can expose a deployed workflow through the Model Context Protocol (MCP). The client sends the title and customer impact, and Sim runs the same priority rule you tested in the editor.

The Olares chart provides two entrances. Open the private **Sim** entrance to edit workflows. Use the separate **Sim Workflow MCP** entrance to connect Lares. This internal entrance accepts workflow MCP requests with a Sim API key.

### Publish the triage rule as a tool

1. As a Sim workspace admin, open **Issue triage**. Under **Start** > **Inputs**, give `affectsCustomers` a description such as “True when customers currently experience the issue.” The description helps Lares choose a value.
2. Run the workflow once, then open **Deploy** > **General** and click **Deploy**. Sim publishes a snapshot. After editing the rule or its inputs, return here and click **Update** for callers to use the changes.
3. In Sim **Settings** > **MCP Servers**, click **Add**. Name the server `team_triage`, choose **Access → Private**, and click **Add Server**. Open **Details** and copy the server URL. Keep its path, including the server ID that follows `/api/mcp/serve/`.
4. Return to **Issue triage** > **Deploy** > **MCP**. Name the tool `triage_issue` and describe it as “Assign a priority to a reported issue using the team's current rule.” Check that the parameters include `title` and `affectsCustomers`, select `team_triage`, and click **Save Tool**.
5. Open **Deploy** > **API** > **Generate API Key** and create a Sim key with access to this workflow. Use this key in the MCP client.

### Check access from Lares

In Olares **Settings** > **Applications** > **Sim**, select **Sim Workflow MCP** and copy its **Endpoint**. Append the path from Sim’s server details to this endpoint. The resulting URL has the form `https://<mcp-entrance-host>/api/mcp/serve/<server-id>`. Configure a tool-capable model as described in [Get started with Lares](lares.md).

1. In Lares, open **Settings** > **MCP** > **Add server**. Enter `team_triage` as the server name, choose **Streamable HTTP**, and paste the combined URL into **MCP URL**.
2. In **Headers**, enter the following JSON, replacing the placeholder with the Sim key. Click **Save** and check that Lares lists `triage_issue` among the tools. If it is missing, stop here. An enabled server entry confirms only that Lares accepted the configuration.

   ```json
   {"X-API-Key": "<your-sim-api-key>"}
   ```

3. Open a new Lares chat and ask: “Customers cannot finish checkout. Use the triage_issue tool with the title Checkout fails. Tell me the priority it returns.” If Lares asks to run the tool, review its arguments and approve the call.
4. In Sim **Logs**, open the new **Issue triage** run. Compare the Start inputs and Function result with the tool call in Lares. A matching run confirms that Lares used the deployed rule. If the tool appears but uses an older rule, check the active deployment in Sim.

Use a distinctive issue title so you can find the corresponding run. In **Logs**, look for the **MCP** trigger, a completed run, and the same title and priority returned in Lares. If the same title appears twice, open both traces and compare their execution IDs and step times. Also check whether another Lares chat submitted the same title. Use a fresh title for each test run.

If you reach an Olares sign-in page, check that the hostname belongs to **Sim Workflow MCP**. A 401 on the workflow endpoint calls for checking the key. A 404 at the root of the MCP entrance is expected. Use the complete workflow server path.

## Bring a report from Olares Files into the workspace

If the issue has a supporting report, keep it alongside the workflow so teammates can refer to the same file.

1. In **Olares Files**, download the report to your device.
2. Open **Files** in the Sim workspace, upload the downloaded file, and check its name and size in the workspace. This creates a separate copy. If the original changes, upload the revised report to Sim.
3. Use a workspace file for a large report that teammates only need to keep or review. If a workflow needs the report as an execution attachment, or you want to import it as a knowledge document, keep each file at **100 MiB or less**. Split a larger document into meaningful sections before importing it. Workspace Files accepts files larger than that limit.

The example triage rule reads only its two Start inputs. Storing a report in the workspace makes it available to teammates; to use its contents in a decision, extend the workflow with a file input and a processing step.
