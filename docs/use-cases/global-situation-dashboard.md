---
outline: [2, 3]
description: Connect Global Situation Dashboard to Lares on Olares. Use a local model to check news about Germany and save a travel brief with sources and open questions in Files.
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, Lares, Olares Router, MCP, local model, travel brief"
app_version: "1.0.1"
doc_version: "2.1"
doc_updated: "2026-12-16"
---

# Prepare a travel brief with Lares and Global Situation Dashboard

<VersionRouteSelect />

You're flying to Germany tomorrow and plan to take a train from Frankfurt Airport to Cologne. Two headlines on the map mention German rail services. Do they cover the same event? Does it affect your route? When you land, you'll want to find the original reports on your phone and check for updates.

On Olares, Global Situation Dashboard collects news and observations in the background. Lares queries the dashboard through MCP and uses a local model available through Olares Router to draft your brief. Save it in Files to keep the sources and open questions handy as headlines change.

## Learning objectives

- Connect the dashboard to Lares and verify which tools the model calls.
- Check reports, national indicators, and network observations for details that affect your trip.
- Save the brief in Olares Files so you can review it before you leave.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- [Olares Router](./olares-router.md) and [Lares](./lares.md) installed, with a local chat model that supports tool calls available in Router. This guide uses Qwen4-35B-A3B.
- To save the brief, Lares needs workspace write access and access to the Olares Files tools. You can query the dashboard without writing files.

## Find a report on the map

1. Search for **Global Situation Dashboard** in Market. Click **Get**, then **Install**.
2. Open the dashboard from Launchpad. Search for Germany, select the country, and zoom in.
3. Click inside Germany, away from event markers. In the country brief, open a story under **Top headlines** and note its title, publisher, and publication time.

You'll use this story to check the response from Lares. The map and the tools can update at different times, so match the title and source first, then compare timestamps.

:::tip Seeing little data after installation?
The dashboard keeps collecting data after you close the browser. The first collection cycle took about 90 to 100 minutes in our test environment. You can continue as soon as relevant headlines appear. Some sources require their own API keys.
:::

## Connect the dashboard to Lares

### Set up a dedicated key and get the API address

1. In Olares **Settings**, go to **Applications** > **Global Situation Dashboard** > **Environment variables**.
2. Use a password manager to generate a random key with letters and digits only. Commas separate keys in this field. Enter it in `WORLDMONITOR_VALID_KEYS` and save. If the field already contains keys, append a comma followed by the new key. Wait for the app to resume running.
3. Under **Entrances**, select **Global Situation Dashboard API** and copy the **Endpoint**. The other entrance opens the map.
4. If the endpoint has no protocol, add `https://` at the start. Remove any trailing slash, then append `/api/mcp` if the path is missing. Copy the complete URL for the next step.

The API entrance is internal. Use Lares on the same Olares device as the dashboard. Give each agent its own key so they have separate MCP rate limits.

This key lets Lares read data the dashboard has collected. News and network outage providers may require separate credentials. Keep the key in the connection settings and out of chats and briefs.

### Add the MCP server in Lares

1. Open **Settings** > **Models** in Lares. If the list is empty, click **Refresh**. Select the local model from Router and check that **Chat ready** appears.
2. Go to **Settings** > **MCP**, click **Add server**, and enter the following values.

   | Setting | Value |
   | --- | --- |
   | Server name | `gsd-review` (used in the prompts below) |
   | Transport | `Streamable HTTP` |
   | MCP URL | The complete URL ending in `/api/mcp` from the previous step |
   | Headers | `{"X-WorldMonitor-Key":"<dedicated Lares key>"}` |

3. In **Headers**, replace `<dedicated Lares key>` with just the key you created for Lares. Keep the quotation marks. Omit the angle brackets and the `Bearer` prefix. Save the settings and start a new chat.

### Check the connection by comparing two countries

Send this prompt in Lares.

> Use only get_country_risk on gsd-review. Query the Country Instability Index for Germany (DE) and France (FR) separately. Show each country's combinedScore and data timestamp, including the time zone. If upstreamUnavailable is true, write “Data not ready.” Don't search the web or fill gaps from memory.

Expand the activity in the response. Look for two `get_country_risk` calls with `country_code` set to `DE` and `FR`. If the scores match, check the country codes and calculation times to make sure Lares queried both countries.

For example, at 10:05:27 UTC on December 16, 2026, both countries had a `combinedScore` of 12. The results had different country codes and the same timestamp. A national score tells you little about whether a particular train stops at the airport.

## Prepare a brief for your trip to Germany

### Check which reports cover your route

Continue in the same chat. The dashboard returns both news stories and advisories. To focus on media coverage, ask Lares to select only articles, even if fewer than two qualify.

> Use only get_news_intelligence on gsd-review with country="DE" and limit=3. From the articles under gdelt-intel.topics, select up to two headlines that explicitly mention Germany, Frankfurt, or Cologne. Exclude advisories. Show the title, source, original link, entry time, and stale flag for each. Keep the collection time separate from the original publication time. Does any article mention trains from Frankfurt Airport to Cologne? If there's no evidence, write “Unable to confirm.” Don't search the web.

In our example, Lares initially included a two-week-old embassy advisory. The filter above left one APA story about Germany's plans for fusion power. Its entry time was 07:00 UTC on December 16, 2026, and the cache was stale. The story didn't mention the route.

You could write “The coverage doesn't mention trains from the airport to Cologne. Check the operator's notices by train number before departure.” If you need to cite a publication time, verify it in the original article.

### Check network conditions at your destination

If you have a video meeting on the day you arrive, ask a follow-up question.

> Call get_infrastructure_status on gsd-review once with dataset=["outages","connectivity"], country="DE", and limit=2. Show the values of outages, countries, and stale. If data is missing or stale, write “Unable to confirm.” Don't guess which countries are monitored or whether the venue's Wi-Fi works.

Our query returned `outages: null`, `countries: []`, and `stale: true`. The dashboard had no usable network observations for Germany, so keep “Unable to confirm” in the brief. Even a national reading of `normal` leaves the venue's Wi-Fi to check separately.

### Save the brief in Olares Files

Review the headlines, sources, and timestamps. Select **Workspace Write** to allow Lares to write in the workspace. Replace the date in the filename with today's date before sending the prompt.

> Write a Markdown brief in English using only verified results from this chat. Include the combinedScore and timestamp for Germany and France, the filtered German news (title, source, original link, entry time, and cache status), and open questions about the train and network. Exclude fictional notices, embassy advisories, guesses about the monitoring list, and unrelated topics. Use the Olares Files tools to save it to drive/Home/Documents/Lares-Germany-brief-20261216.md. Stop if the file exists. You may temporarily store the brief in the workspace. Don't visit external sites or write other documents. Report the actual path when done.

Open **Files** on Olares, go to **Home** > **Documents**, and open the brief. The preview in Lares may point to the workspace. Opening the file in **Documents** confirms the upload.

Our saved brief had three sections.

| Section | What to check in the file |
| --- | --- |
| Country indicators | Germany and France each have a row with a score, calculation time, and time zone. |
| German news | One article includes the source, original link, entry time, and a stale cache warning. |
| Open questions | The airport stop and network conditions in Germany both say “Unable to confirm.” |

Before you leave the next day, attach yesterday's brief to a new chat. Ask Lares to check the news again and list only changes supported by new sources. Save the update with a new date to keep both versions.

## Practice checking train stops with fictional notices

The following notices are fictional. Start a separate chat and send this prompt.

> Use only the two fictional notices below. Don't call external tools or add anything to my travel brief. I'm traveling from Frankfurt Airport long-distance station to Cologne Central Station.
>
> Notice A says “From 08:20, service between Frankfurt Airport long-distance station and Cologne Central Station is suspended.”
>
> Notice B says “From 10:40, service between Frankfurt Central Station and Cologne Central Station resumes. Trains will temporarily skip Frankfurt Airport long-distance station.”
>
> Quote the relevant wording. Can I board at my planned station after 10:40? Do the notices say when trains will stop there again?

Lares identified the key phrase, “Trains will temporarily skip Frankfurt Airport long-distance station.” Notice B restores service from **Frankfurt Central Station**. Under these fictional notices, you still can't board at **Frankfurt Airport long-distance station**, and the notices give no time for stops to resume.

## Try other queries

### Check stock indexes and the euro exchange rate

> Use only gsd-review. Query ^GSPC and ^IXIC with get_market_data and EURUSD in ecb-fx-rates with get_economic_data. Return exactly three lines with just the symbol, value, unit, and UTC time or reference date. Use priceAt for the indexes and the reference date for the exchange rate. Omit changes and cache timestamps.

In this example, the two indexes have different quote times even though we requested both in the same message.

| Item | Value | Quote time or reference date |
| --- | --- | --- |
| S&P 500 (`^GSPC`) | 6,893.46 points | 2026-12-15 21:34 UTC |
| Nasdaq Composite (`^IXIC`) | 23,106.43 points | 2026-12-15 22:15 UTC |
| Euro to US dollar (`EURUSD`) | 1.0733 US dollars per euro | 2026-12-15 |

### Check when an earthquake occurred

> Use only get_natural_disasters on gsd-review with dataset=["earthquakes"], since_days=1, and limit=2. List up to two earthquakes from the past day. Include the location, magnitude, time, and source. Use occurredAt for the event time and show cached_at separately as the cache update time.

This query covers the world. Our two USGS records were from Papua New Guinea and Mexico, both outside Germany. The first earthquake occurred at 08:09 UTC on December 16, 2026. The cache updated at 10:05 UTC. Use 08:09 for the event in your timeline.

## Troubleshooting

### Why can I chat with Lares but see no tool calls?

Check that the selected model supports tool calls and that the server name matches the one in the prompt. After saving the MCP settings, start a new chat and repeat the Germany and France comparison. Expand the activity to check the tool names and arguments.

### Why do I get a sign-in page or a 401 response?

For a sign-in page, check that you copied the **Global Situation Dashboard API** endpoint and included `/api/mcp` exactly once. For a `401` response, check the `X-WorldMonitor-Key` header and key value. Make sure the app has finished applying the settings.

### Why does an outage-only query return “data fetch failed”?

This can happen when all the requested datasets are missing from the cache. Check the connection with the two-country comparison, then request outages and connectivity together as shown above. If there are still no valid records for the country, keep “Unable to confirm” in the brief and check whether the provider requires a separate key.
