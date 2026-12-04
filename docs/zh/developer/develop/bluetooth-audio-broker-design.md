---
outline: [2, 4]
description: Olares 容器内蓝牙音频的发现、授权、代理和宿主机 broker 设计。
head:
  - - meta
    - name: keywords
      content: Olares, Bluetooth, 蓝牙音频, PipeWire, PulseAudio, audio broker, audio.capture, audio.playback
---

# 蓝牙音频 Broker 设计

## 1. 文档范围

本文根据当前代码实现整理 Olares 容器内蓝牙音频的设计，只覆盖以下权限：

```text
audio.capture
audio.playback
```

本文不讨论：

- USB、PCI 声卡的 `/dev/snd/*` 直接注入；
- 蓝牙文件传输和 OBEX；
- 在容器内运行完整 PipeWire 或 PulseAudio 会话管理器。

本文同时区分：

1. **当前已经接通的音频数据面**；
2. **仓库中已有实现、但 webhook 尚未接通的 BlueZ 访问网关**；
3. **当前仍存在的蓝牙控制面隔离缺口**。

## 2. 要解决的问题
蓝牙音频的使用：
蓝牙音频和 USB 音频有一个关键差异：蓝牙适配器和附近的蓝牙设备可以在连接前被 BlueZ 发现，但可供应用使用的音频端点通常要等到耳机连接并完成 Profile 协商后才会出现。

```mermaid
flowchart LR
    A[蓝牙适配器存在] --> B{耳机是否已连接}
    B -- 否 --> C[可发现 hci0 和 BlueZ Device1 对象]
    C --> D[没有 PipeWire/PulseAudio source 或 sink]
    B -- 是 --> E[BlueZ 完成 A2DP/HFP/HSP Profile 协商]
    E --> F[PipeWire/PulseAudio 创建音频端点]
    F --> G[出现 capture/playback 能力]
```

连接可以由应用、宿主机或其他已授权组件发起，并不要求所有蓝牙耳机都由应用配对。这里关注的是容器内配对场景：耳机可能在应用 Pod 启动后才完成配对和连接，而在连接和 Profile 协商完成前，平台还没有可以选择和注入的音频 source/sink。

如果沿用传统 Kubernetes Device Plugin 的静态模型，平台必须先看到音频设备资源，才能把它写进 Pod。
在容器内配对场景中，蓝牙耳机可能在应用 Pod 启动后才完成配对和连接。无论连接由应用还是宿主机发起，在耳机连接并完成 A2DP、HFP 或 HSP Profile 协商之前，PipeWire/PulseAudio 都不会产生对应的音频 source/sink。如果平台必须先发现音频端点，才能把音频资源注入 Pod，就会形成“Pod 必须先运行才能连接耳机，而音频端点必须先存在才能创建 Pod”的依赖闭环。

```mermaid
flowchart TD
    A[应用需要使用蓝牙音频] --> B[绑定适配器并授予 audio.capture 或 audio.playback]
    B --> C[Pod 获得 BlueZ 访问和休眠音频代理]
    C --> D[应用、宿主机或其他授权组件连接耳机]
    D --> E[完成 A2DP/HFP/HSP Profile 协商]
    E --> F[宿主音频系统产生 source/sink]
    F --> G{是否采用静态音频资源注入}
    G -- 是 --> H[再次修改 Pod 模板并重启]
    H --> C
    G -- 否 --> I[broker 将端点动态接入现有 Pod]
```

本设计通过预先提供控制面和休眠数据面来打破这个循环：

- 用户绑定的是提前存在的 `device.bluetooth` 适配器；
- BlueZ proxy 让应用可以在 Pod 内发起发现、配对和连接；
- `device.bluetooth` attachment 首次获得 `audio.capture` 或 `audio.playback` 权限时，平台通过一次 workload rollout 注入休眠的音频代理和稳定的 Pulse socket；
- 宿主机 broker 持续发现后来出现的蓝牙音频端点；
- 耳机连接后，代理在原 Pod 内动态增加 source/sink；
- 耳机断开后，代理动态撤销 source/sink；
- 上述变化不修改 Deployment/StatefulSet，也不重启 Pod。

## 3. 总体架构

```mermaid
flowchart TB
    subgraph K8S[Kubernetes 控制面]
        APP[Application.attachments]
        AS[app-service]
        BS[BluetoothSession CR]
        NODE[Node bytetrade.io/devices]
        APP --> AS
        AS <--> BS
        NODE --> AS
    end

    subgraph HOST[宿主机节点]
        BLUEZ[bluetoothd / BlueZ]
        AUDIO[PipeWire + WirePlumber<br/>或 native PulseAudio]
        BROKER[olares-audio-broker<br/>以宿主音频用户运行]
        SNAP[/endpoints.json/]
        CTRL([control.sock])
        BLUEZ --> BROKER
        AUDIO <--> BROKER
        BROKER --> SNAP
        BROKER --> CTRL
    end

    subgraph GDP[generic-device-plugin]
        SCAN[读取 BlueZ 外设和 endpoints.json]
        INV[发布蓝牙 audio inventory]
        SCAN --> INV
    end

    subgraph POD[应用 Pod]
        BUSINESS[业务容器]
        BLUEZPROXY[BlueZ D-Bus proxy/gateway]
        AUDIOPROXY[bluetooth-audio-proxy<br/>]
        PULSE([Pod-local Pulse socket])
        TOKEN[Projected ServiceAccount Token]
        BUSINESS <--> PULSE
        AUDIOPROXY <--> PULSE
        TOKEN --> AUDIOPROXY
        TOKEN --> BLUEZPROXY
    end

    SNAP --> SCAN
    INV --> NODE
    BLUEZPROXY <--> BLUEZ
    CTRL <--> AUDIOPROXY
    BROKER -->|Bearer token 校验| AS
    BLUEZPROXY -->|Pair/Connect/Disconnect 事件| AS
```

### 3.1 组件职责

| 组件 | 运行位置 | 主要职责 |
| --- | --- | --- |
| `app-service` | Kubernetes Pod | 保存 attachment；校验 token、Pod、workload、node、session、inventory 和 permission；返回当前 Pod 的音频授权 |
| admission webhook | Kubernetes Pod | 注入 BlueZ proxy、audio proxy、token、socket、volume 和环境变量 |
| `bluez-access-gateway` | 应用 Pod sidecar（仓库已有实现） | 按适配器路径过滤 BlueZ 方法；记录 Pair/Connect/Disconnect；上报 session event |
| `olares-audio-broker` | 宿主机 systemd | 以宿主音频用户发现端点；维护授权 Unix socket；执行 `parec`/`pacat` 数据转发 |
| `bluetooth-audio-proxy` | 应用 Pod sidecar | 创建 Pod-local Pulse server；轮询授权；动态加载/卸载 source/sink；通过 broker 转发 PCM |
| generic-device-plugin | 节点 DaemonSet | 合并 BlueZ 外设和 broker snapshot，发布蓝牙 `device.audio` inventory |
| `BluetoothSession` | Kubernetes CR | 记录哪个应用、workload、Pod、适配器和蓝牙地址组成一个会话，以及当前已授权能力 |

## 4. 使用模型

### 4.1 Manifest 声明

当前简化后的模型中，蓝牙音频默认复用 `device.bluetooth.containers`，应用不需要额外声明 `device.audio`：

```yaml
workloadOptions:
  homeassistant:
    allow:
      - type: device.bluetooth
        containers:
          - homeassistant
```

只有需要把 BlueZ 控制和音频客户端放入不同容器时，才显式增加覆盖目标：

```yaml
workloadOptions:
  homeassistant:
    allow:
      - type: device.bluetooth
        containers:
          - bluetooth-manager
      - type: device.audio
        containers:
          - audio-application
```

### 4.2 运行时绑定

用户选择节点上的蓝牙适配器，并把音频权限写在同一条 `device.bluetooth` attachment 中：

```json
{
  "workload": "homeassistant",
  "type": "device.bluetooth",
  "ref": "devices.bytetrade.io/bluetooth-p-00c4e212827953697f07c2bc88515590",
  "node": "olares",
  "permissions": [
    "audio.capture",
    "audio.playback"
  ]
}
```

权限含义：

| permission | 作用 | 代理中的方向 |
| --- | --- | --- |
| `audio.capture` | 从蓝牙耳机麦克风读取 PCM | 创建 Pulse source |
| `audio.playback` | 向蓝牙耳机写入 PCM | 创建 Pulse sink |

用户不需要在耳机连接后再次选择一个 `device.audio` attachment。连接后产生的 `device.audio` 只是平台内部能力和 inventory 记录。

## 5. 为什么 broker 必须直接运行在宿主机

### 5.1 音频服务是用户级会话

PipeWire、WirePlumber 和 PulseAudio 通常不是系统级守护进程，而是宿主桌面用户的会话服务：

```text
/run/user/<uid>/pipewire-0
/run/user/<uid>/pulse/native
```

只有运行在相同用户会话中的进程，才能可靠看到该用户的完整音频图、profile 和蓝牙端点。

```mermaid
flowchart LR
    subgraph USER[宿主音频用户会话 UID 1000]
        PW[PipeWire]
        WP[WirePlumber]
        PA[PulseAudio compatibility/native]
        B[olares-audio-broker]
        B <--> PW
        B <--> PA
        WP --> PW
    end

    subgraph CONTAINER[应用容器 UID 非宿主用户]
        APP[业务进程]
    end

    APP -. 不直接挂载宿主 socket .-> PW
    APP -. 不直接挂载宿主 socket .-> PA
```

systemd unit 会为 broker 设置：

```ini
User=<宿主音频用户>
Environment=XDG_RUNTIME_DIR=/run/user/<uid>
Environment=PULSE_SERVER=unix:/run/user/<uid>/pulse/native
```

### 5.2 容器内运行无法拥有宿主音频会话

把 broker 放进普通容器会遇到：

- Pod UID/GID 与宿主音频用户不一致；
- 用户级 D-Bus、PipeWire 和 Pulse socket 生命周期不属于 Pod；
- 需要挂载 `/run/user/<uid>`，暴露面过大；
- Pod 重建可能打断所有应用正在使用的音频会话；
- 多个 Pod 各自运行会话管理器会竞争同一个蓝牙 profile。

### 5.3 不能把宿主音频 socket 直接给业务容器

直接挂载宿主 `pipewire-0` 或 `pulse/native` 会让应用看到宿主用户的整个音频图：

```mermaid
flowchart TD
    BAD[业务容器直接连接宿主音频 socket] --> MIC[其他麦克风]
    BAD --> SPEAKER[其他扬声器]
    BAD --> APPS[其他应用的音频流]
    BAD --> CONTROL[音量/profile/路由控制]
```

broker 把它收缩为逐次授权的 PCM 流：

```mermaid
flowchart LR
    APP[业务容器] --> LOCAL[Pod-local Pulse source/sink]
    LOCAL --> PROXY[非 root audio proxy]
    PROXY -->|token + ref + direction| BROKER[宿主 broker]
    BROKER -->|只选择已授权 adapter/address/target| ENDPOINT[一个蓝牙音频端点]
```

### 5.4 broker 必须跨 Pod 生命周期持续存在

broker 是节点级能力，生命周期应与节点音频会话一致，而不是与某个应用 Pod 一致。它在没有耳机连接时也保持运行，连接后立即发现端点，应用 Pod 不需要重建。

## 6. 连接前不可发现，连接后不重启

### 6.1 状态变化

```mermaid
stateDiagram-v2
    [*] --> AdapterGranted: 绑定 device.bluetooth
    AdapterGranted --> ControlReady: Pod 获得 BlueZ 访问
    ControlReady --> Dormant: 授予 audio.capture/playback 并注入休眠 audio proxy
    Dormant --> Pairing: 应用发起 Pair
    Pairing --> Connected: BlueZ Connect + ServicesResolved
    Connected --> EndpointDiscovered: PipeWire/PulseAudio 创建端点
    EndpointDiscovered --> Authorized: Session + inventory + permission 匹配
    Authorized --> Streaming: 动态创建 Pulse source/sink
    Streaming --> Dormant: 断开或掉线
    Dormant --> Pairing: 再次连接
    Dormant --> ControlReady: 撤销最后一个音频权限并 rollout
```

### 6.2 第一次授予音频权限会重启一次

`device.bluetooth` attachment 第一次获得 `audio.capture` 或 `audio.playback` 权限时，app-service 会更新 Deployment/StatefulSet Pod template，以注入 audio sidecar、socket、token 和 volume，因此需要一次 rollout。仅绑定蓝牙适配器而未授予这两个权限时，只注入 BlueZ 访问，不注入 `bluetooth-audio-proxy`：

```mermaid
sequenceDiagram
    participant U as 用户/Settings
    participant A as app-service
    participant W as admission webhook
    participant K as Kubernetes
    participant P as 新应用 Pod

    U->>A: PUT attachments，授予 audio.capture/playback
    A->>K: 更新 workload revision
    K->>W: admission
    W-->>K: 注入 BlueZ/audio proxy、token、volume
    K->>P: 创建新 Pod
    P-->>U: Pod Ready，Pulse socket 已存在但无 source/sink
```

### 6.3 后续连接不重启

耳机连接之后，能力在运行中的 Pod 内动态出现：

```mermaid
sequenceDiagram
    participant C as 业务容器
    participant G as BlueZ gateway
    participant B as host BlueZ
    participant H as host audio broker
    participant D as generic-device-plugin
    participant A as app-service/controller
    participant P as bluetooth-audio-proxy

    C->>G: Pair/Connect(address)
    G->>B: 受过滤的 BlueZ 调用
    G->>A: session event
    B-->>H: 蓝牙 profile/对象出现
    H->>H: pw-dump/pactl 发现 endpoint
    H-->>D: 更新 endpoints.json
    D-->>A: 更新 Node inventory
    A->>A: BluetoothSession capability = Ready
    P->>H: list(token)
    H->>A: 校验 token 和当前授权
    A-->>H: capture/playback capabilities
    H-->>P: 授权列表
    P->>P: 动态 load module-pipe-source/sink
    Note over C,P: 原 Pod 不重启，PULSE_SERVER 不变
```

当前轮询周期大致为：

- host audio broker：5 秒；
- BluetoothSession controller：5 秒；
- Pod audio proxy：3 秒。

因此能力是最终一致地在数秒内出现，不依赖 workload rollout。

### 6.4 断开后的撤销

```mermaid
sequenceDiagram
    participant B as BlueZ/audio backend
    participant H as host broker
    participant A as app-service
    participant P as Pod audio proxy
    participant C as 业务容器

    B-->>H: endpoint 消失
    H->>H: 从 endpoint store 删除
    A->>A: session capability 不再 Ready
    P->>H: 周期性 list(token)
    H->>A: 重新取授权
    A-->>H: capabilities=[]
    H-->>P: 空授权
    P->>P: unload source/sink，关闭 broker stream
    C-->>C: 稳定 Pulse socket 仍在，设备列表为空
```

## 7. 音频发现

宿主 broker 同时支持两类环境：

```mermaid
flowchart TD
    START[每 5 秒 reconcile] --> BLUEZ[busctl 获取 BlueZ adapter/address]
    BLUEZ --> PW{pw-dump 是否可用}
    PW -- 是 --> WP{WirePlumber 是否运行}
    WP -- 是 --> PWE[构建 selectable PipeWire endpoint]
    WP -- 否 --> PWU[标记 unsupportedSessionManager]
    BLUEZ --> PA{pactl JSON 是否可用}
    PA -- 是 --> PAE[解析 bluez_card/source/sink]
    PWE --> SELECT[按 adapter + address 选择端点]
    PWU --> SELECT
    PAE --> SELECT
    SELECT --> STORE[更新内存 endpoint store]
    STORE --> FILE[原子写 endpoints.json]
```

规则如下：

- PipeWire 端点只有在 WirePlumber 运行时才可选；
- 如果只有 PipeWire core、会话管理器是 `pipewire-media-session`，而 native PulseAudio 提供蓝牙端点，则使用 PulseAudio；
- capture 目标来自 Pulse source；
- playback 目标来自 Pulse sink；
- endpoint 必须能与 BlueZ 中同一个 adapter/address 对应；
- backend、session manager、direction 和 profile 会进入 inventory，但真实 source/sink 名称不会对外暴露。

## 8. 授权与隔离

### 8.1 多层授权链

```mermaid
flowchart TD
    R[音频流请求] --> T{Projected token 有效?}
    T -- 否 --> DENY[拒绝]
    T -- 是 --> UID{token Pod UID 等于当前 Pod?}
    UID -- 否 --> DENY
    UID -- 是 --> WL{Pod 属于该 workload?}
    WL -- 否 --> DENY
    WL -- 是 --> ATT{Application 有同 node/workload/adapter attachment?}
    ATT -- 否 --> DENY
    ATT -- 是 --> PERM{方向 permission 存在?}
    PERM -- 否 --> DENY
    PERM -- 是 --> SESSION{BluetoothSession 属于同 Pod 且 capability Ready?}
    SESSION -- 否 --> DENY
    SESSION -- 是 --> INV{inventory ref/adapter/address/online/selectable 匹配?}
    INV -- 否 --> DENY
    INV -- 是 --> TARGET{broker 当前 endpoint 中有相同 adapter/address/direction target?}
    TARGET -- 否 --> DENY
    TARGET -- 是 --> ALLOW[只转发这一条 PCM 流]
```

核心校验维度：

| 维度 | 防止的问题 |
| --- | --- |
| token audience=`olares-bluetooth-gateway` | 普通 ServiceAccount token 冒充音频代理 |
| token 内 Pod name/UID | 旧 Pod token 在重建后继续使用 |
| workload owner chain | 其他 Pod 冒充目标 workload |
| attachment node/ref | 使用未绑定节点或适配器 |
| `audio.capture` / `audio.playback` | capture 权限越权为 playback，或反向越权 |
| BluetoothSession Pod UID/address | 使用其他应用建立的设备会话 |
| inventory online/selectable | 使用离线、未完成 profile 协商或不支持的端点 |
| broker adapter/address/target | 用授权 ref 指向另一个真实 source/sink |

### 8.2 容器实际能看到什么

```mermaid
flowchart LR
    subgraph BUSINESS[业务容器]
        ENV[PULSE_SERVER]
        PSOCK[/run/olares-audio/pulse/native]
        DBUS[/run/olares-bluez/system_bus_socket]
    end

    subgraph SIDECAR[专用 sidecar]
        AP[bluetooth-audio-proxy]
        BP[BlueZ proxy/gateway]
        TOKEN[rotating token]
        BROKERSOCK[host broker control.sock]
    end

    ENV --> PSOCK
    PSOCK <--> AP
    DBUS <--> BP
    TOKEN --> AP
    TOKEN --> BP
    BROKERSOCK <--> AP
```

业务容器不会挂载：

```text
/run/user/<uid>/pipewire-0
/run/user/<uid>/pulse/native
/run/olares-audio-broker/control.sock
/var/run/secrets/olares-bluetooth/token
/run/dbus/system_bus_socket
```

audio proxy 使用 UID/GID `65532`、只读 root filesystem，并通过 Pod-local FIFO 与 Pulse module 连接。业务容器可以管理自己的 Pod-local Pulse server，但没有 token 和 broker socket，不能据此连接任意宿主音频端点。

## 9. 容器能否通过代理访问其他蓝牙设备

答案需要区分**音频数据面**和**BlueZ 控制面**。

### 9.1 音频数据面：按当前实现不能任意访问

业务容器不能向 broker 指定任意宿主 source/sink。audio proxy 只会为 app-service 返回的 capability 创建 source/sink；broker 又会按以下字段寻找真实端点：

```text
Pod UID
workload
adapterRef
adapter
Bluetooth address
audio ref
direction
online/selectable
```

```mermaid
flowchart LR
    A[应用请求 Pulse source/sink] --> P[Pod audio proxy]
    P -->|ref + capture/playback + token| B[host broker]
    B --> AUTH[app-service authorization]
    AUTH -- 只授权耳机 A/capture --> EA[耳机 A 麦克风]
    AUTH -. 不授权 .-> EB[耳机 B]
    AUTH -. 不授权 .-> MIC[宿主其他麦克风]
```

授权请求失败时，audio proxy 会卸载所有动态 module，并关闭已有 stream，属于 fail-closed。

### 9.2 BlueZ 控制面：当前 webhook 存在过宽访问

仓库中 `cmd/bluez-access-gateway` 已实现按选中适配器 object path 的策略，例如：

```text
/org/bluez/hci0
/org/bluez/hci0/dev_XX_XX_XX_XX_XX_XX
```

它只允许发现、属性读取、Pair、Connect、Disconnect 等方法，并明确不允许 `RemoveDevice`。

但是当前 admission webhook 没有启动这个 gateway binary，而是直接运行：

```text
xdg-dbus-proxy ... --filter --talk=org.bluez --talk=org.freedesktop.DBus
```

因此当前实际边界是“允许访问 `org.bluez` 服务”，而不是“只允许访问 attachment 选中的适配器和设备”。环境变量：

```text
OLARES_BLUETOOTH_RESOURCES
OLARES_BLUETOOTH_ADAPTERS
OLARES_BLUETOOTH_PERMISSIONS
```

虽然已经注入 sidecar，但直接执行的 `xdg-dbus-proxy` 不读取这些变量。

```mermaid
flowchart TD
    C[业务容器] --> S[Pod-local BlueZ proxy socket]
    S --> X{当前 webhook 命令}
    X -->|talk=org.bluez| ALL[可能看到/调用宿主 BlueZ 的其他对象]
    X -. 尚未接通 .-> G[bluez-access-gateway 路径级策略]
    G --> HCI[只允许选中的 hci adapter 路径]
```

所以，根据当前代码回答：

- **音频流不能借助 audio broker 访问其他蓝牙设备**；
- **业务容器可能通过当前 BlueZ D-Bus proxy 操作其他 BlueZ 对象**；
- 即使接通已有的 adapter 路径级 gateway，同一共享适配器下的其他 device object 仍可能可见；
- 真正的逐设备隔离需要 gateway 维护“应用拥有的 address/object path”集合，并过滤 `GetManagedObjects` 返回值、method call 和 signal；当前尚未实现。

### 9.3 必须修复的接线缺口

`bluez-access-gateway` 还负责读取 xdg-dbus-proxy 日志，把 Pair/Connect/Disconnect 上报到：

```text
/app-service/internal/v1/bluetooth/session-events
```

当前 webhook 绕过 gateway binary，也意味着 session event 上报链路不会由该 sidecar 执行，进而可能无法创建 `BluetoothSession`。没有 session，音频授权会保持 `capabilities: []`，即使宿主已经发现音频端点。

推荐修正：

```mermaid
flowchart LR
    OLD[webhook: sh -ec xdg-dbus-proxy] --> FIX[webhook: 启动 bluez-access-gateway]
    FIX --> POLICY[应用 adapter/object-path policy]
    FIX --> LOG[解析 Pair/Connect/Disconnect]
    LOG --> EVENT[上报 session event]
    EVENT --> SESSION[BluetoothSession]
```

这个修正不改变本文的 audio broker 数据面，但它是完整端到端蓝牙音频流程的前置条件。

## 10. Capture 数据流

```mermaid
flowchart RL
    MIC[蓝牙耳机麦克风] --> BACKEND[PipeWire/PulseAudio source]
    BACKEND -->|parec 48kHz mono s16le| BROKER[host audio broker]
    BROKER -->|Unix stream| PROXY[Pod audio proxy]
    PROXY --> FIFO[private FIFO]
    FIFO --> SOURCE[module-pipe-source]
    SOURCE --> PULSE[Pod-local Pulse server]
    PULSE --> APP[业务容器]
```

请求必须满足 `audio.capture`，播放权限不能代替录音权限。

## 11. Playback 数据流

```mermaid
flowchart LR
    APP[业务容器] --> PULSE[Pod-local Pulse server]
    PULSE --> SINK[module-pipe-sink]
    SINK --> FIFO[private FIFO]
    FIFO --> PROXY[Pod audio proxy]
    PROXY -->|Unix stream| BROKER[host audio broker]
    BROKER -->|pacat 48kHz stereo s16le| BACKEND[PipeWire/PulseAudio sink]
    BACKEND --> HEADSET[蓝牙耳机扬声器]
```

请求必须满足 `audio.playback`，录音权限不能代替播放权限。

## 12. 关键数据结构

### 12.1 Application attachment

```json
{
  "workload": "homeassistant",
  "type": "device.bluetooth",
  "ref": "devices.bytetrade.io/bluetooth-p-...",
  "node": "olares",
  "permissions": ["audio.capture", "audio.playback"]
}
```

### 12.2 BluetoothSession

```yaml
spec:
  owner: olaresid
  appName: homeassistant
  workload: homeassistant
  podUID: <current-pod-uid>
  adapterRef: devices.bytetrade.io/bluetooth-p-...
  adapter: hci0
  address: 80:E4:02:15:90:D0
status:
  phase: Connected
  paired: true
  connected: true
  servicesResolved: true
  capabilities:
    - type: device.audio
      direction: capture
      ref: devices.bytetrade.io/audio-bt-...
      state: Ready
    - type: device.audio
      direction: playback
      ref: devices.bytetrade.io/audio-bt-...
      state: Ready
```

### 12.3 broker endpoint snapshot

```json
{
  "schemaVersion": 1,
  "endpoints": [
    {
      "id": "pulse:bluez_card.80_E4_02_15_90_D0",
      "adapter": "hci0",
      "address": "80:E4:02:15:90:D0",
      "backend": "pulseaudio",
      "sessionManager": "pulseaudio",
      "clientProtocols": ["pulse"],
      "directions": ["capture", "playback"],
      "profiles": ["headset_head_unit"],
      "online": true,
      "selectable": true
    }
  ]
}
```

snapshot 不包含真实 source/sink 名称；这些名称只保留在宿主 broker 内存中，避免把宿主音频拓扑发布到 Node annotation。

### 12.4 Pod 音频授权响应

```json
{
  "node": "olares",
  "podUID": "<current-pod-uid>",
  "workload": "homeassistant",
  "adapters": [
    {
      "ref": "devices.bytetrade.io/bluetooth-p-...",
      "adapter": "hci0",
      "permissions": ["audio.capture", "audio.playback"]
    }
  ],
  "capabilities": [
    {
      "ref": "devices.bytetrade.io/audio-bt-...",
      "adapterRef": "devices.bytetrade.io/bluetooth-p-...",
      "adapter": "hci0",
      "address": "80:E4:02:15:90:D0",
      "direction": "capture",
      "backend": "pulseaudio"
    }
  ]
}
```

连接前 `adapters` 可以存在，但 `capabilities` 为空。这个“休眠授权”是无需重启的关键。

## 13. 失败与撤销策略

```mermaid
flowchart TD
    E[任一异常] --> TYPE{异常类型}
    TYPE -->|token 失败| R[拒绝 list/stream]
    TYPE -->|attachment 被删除| R
    TYPE -->|Pod UID 变化| R
    TYPE -->|session 不属于 Pod| R
    TYPE -->|设备离线| R
    TYPE -->|endpoint 不匹配| R
    R --> U[proxy unload 所有动态 module]
    U --> C[关闭 capture/playback stream]
    C --> D[保留休眠 Pulse socket]
```

保留 Pulse socket 的原因是让业务应用保持稳定配置。设备暂时离线时，应用看到的是 source/sink 消失，而不是整个音频服务器地址变化。

## 14. 当前实现文件索引

| 功能 | 文件 |
| --- | --- |
| attachment permission 常量 | `beclab/api/api/app.bytetrade.io/v1alpha1/application_types.go` |
| BluetoothSession CRD 类型 | `beclab/api/api/app.bytetrade.io/v1alpha1/bluetooth_session_types.go` |
| attachment 校验与更新 | `framework/app-service/pkg/apiserver/handler_attachments.go` |
| Pod 注入 | `framework/app-service/pkg/admission/handler_webhook_attachments.go` |
| BlueZ 路径级 gateway | `framework/app-service/cmd/bluez-access-gateway/main.go` |
| session event API | `framework/app-service/pkg/apiserver/handler_bluetooth_session_events.go` |
| BluetoothSession controller | `framework/app-service/controllers/bluetooth_session_controller.go` |
| Pod 音频授权 API | `framework/app-service/pkg/apiserver/handler_bluetooth_audio_authorizations.go` |
| broker 协议和授权执行 | `framework/app-service/pkg/audiobroker/server.go` |
| endpoint 发现解析 | `framework/app-service/pkg/audiobroker/snapshot.go` |
| 宿主 broker 入口 | `daemon/cmd/olares-audio-broker/main.go` |
| Pod audio proxy | `framework/app-service/cmd/bluetooth-audio-proxy/main.go` |
| GDP 蓝牙 audio inventory | `generic-device-plugin/platformdevices/audio_endpoints.go` |
| broker systemd 安装 | `cli/pkg/terminus/audio_broker.go` |
| broker systemd 模板 | `cli/pkg/terminus/templates/audio_broker.go` |

## 15. 当前完成度

```mermaid
flowchart LR
    A[attachment permission] -->|已完成| B[Pod 注入]
    B -->|已完成| C[休眠 Pulse socket]
    C -->|已完成| D[host broker 发现]
    D -->|已完成| E[Pod 级音频授权]
    E -->|已完成| F[capture/playback 代理]
    B -->|当前接线缺口| G[bluez-access-gateway]
    G --> H[BluetoothSession]
    H --> E
```

已验证：

- `audio.capture`、`audio.playback` attachment 保存；
- 一次 workload rollout；
- BlueZ/audio sidecar 注入；
- Pod-local Pulse socket；
- Pod UID 和 permission 授权；
- 没有设备时 `capabilities: []` 并保持 fail-closed；
- PipeWire/WirePlumber 与 native PulseAudio endpoint 解析单元测试。

尚未完成真实硬件验收：

- 真实耳机 Pair/Connect；
- session event 到 BluetoothSession 的完整链路；
- 真实 A2DP playback；
- 真实 HFP/HSP capture；
- 断开和重连后的动态撤销、恢复；
- 多应用共享适配器时的逐设备 BlueZ 控制面隔离。
