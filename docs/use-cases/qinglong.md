---
outline: [2, 3]
description: Qinglong runs scripts inside its Olares app environment. A small script that prints the current time helps you check the schedule and logs.
head:
  - - meta
    - name: keywords
      content: "Olares, Qinglong, cron, JavaScript, task logs"
app_version: "0.0.16"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Schedule a script with Qinglong

Qinglong runs scripts inside its Olares app environment. A small script that prints the current time helps you check the schedule and logs.

## Save a script

1. Install Qinglong from Market on Olares 1.12.6 or later. Open the panel from Launchpad and set up your administrator login.
2. In the panel's script editor, create `clock.js` in the root of the scripts directory. Save the following line.

   ```js
   console.log(new Date().toISOString())
   ```

## Schedule and run the task

1. Create a scheduled task. Give it a name, enter `task clock.js` as the command, and use `0 9 * * *` to run daily at 09:00 in the panel's time zone.
2. Save the task and run it manually. Open its log to see the UTC timestamp. Disable the schedule when you no longer need it.

## Learn more

- [Create and manage a Qinglong task](https://qinglong.online/en/guide/getting-started/first-task)
