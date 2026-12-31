---
outline: [2, 3]
description: 在 Olares 上为 Frigate NVR 添加一路 RTSP 摄像头，查看实时画面，了解配置和录像的存储位置。
head:
  - - meta
    - name: keywords
      content: "Olares, Frigate NVR, 网络摄像头, RTSP, 实时预览"
app_version: "1.0.15"
doc_version: "1.1"
doc_updated: "2026-12-22"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/frigate.md)为准。
:::

# 将网络摄像头接入 Frigate NVR

Frigate NVR 可以显示网络摄像头的实时画面。确认视频流可用后，再按需配置检测和录像。

## 添加 RTSP 视频流

从摄像头设置或厂商文档中获取 RTSP 地址，准备一个有权查看视频流的摄像头账号。

1. 在 Olares 1.12.6 或更高版本的应用市场安装 **Frigate NVR**，从启动台打开应用。
2. 打开[配置编辑器](https://docs.frigate.video/configuration/config/)。首次配置时，可以用下方示例替换样例配置。如果已经接入其他摄像头，只在现有的 `cameras` 下添加 `porch` 及其子项。
3. 将示例地址替换为摄像头的完整 RTSP 地址，保留视频流路径。如果地址中包含账号和密码，请勿分享配置内容。

   ```yaml
   mqtt:
     enabled: false
   cameras:
     porch:
       ffmpeg:
         inputs:
           - path: "rtsp://camera-host:554/stream"
             roles:
               - detect
       detect:
         enabled: false
   ```

## 查看实时画面

1. 保存配置并重启 Frigate。
2. 打开 **Live**，选择 `porch`，查看实时画面。如果没有画面，请检查 Olares 能否访问摄像头，以及视频流路径是否正确。

示例使用 `detect` 视频流预览画面，物体检测已关闭。要保存视频，还需单独开启录像。应用内的 `/config` 存放配置，`/media/frigate` 存放媒体文件。

## 了解更多

- [在 Frigate 中设置录像和保留时间](https://docs.frigate.video/configuration/record/)
