---
outline: [2, 3]
description: Appsmith lets you assemble an internal tool from widgets. You can try an interactive page before connecting a database.
head:
  - - meta
    - name: keywords
      content: "Olares, Appsmith, widgets, dashboard"
app_version: "1.0.17"
doc_version: "1.0"
doc_updated: "2026-12-23"
---

# Build a page in Appsmith

Appsmith lets you assemble an internal tool from widgets. You can try an interactive page before connecting a database.

## Create an application

1. Install Appsmith from Market on Olares 1.12.6 or later. Open it from Launchpad and register the first account on this instance.
2. Open your workspace and create a blank application. Drag an input widget and a text widget onto the canvas.

## Connect the widgets

1. Check the input widget's name. If it is `Input1`, set the text widget's content to the expression below. Substitute your actual widget name.

   ```text
   {{Input1.text}}
   ```
2. Preview the page and type a project name. The text widget should update as you type.

## Learn more

- [Build your first Appsmith app](https://docs.appsmith.com/getting-started/tutorials/build-your-first-app)
