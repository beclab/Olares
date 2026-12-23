---
outline: [2, 3]
description: Jupyter Notebook gives you a personal Python workspace. Save notebooks under work/Home to open them from Olares Files.
head:
  - - meta
    - name: keywords
      content: "Olares, Jupyter Notebook, Python, kernel, GPU"
app_version: "1.0.6"
doc_version: "1.0"
doc_updated: "2026-12-22"
---

# Run a Python notebook in Jupyter Notebook

Jupyter Notebook gives you a personal Python workspace. Save notebooks under `work/Home` to open them from Olares Files.

## Choose a runtime

1. Install **Jupyter Notebook** from Market on Olares 1.12.7 or later. Select **CPU** for this example. For GPU workloads, choose **NVIDIA GPU** if your device meets the memory requirements shown in Market.
2. Open the app from Launchpad. In the file browser, go to `work/Home`. If you're already in `work`, open `Home`.

## Run and save a cell

1. Create a notebook with a Python kernel and name it `hello.ipynb`.
2. Enter `print(6 * 7)` in the first cell and press **Shift+Enter**. The output should be `42`.
3. Save the notebook. Open **Home** in Files and check for `hello.ipynb`.

## Learn more

- [Create and run Jupyter notebooks](https://jupyter-notebook.readthedocs.io/en/stable/notebook.html#creating-a-new-notebook-document)
- [Manage notebooks for multiple users with JupyterHub](jupyterhub.md)
