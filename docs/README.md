# Olares documentation

Welcome to the source repository for the official Olares documentation!

This directory includes the source files for the Olares documentation website, instructions for setting up the project locally, Markdown references, and style guides to ensure consistency and quality across all documentation.

## Quick links

* **Published documentation site**: https://www.olares.com/docs/manual/overview
* **Olares official website**: https://www.olares.com
* **Olares project on GitHub**: https://github.com/beclab/Olares

## Getting started with Olares documentation

We welcome community contributions! Follow these steps to preview, develop, and build the documentation locally.

### Install dependencies

First, ensure you have [Node.js](https://nodejs.org/) installed (LTS version recommended). Then, run the following command in the project's root directory to install the required dependencies:

```bash
npm install
````

### Start the development server

Start the local development server with hot-reloading. This allows you to see your changes live in the browser as you edit the source files.

```bash
npm run dev
```

Once running, open your browser and navigate to `http://localhost:5173/` to see the local preview.

### Build the site locally

To generate a production-ready build for final review or debugging, run:

```bash
npm run build
```

This command will build the static site into the `dist` directory.

### Document share previews

Production builds automatically generate a separate share image for each page.
Images are included in `.vitepress/dist/og/` and deployed with the site.
See [share image configuration](.vitepress/og/README.md) for the template,
font licenses, preview URLs, and optional `ogTitle` frontmatter.

## AI documentation indexes

The curated `llms.txt` files live in `public/` and are copied unchanged by
VitePress. With the production base `/docs/`, they are published at:

- `/docs/llms.txt`: English documentation entry point, including shared Olares OS guides.
- `/docs/one/llms.txt`: English Olares One hardware and device workflows.
- `/docs/zh/llms.txt`: Chinese documentation entry point.
- `/docs/zh/one/llms.txt`: Chinese Olares One hardware and device workflows.

Keep the English and Chinese indexes aligned. When renaming or retiring a linked
page, update these files as well. Link to canonical, indexable pages rather than
redirects or reusable fragments. General OS and application guides belong in the
shared index; the One index links back to them. Keep specifications and version
requirements in the source guides instead of duplicating them in these indexes.
The indexes currently link to HTML pages; they do not publish Markdown copies or
a combined `llms-full.txt`.

## Versioning and branching strategy

To manage documentation for different product versions effectively, we use the following branching strategy:

* **`main` branch**:
  This branch contains the latest documentation for the **next, in-development version** of Olares. All documentation for new features should be submitted here.

* **`release-{version}` branch**:
  These branches hold the documentation for **recent, stable versions**. For example, the `release-1.11` branch corresponds to the `Olares 1.11` documentation. Fixes or clarifications for a specific stable version should be submitted to its corresponding release branch.

Creating a PR to a corresponding branch will automatically trigger the documentation build for that version.

## Style guide

To ensure clarity, accuracy, and a consistent tone, please read our **[Content and style guide](https://github.com/beclab/Olares/wiki/General-style-reference)** before contributing.