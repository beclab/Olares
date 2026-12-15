---
outline: [2, 3]
description: Use Global Situation Dashboard on Olares to compare reports about a country, check publication times, and interpret the Instability Index when coverage is limited.
head:
  - - meta
    - name: keywords
      content: "Olares, Global Situation Dashboard, World Monitor, productivity, country brief, news map, Instability Index"
app_version: "1.0.0"
doc_version: "1.0"
doc_updated: "2026-12-16"
---

# Review a country's news with Global Situation Dashboard

<VersionRouteSelect />

When several headlines describe the same event, it can be hard to tell what changed. Global Situation Dashboard brings public news feeds and country indicators together on a map. On Olares, you can open a country brief, follow the headlines to their sources, and compare the reports with a score for the country as a whole.

## Learning objectives

- Open a country brief from the map.
- Compare two reports and identify what the later one adds.
- Distinguish the national Instability Index from a report about a local event.

## Prerequisites

- An AMD64 device running Olares 1.12.7 or later.
- [Olares Router](./olares-router.md) installed on the device.

## Install Global Situation Dashboard

1. Open Market and search for "Global Situation Dashboard".
2. Click **Get**, then **Install**. Leave the optional API keys blank for this walkthrough.
3. When installation finishes, open Global Situation Dashboard from Launchpad.

The map can appear before the first collection cycle finishes. You can start as soon as headlines appear for the country you want to review. A full cycle can take around an hour and a half, depending on how quickly external services respond.

## Compare reports about Japan

1. Zoom in on Japan and click the land area away from event markers. Check that the country brief shows Japan. You can select another country the same way.
2. Under **Top News**, find two headlines about the same event. Check the publisher and publication time under each headline.
3. Open each headline to read the original report. Compare when the event happened with when each article was published. Two publishers may have picked up the same wire report.
4. Note the most recent detail you can trace to a source. For example, if the first report announces a rail suspension, check whether the later one confirms that trains have resumed or only gives an expected time. Keep the source link with your note.

## Read the score alongside the reports

In the same brief, find **Instability Index**. The score runs from 0 to 100 and summarizes conditions across the country. A local disruption can affect one train line without noticeably changing the national score. Use the dated report to describe the disruption and the index to give country-level context.

If the score is missing, leave it out of your note. A missing value does not mean zero. If only one report is available, keep its publication time and check back for updates.

## Check missing data

If the brief has no headlines, open another country. If other countries have news, return to Japan later. If several briefs are empty, allow the first collection cycle to finish and try again. External services can temporarily stop responding or limit requests.

A country can have an Instability Index and still be absent from the resilience ranking. The ranking requires at least 65% data coverage and sufficient confidence. Some data sources require separate provider keys. Adding a key for one source cannot fill gaps in the others.
