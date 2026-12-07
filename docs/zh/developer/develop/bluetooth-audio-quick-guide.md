---
outline: [2, 4]
description: 快速理解 Olares 容器蓝牙音频中的 BlueZ、PipeWire、WirePlumber、PulseAudio、broker、授权和数据流。
head:
  - - meta
    - name: keywords
      content: Olares, Bluetooth, BlueZ, PipeWire, WirePlumber, PulseAudio, audio broker, audio.capture, audio.playback
---

# Olares 蓝牙音频快速理解指南

## 1. 阅读目标

本文面向第一次接触 Olares 蓝牙音频实现的开发者。读完后应该能回答：

1. BlueZ、PipeWire、WirePlumber、PulseAudio 分别负责什么；
2. 为什么宿主机显示使用 PipeWire，应用却使用 `PULSE_SERVER`；
3. 为什么耳机连接前没有 `device.audio`，但 Pod 可以提前准备好；
4. 从应用配对耳机到录音、播放，控制和音频数据经过哪些组件；
5. `device.bluetooth`、permission、`BluetoothSession` 和动态 `device.audio` 是什么关系；
6. 出现“已连接但没有 source/sink”时应该检查哪一层。

本文只讨论：

```text
audio.capture
audio.playback
```

不讨论 gamepad、OBEX 文件传输和普通 USB/PCI 声卡的 `/dev/snd/*` 直通。

## 2. 先建立一张全景图

```mermaid
flowchart LR
    subgraph APPPOD[应用 Pod]
        APP[业务容器]
        BZP[bluez-dbus-proxy<br/>BlueZ 控制代理]
        AP[bluetooth-audio-proxy<br/>Pod 本地 PulseAudio]
        PSOCK([PULSE_SERVER<br/>/run/olares-audio/pulse/native])
        APP -->|D-Bus: 搜索/配对/连接| BZP
        APP -->|Pulse 协议: 录音/播放| PSOCK
        PSOCK <--> AP
    end

    subgraph HOST[宿主机]
        BT[蓝牙适配器 hci0]
        BLUEZ[bluetoothd / BlueZ]
        PW[PipeWire 或 native PulseAudio]
        WP[WirePlumber<br/>仅 PipeWire 方案]
        BROKER[olares-audio-broker]
        BT <--> BLUEZ
        BLUEZ <--> PW
        WP --> PW
        BROKER <--> PW
    end

    subgraph CONTROL[Kubernetes 控制面]
        ATT[Application.attachments]
        SESSION[BluetoothSession]
        INV[Node device inventory]
        AS[app-service]
        ATT --> AS
        SESSION <--> AS
        INV --> AS
    end

    BZP <--> BLUEZ
    BZP -->|session event| AS
    BROKER -->|endpoints.json| INV
    AP <-->|受授权的 PCM 流| BROKER
    BROKER -->|校验 Pod token| AS
```

最短理解是：

- BlueZ 负责“蓝牙控制”；
- PipeWire/PulseAudio 负责“宿主机音频”；
- `olares-audio-broker` 负责“把宿主音频能力收窄成经过授权的 PCM 流”；
- `bluetooth-audio-proxy` 负责“把这些流重新包装成应用熟悉的 Pulse source/sink”；
- app-service 负责“决定当前 Pod 能使用哪个耳机的哪个方向”。

## 3. 蓝牙音频基础知识

### 3.1 Adapter、Peripheral 和 Profile

蓝牙适配器与蓝牙外设是两类不同对象：

| 概念 | 示例 | 含义 |
| --- | --- | --- |
| Adapter | `hci0` | 机器上的蓝牙控制器，负责扫描、配对和连接 |
| Peripheral | `93:BD:9A:61:CD:DD` | 耳机、音箱等远端蓝牙设备 |
| Profile | A2DP、HFP、HSP | 双方协商出的具体使用方式 |

`device.bluetooth` 表示可分配给应用的 adapter。耳机在连接后才成为这个 adapter 下的 peripheral，并进一步产生音频能力。

### 3.2 A2DP、HFP 和 HSP

| Profile | 常见用途 | 播放 | 录音 | 特点 |
| --- | --- | --- | --- | --- |
| A2DP | 听音乐 | 是 | 否 | 播放质量较高，不能提供麦克风 |
| HFP/HSP | 通话、耳机麦克风 | 是 | 是 | 双向音频，通常质量低于 A2DP |

因此，“蓝牙耳机已连接”不等于“一定能录音”。只有协商出的 profile 提供 capture 方向，平台才会发布 `audio.capture` 能力。

在实际系统中，切换到 HFP/HSP 后，PipeWire/PulseAudio 中常见的 profile 名称包括：

```text
headset-head-unit
headset_head_unit
handsfree_head_unit
```

### 3.3 蓝牙音频通常不是 `/dev/snd/*` 直通

USB 声卡通常由 ALSA 暴露为 `/dev/snd/*`，容器可以通过设备节点直通使用。

蓝牙耳机不同。蓝牙数据先由 BlueZ 管理，再由 PipeWire/PulseAudio 根据 profile 创建逻辑 source/sink。应用面对的通常是音频服务对象，而不是属于耳机的固定 `/dev/snd/*` 节点。

```mermaid
flowchart LR
    USB[USB 声卡] --> ALSA[/dev/snd/*] --> USBAPP[应用]
    BTHEADSET[蓝牙耳机] --> BLUEZ[BlueZ transport] --> AUDIOSERVER[PipeWire/PulseAudio source/sink] --> BTAPP[应用]
```

## 4. 后端、PipeWire、WirePlumber、PulseAudio 的关系

### 4.1 各组件职责

| 组件 | 所在层 | 职责 | 它不负责什么 |
| --- | --- | --- | --- |
| BlueZ / `bluetoothd` | 蓝牙控制与协议 | 扫描、配对、连接、管理 adapter/device/profile/transport | 不给普通应用提供通用的录音播放 API |
| PipeWire | 媒体数据平面 | 管理音频节点、端口和 PCM 流 | 自身不负责全部路由策略 |
| WirePlumber | PipeWire 会话管理器 | 选择 profile、创建/连接节点、执行路由策略 | 不直接替代 PipeWire 传输 PCM |
| PulseAudio | 音频服务器或协议 | 提供 source、sink、stream 和 Pulse 客户端协议 | 不管理蓝牙配对 |
| `pipewire-pulse` | 兼容服务 | 让 Pulse 客户端使用 PipeWire 后端 | 它不是第二套独立硬件后端 |
| ALSA | Linux 内核音频接口 | 驱动本地声卡并提供底层 PCM | 在本设计中不是容器访问蓝牙耳机的接口 |

### 4.2 两种受支持的宿主机组合

#### 组合一：PipeWire + WirePlumber

```mermaid
flowchart LR
    BLUEZ[BlueZ] --> PW[PipeWire]
    WP[WirePlumber] -->|profile/route policy| PW
    PWP[pipewire-pulse] -->|Pulse compatibility| PW
    CLIENT[pactl / parec / pacat] -->|Pulse protocol| PWP
```

此时：

- 真正处理音频图和 PCM 的后端是 PipeWire；
- WirePlumber 决定蓝牙 profile 和路由；
- `pipewire-pulse` 让 `pactl`、`parec`、`pacat` 等 Pulse 客户端继续工作；
- `pactl info` 常显示 `PulseAudio (on PipeWire ...)`。

#### 组合二：原生 PulseAudio + 蓝牙模块

```mermaid
flowchart LR
    BLUEZ[BlueZ] --> PA[PulseAudio + Bluetooth modules]
    CLIENT[pactl / parec / pacat] -->|Pulse protocol| PA
```

此时 PulseAudio 自己就是宿主音频后端，不存在 PipeWire/WirePlumber。

### 4.3 为什么 backend 是 PipeWire，应用仍使用 Pulse

这是当前设计最容易误解的地方。

```mermaid
flowchart LR
    APP[应用] -->|Pulse protocol| PODPA[Pod-local PulseAudio]
    PODPA -->|PCM over broker stream| BROKER[host broker]
    BROKER -->|parec/pacat, Pulse protocol| PWP[host pipewire-pulse]
    PWP --> PW[host PipeWire]
    PW --> HEADSET[蓝牙耳机]
```

这里有三种不同含义：

- `backend=pipewire`：宿主机实际音频后端是 PipeWire；
- `clientProtocols=[pipewire,pulse]`：宿主端点可以通过这些客户端协议访问；
- `PULSE_SERVER=unix:/run/olares-audio/pulse/native`：应用连接的是 Pod 内的受限 Pulse 服务。

所以应用并没有直接连接宿主 PipeWire，也没有直接获得宿主 `pulse/native`。Pulse 在这里既是兼容协议，也是 Pod 内的安全接口。

## 5. 为什么需要 broker

### 5.1 PipeWire/PulseAudio 通常属于用户会话

宿主机音频 socket 常位于：

```text
/run/user/<uid>/pipewire-0
/run/user/<uid>/pulse/native
```

`olares-audio-broker` 作为 systemd 服务直接运行在宿主机，并使用相同的音频用户和运行时目录：

```ini
User=olares
Environment=XDG_RUNTIME_DIR=/run/user/1000
Environment=PULSE_SERVER=unix:/run/user/1000/pulse/native
```

这样它才能稳定看到宿主用户的 PipeWire/PulseAudio 音频图和蓝牙端点。

### 5.2 为什么不直接挂宿主音频 socket

如果把宿主 `pipewire-0` 或 `pulse/native` 直接挂给业务容器，容器可能看到并控制：

- 宿主机其他麦克风和扬声器；
- 其他应用的音频流；
- 全局音量、profile 和路由；
- 后续新出现的、并未授权给该应用的设备。

broker 把权限边界缩小为：

```text
当前 Pod + 当前 workload + 已绑定 adapter + BluetoothSession +
指定 peripheral + 指定 direction + 在线且 selectable 的 endpoint
```

业务容器只获得 Pod-local source/sink，无法自己指定任意宿主 source/sink 名称。

### 5.3 为什么 broker 必须提前运行

蓝牙耳机连接前，宿主机通常没有它的音频 source/sink。broker 是节点服务，可以在没有耳机时保持运行；耳机连接并完成 profile 协商后，它会发现新端点并更新能力，不需要重新部署 broker。

## 6. 使用模型

### 6.1 Manifest 声明能力目标容器

蓝牙音频默认复用 `device.bluetooth.containers`：

```yaml
workloadOptions:
  ticnotepodsdemo:
    allow:
      - type: device.bluetooth
        containers:
          - demo
```

只有希望蓝牙控制和音频 API 注入不同容器时，才额外声明 `device.audio.containers`。

### 6.2 attachment 绑定适配器并授予方向权限

```json
{
  "workload": "ticnotepodsdemo",
  "type": "device.bluetooth",
  "ref": "devices.bytetrade.io/bluetooth-p-00c4e212827953697f07c2bc88515590",
  "node": "olares",
  "permissions": [
    "audio.capture",
    "audio.playback"
  ]
}
```

含义：

| 字段 | 含义 |
| --- | --- |
| `ref` | 授权使用的蓝牙 adapter resource |
| `node` | adapter 所在节点，同时约束 workload 调度节点 |
| `audio.capture` | 允许读取已授权蓝牙外设的麦克风 PCM |
| `audio.playback` | 允许向已授权蓝牙外设发送播放 PCM |

这里绑定的是 adapter，不是尚未连接的耳机。耳机连接后产生的 `device.audio` 是动态 capability，不要求用户再添加一条 attachment。

## 7. 从授予权限到可录音的完整流程

### 7.1 第一步：授予 permission，Pod rollout 一次

当 attachment 首次出现 `audio.capture` 或 `audio.playback` 时，workload Pod template 会更新。admission webhook 注入：

- `bluez-dbus-proxy`：Pod 内受限 BlueZ 控制面；
- `bluetooth-audio-proxy`：Pod 内本地 Pulse 服务和音频代理；
- projected ServiceAccount token；
- BlueZ、audio 和 broker socket 相关 volume；
- 业务容器的 `DBUS_SYSTEM_BUS_ADDRESS`；
- 业务容器的 `PULSE_SERVER`。

```mermaid
sequenceDiagram
    participant U as Settings/API
    participant A as app-service
    participant K as Kubernetes
    participant W as admission webhook
    participant P as 新 Pod

    U->>A: 保存 device.bluetooth + audio permissions
    A->>K: 更新 workload template
    K->>W: 创建新 Pod 时执行 admission
    W-->>K: 注入 BlueZ/audio sidecar 和 volume
    K->>P: 启动 Pod
    P->>P: 建立稳定 Pulse socket
```

此时即使还没有连接耳机，下面的 socket 也已经存在：

```text
/run/olares-audio/pulse/native
```

但 `pactl list short sources/sinks` 可以为空。这是正常的“休眠代理”状态。

### 7.2 第二步：应用通过 BlueZ 配对并连接耳机

业务容器通过：

```text
DBUS_SYSTEM_BUS_ADDRESS=unix:path=/run/olares-bluez/system_bus_socket
```

调用 BlueZ 的扫描、Pair、Connect 等接口。`bluez-access-gateway` 同时把 Pair/Connect/Disconnect 操作上报给 app-service。

app-service 校验 token、Pod UID、workload、node 和 adapter attachment 后，创建或更新 `BluetoothSession`。

### 7.3 第三步：宿主音频系统发现 endpoint

连接并完成 `ServicesResolved`、profile 协商后：

1. PipeWire/WirePlumber 或原生 PulseAudio 创建蓝牙 source/sink；
2. `olares-audio-broker` 发现 endpoint，写入 `endpoints.json`；
3. generic-device-plugin 把它发布到 Node 的 `bytetrade.io/devices` inventory；
4. `BluetoothSession` controller 将对应 capability 标记为 `Ready`。

动态 inventory 示例：

```json
{
  "resourceName": "devices.bytetrade.io/audio-bt-s-...",
  "transport": "bluetooth",
  "backend": "pipewire",
  "sessionManager": "wireplumber",
  "clientProtocols": ["pipewire", "pulse"],
  "parentRef": "devices.bytetrade.io/bluetooth-device-s-...",
  "adapterRef": "devices.bytetrade.io/bluetooth-p-...",
  "directions": ["capture", "playback"],
  "profiles": ["headset-head-unit"],
  "online": true,
  "selectable": true
}
```

### 7.4 第四步：现有 Pod 动态出现 source/sink

`bluetooth-audio-proxy` 周期性向 broker 请求当前 Pod 的授权。broker 再向 app-service 校验：

- projected token 是否属于当前 Pod；
- Pod 是否属于目标 workload；
- adapter attachment 和 node 是否匹配；
- permission 是否包含目标 direction；
- `BluetoothSession.spec.podUID` 是否等于当前 Pod UID；
- capability 是否为 `Ready`；
- inventory endpoint 是否 online/selectable；
- broker 内部真实 source/sink 是否仍存在。

校验通过后，proxy 动态加载：

```text
module-pipe-source -> olares_bt_capture.<id>
module-pipe-sink   -> olares_bt_playback.<id>
```

应用无需再选择 `device.audio`，也无需因为耳机连接而重启 Pod。

```mermaid
sequenceDiagram
    participant App as 业务容器
    participant BlueZ as BlueZ gateway
    participant Host as host audio backend
    participant GDP as generic-device-plugin
    participant AS as app-service
    participant Proxy as audio proxy
    participant Broker as host broker

    App->>BlueZ: Connect(MAC)
    BlueZ->>AS: session event
    Host->>Host: 协商 profile，创建 source/sink
    Host->>GDP: endpoints.json -> inventory
    GDP->>AS: Node inventory 更新
    AS->>AS: session capability = Ready
    Proxy->>Broker: list(token)
    Broker->>AS: 获取当前 Pod 授权
    AS-->>Broker: capture/playback capability
    Broker-->>Proxy: 授权结果
    Proxy->>Proxy: 动态创建本地 source/sink
    App->>Proxy: 使用 Pulse API 录音/播放
```

## 8. Capture 和 Playback 数据流

### 8.1 Capture：耳机麦克风到应用

```mermaid
flowchart LR
    MIC[耳机麦克风] --> BLUEZ[BlueZ transport]
    BLUEZ --> HOST[host PipeWire/Pulse source]
    HOST -->|parec<br/>s16le 48kHz mono| BROKER[host broker]
    BROKER -->|Unix stream| PROXY[Pod audio proxy]
    PROXY --> FIFO[private FIFO]
    FIFO --> SOURCE[module-pipe-source]
    SOURCE --> PULSE[Pod-local Pulse server]
    PULSE --> APP[业务应用]
```

当前 broker 输出给 Pod 的 capture PCM 固定为：

```text
s16le, 48000 Hz, 1 channel
```

### 8.2 Playback：应用到耳机扬声器

```mermaid
flowchart LR
    APP[业务应用] --> PULSE[Pod-local Pulse server]
    PULSE --> SINK[module-pipe-sink]
    SINK --> FIFO[private FIFO]
    FIFO --> PROXY[Pod audio proxy]
    PROXY -->|Unix stream| BROKER[host broker]
    BROKER -->|pacat<br/>s16le 48kHz stereo| HOST[host PipeWire/Pulse sink]
    HOST --> BLUEZ[BlueZ transport]
    BLUEZ --> SPK[耳机扬声器]
```

当前 broker 接收的 playback PCM 固定为：

```text
s16le, 48000 Hz, 2 channels
```

应用使用 Pulse API 时，PulseAudio 可以进行常见的采样率和声道转换。

## 9. 三类核心数据的关系

```mermaid
flowchart TD
    A[device.bluetooth attachment<br/>长期授权] --> B[BluetoothSession<br/>当前 Pod 与外设会话]
    C[Node inventory<br/>当前硬件/音频事实] --> B
    B --> D{permission + session + inventory<br/>是否同时满足}
    D -- 是 --> E[Pod authorization capability]
    D -- 否 --> F[capabilities=[]]
    E --> G[Pod-local source/sink]
```

### 9.1 attachment

表达用户授权：哪个 workload 可以使用哪个节点上的 adapter，以及允许 capture、playback 中的哪些方向。

### 9.2 BluetoothSession

表达运行时会话：哪个应用、workload、当前 Pod UID，通过哪个 adapter，操作了哪个蓝牙地址。

它绑定 Pod UID，因此旧 Pod 的 token 和 session 不能自动授权新 Pod。

### 9.3 inventory

表达当前事实：adapter、peripheral 和音频 endpoint 是否存在，是否在线、可选，支持哪些方向和 profile。

三者缺一不可。仅有 permission 并不代表已经有可用麦克风；仅有在线耳机也不代表任意 Pod 都能访问。

## 10. 应用如何使用

应用不直接调用 `olares-audio-broker`，也不需要解析 `endpoints.json`。它使用标准 Pulse 客户端 API：

```text
PULSE_SERVER=unix:/run/olares-audio/pulse/native
```

常见客户端包括：

- `libpulse`；
- `pactl`、`pacat`；
- FFmpeg 的 Pulse 输入/输出；
- GStreamer 的 Pulse source/sink；
- 支持 PulseAudio 的录音、语音和媒体库。

列出可用设备：

```bash
pactl -s "$PULSE_SERVER" list short sources
pactl -s "$PULSE_SERVER" list short sinks
```

应用看到的名称类似：

```text
olares_bt_capture.7f473aba9351ac42
olares_bt_playback.bc15a05928be26a6
```

这些是 Pod 内的代理端点，不是宿主机真实 endpoint 名称。

## 11. 生命周期和是否需要重启

| 操作 | 是否需要 workload rollout | 原因 |
| --- | --- | --- |
| 第一次添加 `audio.capture/playback` | 是 | 需要注入 audio sidecar、volume、token 和 `PULSE_SERVER` |
| 修改 permission 目标容器 | 是 | Pod template 发生变化 |
| 耳机 Pair/Connect | 否 | broker/proxy 动态发现并创建 source/sink |
| 耳机断开 | 否 | proxy 动态卸载 source/sink，Pulse socket 保留 |
| 耳机重连 | 否，前提是当前 Pod session 已正确建立 | capability 恢复后动态重建 source/sink |
| Pod 被 Kubernetes 重建 | 新 Pod 本身会启动；session 需要绑定新 Pod UID | 防止旧 Pod 授权被复用 |

“稳定 Pulse socket + 动态 source/sink”是避免每次连接耳机都重启应用的核心。

## 12. 安全边界

### 12.1 业务容器能拿到什么

业务容器只拿到：

- Pod-local BlueZ D-Bus socket；
- Pod-local Pulse socket；
- 对应的环境变量。

业务容器不应拿到：

- 宿主 `/run/dbus/system_bus_socket`；
- 宿主 `/run/user/<uid>/pipewire-0`；
- 宿主 `/run/user/<uid>/pulse/native`；
- broker 的 projected token；
- broker 的 `control.sock`。

### 12.2 audio proxy 为什么不能访问任意音频设备

audio proxy 的请求带有短期 projected token。app-service 会把 token 解析到具体 namespace、Pod name 和 Pod UID，再结合 attachment、session 和 inventory 返回授权。

broker 内部最终按 adapter、address 和 direction 选择真实目标，客户端不能直接提交宿主 source/sink 名称绕过授权。

### 12.3 失败时默认撤销

当 token 校验失败、attachment 被删除、Pod UID 变化、session 不匹配或 endpoint 离线时，proxy 会撤销动态 module 和 stream。稳定的 Pulse socket 可以继续存在，但不会保留未授权设备。

## 13. 快速定位故障

### 13.1 分层检查图

```mermaid
flowchart TD
    A[应用没有 source/sink] --> B{Pod 是否注入 audio proxy?}
    B -- 否 --> B1[检查 attachment permission、workloadOptions、admission image/env]
    B -- 是 --> C{蓝牙外设是否 Connected/ServicesResolved?}
    C -- 否 --> C1[检查 BlueZ 配对、profile、gateway event]
    C -- 是 --> D{broker endpoints.json 有端点?}
    D -- 否 --> D1[检查宿主 PipeWire/Pulse、WirePlumber、broker 用户环境]
    D -- 是 --> E{Node inventory 有 bluetooth audio?}
    E -- 否 --> E1[检查 GDP 的 broker 目录挂载和扫描]
    E -- 是 --> F{BluetoothSession capability Ready?}
    F -- 否 --> F1[检查 Pod UID、attachment、permission、parentRef]
    F -- 是 --> G{audio-authorizations 有 capability?}
    G -- 否 --> G1[检查 token、network policy 和 app-service 校验]
    G -- 是 --> H{Pod module 已加载?}
    H -- 否 --> H1[检查 audio proxy 日志、FIFO 和 Pulse module]
    H -- 是 --> I[检查 PCM 格式、profile 和实际应用调用]
```

### 13.2 宿主音频后端

```bash
pactl info
pgrep -a pipewire
pgrep -a wireplumber
pgrep -a pulseaudio
```

若 `pactl info` 显示：

```text
Server Name: PulseAudio (on PipeWire ...)
```

表示后端是 PipeWire，Pulse 只是兼容协议。

### 13.3 broker 发现结果

```bash
cat /run/olares-audio-broker/endpoints.json | jq .
systemctl status olares-audio-broker --no-pager
journalctl -u olares-audio-broker --since '10 minutes ago' --no-pager
```

broker 需要能访问 `/run/user/<uid>`。systemd hardening 使用 `ProtectHome` 时，不能让 `/run/user/<uid>` 对服务完全不可见；部署时应使用允许只读访问的配置，例如：

```ini
ProtectHome=read-only
```

### 13.4 当前 Pod、session 和动态 module

```bash
kubectl -n "$NS" get pod "$POD" \
  -o jsonpath='{.metadata.uid}{"\n"}'

kubectl -n "$NS" get bluetoothsessions -o yaml

kubectl -n "$NS" exec "$POD" \
  -c bluetooth-audio-proxy -- sh -ec '
PULSE=unix:/run/olares-audio/pulse/native
pactl -s "$PULSE" list short modules
pactl -s "$PULSE" list short sources
pactl -s "$PULSE" list short sinks
'
```

正常时应看到：

```text
module-pipe-source  -> olares_bt_capture.*
module-pipe-sink    -> olares_bt_playback.*
```

### 13.5 常见现象对应含义

| 现象 | 通常表示 |
| --- | --- |
| Pulse socket 存在，但 source/sink 为空 | 代理已准备好，但授权 capability 尚未 Ready |
| `BluetoothSession.phase=Connected`，capabilities 为空 | broker/GDP 尚未发布匹配的动态音频 endpoint，或 profile 不提供该方向 |
| inventory 有 audio，session 仍绑定旧 Pod UID | Pod 重建后 session 尚未绑定新 Pod |
| 只有 playback，没有 capture | 当前是 A2DP，未进入 HFP/HSP microphone profile |
| broker 手工运行能发现，systemd 运行发现为空 | broker 的用户、`XDG_RUNTIME_DIR`、`PULSE_SERVER` 或 systemd sandbox 配置不对 |
| proxy 反复加载 module 失败 | 检查残留 FIFO、Pulse module 参数和 proxy 镜像版本 |

## 14. 当前实现的重要细节

### 14.1 最终一致而非瞬时完成

端点发现、inventory 发布、session controller 和 Pod proxy 都是异步 reconcile。耳机连接后，source/sink 通常需要数秒才出现在应用中。

### 14.2 Session 与 Pod UID 绑定

这是安全设计，不是普通缓存字段。Pod 重建后，旧 session 不能直接授权新 Pod。当前流程需要新 Pod 经 BlueZ gateway 上报操作，使 session 更新为新 Pod UID。

### 14.3 gateway 事件表示操作请求

当前 gateway 从 `xdg-dbus-proxy` 调用日志中识别 Pair/Connect/Disconnect，并上报操作。最终连接事实仍以 Node inventory 中 BlueZ 的 `paired`、`connected`、`servicesResolved` 为准；不能只凭“收到 connect event”判断耳机已经成功连接。

### 14.4 宿主 endpoint 名称不进入 Node annotation

公开 inventory 只包含稳定的能力描述。真实 PipeWire/Pulse source/sink 名称留在宿主 broker 内存，避免把宿主完整音频拓扑暴露给集群和应用。

## 15. 代码导航

| 功能 | 文件 |
| --- | --- |
| Pod 注入 BlueZ/audio sidecar | `framework/app-service/pkg/admission/handler_webhook_attachments.go` |
| BlueZ gateway 与 session event 上报 | `framework/app-service/cmd/bluez-access-gateway/main.go` |
| session event API | `framework/app-service/pkg/apiserver/handler_bluetooth_session_events.go` |
| BluetoothSession controller | `framework/app-service/controllers/bluetooth_session_controller.go` |
| Pod 音频授权 API | `framework/app-service/pkg/apiserver/handler_bluetooth_audio_authorizations.go` |
| broker 协议、授权和 `parec/pacat` | `framework/app-service/pkg/audiobroker/server.go` |
| PipeWire/Pulse endpoint 解析 | `framework/app-service/pkg/audiobroker/snapshot.go` |
| 宿主 broker | `daemon/cmd/olares-audio-broker/main.go` |
| Pod audio proxy | `framework/app-service/cmd/bluetooth-audio-proxy/main.go` |
| broker systemd 模板 | `cli/pkg/terminus/templates/audio_broker.go` |
| GDP 动态蓝牙音频 inventory | `generic-device-plugin/platformdevices/audio_endpoints.go`（另一仓库） |

更完整的数据结构、安全校验和实现状态参见：

- [蓝牙音频 Broker 设计](./bluetooth-audio-broker-design.md)

## 16. 一句话总结

Olares 不把宿主 PipeWire/PulseAudio 直接暴露给容器，而是让应用先绑定 `device.bluetooth` adapter 并获得方向 permission；耳机连接后，平台用 `BluetoothSession + inventory + Pod token` 动态授权宿主 broker，再把指定耳机的 PCM 流映射成当前 Pod 内稳定 Pulse socket 上的 source/sink，从而同时实现“连接后无需重启”和“应用不能访问未授权宿主音频设备”。
