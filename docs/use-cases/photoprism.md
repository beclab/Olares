---
outline: [2, 3]
description: Index photos from Home/Pictures in PhotoPrism on Olares and find a test photo without importing a second copy.
head:
  - - meta
    - name: keywords
      content: "Olares, PhotoPrism, photo library, indexing"
app_version: "1.0.23"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

# Index Olares photos in PhotoPrism

PhotoPrism sees `Home/Pictures` in Olares Files as `/photoprism/originals/Pictures`. You can browse these photos in PhotoPrism without copying them into a second library.

## Set up PhotoPrism and add a test photo

1. Install **PhotoPrism** from Market on Olares 1.12.7 or later. Set `PHOTOPRISM_ADMIN_USERNAME` and `PHOTOPRISM_ADMIN_PASSWORD`.
2. In Olares Files, put a JPEG with a recognizable filename in `Home/Pictures`.
3. Open PhotoPrism from Launchpad and sign in with the administrator credentials you set during installation.

## Index the Pictures folder

1. Open **Library** > **Index**. Select the `Pictures` folder under originals to limit the scan to that folder.
2. Click **Start**. Leave the originals in place. The [indexer](https://docs.photoprism.app/user-guide/library/originals/) reads them directly.
3. When indexing finishes, open **Search** and find the photo. Check its filename in the photo details.

If you add more photos in Files and they don't appear, run the index again. Changes to the original files in this folder affect the same files in Olares.

## Learn more

- [Find photos with PhotoPrism search filters](https://docs.photoprism.app/user-guide/search/filters/#filter-reference)
