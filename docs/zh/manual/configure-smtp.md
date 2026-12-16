---
description: 在 Olares 中配置 SMTP，让应用通过 Gmail、iCloud Mail、Yahoo Mail 或 Fastmail 发送邮件。查看完整环境变量、应用密码获取步骤、加密选项和发信故障排查方法。
outline: [2, 3]
head:
  - - meta
    - name: keywords
      content: Olares, SMTP 配置, Gmail SMTP, iCloud Mail, Yahoo Mail, Fastmail, 应用专用密码, STARTTLS
---

# 配置 SMTP 发信

配置 SMTP 后，应用可以通过你的邮箱发送邀请、密码找回邮件和通知。本文介绍如何获取邮箱凭据、填写 Olares 系统 SMTP 变量，并测试应用发信。

系统 SMTP 配置适用于引用这些变量的应用，例如 Karakeep。使用独立邮件设置的应用需要在应用内配置，例如 [NocoDB](/zh/use-cases/nocodb#配置邮件)。

`OLARES_USER_SMTP_` 变量保存当前 Olares 用户的发信配置。更换邮箱或凭据时，引用这组变量的应用也会受到影响。

## 选择邮箱

先选择邮箱服务商，按对应章节准备凭据。下表列出本指南采用的连接方式。

| 邮箱 | SMTP 服务器 | 端口与加密方式 | 认证要求 |
| --- | --- | --- | --- |
| [Gmail](#gmail) | `smtp.gmail.com` | `465`，SSL/TLS | 两步验证和应用专用密码 |
| [iCloud Mail](#icloud-mail) | `smtp.mail.me.com` | `587`，STARTTLS | 双重认证和 App 专用密码 |
| [Yahoo Mail](#yahoo-mail) | `smtp.mail.yahoo.com` | `465`，SSL/TLS | 应用密码 |
| [Fastmail](#fastmail) | `smtp.fastmail.com` | `465`，SSL/TLS | 支持 SMTP 的套餐和带邮件权限的应用密码 |
| [Outlook.com / Hotmail](#outlook-com-和-hotmail) | `smtp-mail.outlook.com` | `587`，STARTTLS | 应用支持 OAuth2 |
| [Microsoft 365](#microsoft-365-企业邮箱) | `smtp.office365.com` | `587`，STARTTLS | 组织允许 SMTP AUTH，应用支持组织要求的认证方式 |

其他邮箱见[QQ、163/126 和腾讯企业邮箱](#其他邮箱)。

## 填写系统 SMTP 变量

1. 打开**设置**，进入**高级** > **管理系统环境变量**。
2. 找到名称以 `OLARES_USER_SMTP_` 开头的已有变量，点击编辑。
3. 按下文的邮箱配置表填写各项值，每次修改后点击**确认**。此时修改仅暂存，尚未应用。
4. 完成所有修改后，按[应用配置并测试发信](#应用配置并测试发信)中的步骤使配置生效。

填写时注意：

- **服务器地址**：只填域名，例如 `smtp.gmail.com`，不加 `https://` 或端口。
- **用户名与发件人**：首次配置时，`USERNAME` 和 `FROM_ADDRESS` 填写同一个完整邮箱地址。
- **密码**：按邮箱要求填写应用专用密码或授权码。
- **布尔值与文本值**：在下拉框中选择 `true` 或 `false`。文本值不用加引号。

下方各邮箱的环境变量表都包含十项变量。端口与加密选项需要配套使用，具体含义见[加密选项](#加密选项)。应用可能只引用其中部分变量，如果应用文档明确规定了不同的字段映射，请按应用要求调整。

## 邮箱配置

### Gmail

使用 Gmail 发信时，需要先开启两步验证，再创建应用专用密码。

1. 打开 [Google 账号安全设置](https://myaccount.google.com/security)，开启 **两步验证**。
2. 打开 [应用专用密码](https://myaccount.google.com/apppasswords)。如果系统要求重新登录，先完成验证。
3. 输入便于识别的名称，例如 `Olares SMTP`，然后创建密码。
4. 将生成的 16 位应用密码填入 Olares，粘贴时去掉显示用的分组空格。

如果找不到应用专用密码入口，检查账号是否启用了高级保护、仅使用安全密钥设置两步验证，或受公司、学校账号策略限制。[Google 应用专用密码说明](https://support.google.com/accounts/answer/185833?hl=zh-Hans)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.gmail.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整 Gmail 地址 |
| `OLARES_USER_SMTP_PASSWORD` | Google 生成的应用专用密码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的 Gmail 地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **SSL**，值为 `ssl` |

Google 支持 `465` 的直接 SSL/TLS 连接，也支持 `587` 的 STARTTLS 连接。这里采用 `465` 的直接加密连接。[Google SMTP 连接说明](https://developers.google.com/workspace/gmail/imap/imap-smtp)

Olares 中的发信应用需要能够访问 `smtp.gmail.com:465`。连接超时时，检查 Olares 端的网络，而不只是当前电脑的浏览器。

### iCloud Mail

先确认你已经开通 iCloud Mail，并能正常使用自己的 iCloud 邮箱。

1. 登录 [Apple 账户](https://account.apple.com/)，确认已开启双重认证。
2. 在 **登录与安全**（Sign-In and Security）中打开 **App 专用密码**（App-Specific Passwords）。
3. 生成一个用于 Olares SMTP 的专用密码，并将它填入 Olares。

SMTP 用户名填写完整的 iCloud 邮箱地址。[Apple App 专用密码说明](https://support.apple.com/en-us/102654)、[iCloud Mail SMTP 参数](https://support.apple.com/en-us/102525)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.mail.me.com` |
| `OLARES_USER_SMTP_PORT` | `587` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整 iCloud 邮箱地址 |
| `OLARES_USER_SMTP_PASSWORD` | Apple 生成的 App 专用密码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `false` |
| `OLARES_USER_SMTP_USE_TLS` | `true` |
| `OLARES_USER_SMTP_USE_SSL` | `false` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **StartTLS**，值为 `starttls` |

此表采用 `587` 和 STARTTLS。`SECURE=false` 与 `USE_TLS=true` 配套使用，表示通过 STARTTLS 建立加密连接。详见[加密选项](#加密选项)。

### Yahoo Mail

1. 登录 [Yahoo 账户安全页面](https://login.yahoo.com/account/security)。
2. 在 **External connections** 下点击 **Create app password**。
3. 输入 `Olares SMTP` 等便于识别的名称，生成密码后填入 Olares。

如果账户安全页面没有创建应用密码的选项，Yahoo 说明该功能可能尚未对这个账号开放。请使用支持应用密码的账号，或通过目标应用提供的 Yahoo 授权方式连接。[Yahoo 应用密码说明](https://ca.help.yahoo.com/kb/mobile-mail/generate-password-sln15241.html)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.mail.yahoo.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整 Yahoo 邮箱地址 |
| `OLARES_USER_SMTP_PASSWORD` | Yahoo 生成的应用密码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **SSL**，值为 `ssl` |

Yahoo 支持 `465` 或 `587`，本表选择 `465` 的直接加密连接。需要开启 SMTP 认证，用户名使用完整邮箱地址。[Yahoo SMTP 参数](https://help.yahoo.com/kb/imap-settings-sln4075.html)

### Fastmail

Fastmail Basic 套餐不支持第三方 SMTP 访问和应用密码。使用其他套餐前，也请确认套餐包含 SMTP 访问权限。[Fastmail 套餐与应用密码说明](https://www.fastmail.help/hc/en-us/articles/360058752854-App-passwords)

1. 登录 Fastmail，进入 **Settings** > **Privacy & Security**。
2. 在 **Connected apps & API tokens** 下，打开 **Manage app passwords and access**。
3. 创建一个用于 Olares 的应用密码，赋予 **Mail** 或包含邮件访问的权限。
4. 将这个应用密码填入 Olares，不使用普通 Fastmail 登录密码。[Fastmail 应用权限说明](https://www.fastmail.help/hc/en-us/articles/1500000277802-Troubleshooting-mail-client-issues)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.fastmail.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Fastmail 登录用户名，包含完整域名 |
| `OLARES_USER_SMTP_PASSWORD` | 带 Mail 权限的 Fastmail 应用密码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **SSL**，值为 `ssl` |

SMTP 用户名使用账号的完整登录用户名，首次测试时发件人地址也使用该地址。Fastmail 的 `465` 端口使用直接 SSL/TLS，另支持 `587` STARTTLS。[Fastmail 服务器参数](https://www.fastmail.help/hc/en-us/articles/1500000278342-Server-names-and-ports)

## Microsoft 邮箱的认证要求

使用 Microsoft 邮箱前，先确认目标应用支持账号所要求的认证方式。

### Outlook.com 和 Hotmail

Outlook.com 和 Hotmail 使用以下连接参数：

| 项目 | 值 |
| --- | --- |
| SMTP 服务器 | `smtp-mail.outlook.com` |
| 端口 | `587` |
| 加密方式 | STARTTLS |
| 认证方式 | OAuth2 / Modern Auth |

目标应用需要支持 Microsoft OAuth2，并通过应用的连接流程完成授权。仅填写系统 SMTP 用户名和密码变量不能完成 OAuth2 授权。[Microsoft Outlook.com SMTP 设置](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com)

### Microsoft 365 企业邮箱

Microsoft 365 的客户端 SMTP 提交通常使用 `smtp.office365.com`、端口 `587` 和 STARTTLS。Microsoft 推荐使用 OAuth，组织和邮箱级别的策略还会影响 SMTP AUTH 是否可用。[Microsoft 365 应用发信说明](https://learn.microsoft.com/exchange/mail-flow-best-practices/how-to-set-up-a-multifunction-device-or-application-to-send-email-using-microsoft-365-or-office-365)

使用前，请让邮箱管理员确认目标邮箱允许 SMTP AUTH，以及应用支持的认证方式符合组织要求。[SMTP AUTH 设置说明](https://learn.microsoft.com/en-us/Exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission)

## 应用配置并测试发信

点击**应用**可能触发引用这些变量的应用重启。

1. 在**管理系统环境变量**页面点击**应用**，等待保存成功。如果目标应用重启，等待重启完成。
2. 打开需要发送邮件的应用，向你能查看的邮箱发送一封测试邮件。
3. 检查收件箱和垃圾邮件文件夹，确认邮件已收到，且发件人地址正确。

应用提供测试按钮时，使用该按钮测试。Karakeep 默认读取系统 SMTP，应用配置并重启后，可以从管理员用户管理页面发送邮件邀请。详见 [Karakeep 邮件邀请](/zh/use-cases/karakeep#配置-smtp-以发送邮件邀请)。

如果应用使用独立 SMTP 设置，请在应用内填写邮箱参数。例如 NocoDB 需要进入 **Account Settings** > **Configure E-mail** > **Configure** > **SMTP**，点击 **Test** 测试，再点击 **Save** 保存。详见 [NocoDB 邮件配置](/zh/use-cases/nocodb#配置邮件)。

收到目标应用发出的测试邮件后，才能确认这次应用发信成功。如果保存后应用仍使用旧配置，见[应用没有读取新配置](#应用没有读取新配置)。

## 加密选项

SMTP 常见的两种加密方式如下：

| 连接方式 | 常见端口 | 连接过程 |
| --- | --- | --- |
| 直接 SSL/TLS，也叫隐式 TLS | `465` | 建立连接时就进行 TLS 握手 |
| STARTTLS | `587` | 先建立 SMTP 连接，再升级为 TLS 加密连接 |

本指南使用以下配置组合：

| 环境变量 | 465 直接 SSL/TLS | 587 STARTTLS |
| --- | --- | --- |
| `OLARES_USER_SMTP_SECURE` | `true` | `false` |
| `OLARES_USER_SMTP_USE_TLS` | `false` | `true` |
| `OLARES_USER_SMTP_USE_SSL` | `true` | `false` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | `ssl` | `starttls` |

在这两组配置中，`USE_TLS` 用于 STARTTLS，`USE_SSL` 用于直接 SSL/TLS。应用若将 `SECURE` 用作直接 TLS 开关，`465` 填 `true`，`587` 填 `false`。这两个 `false` 值都不表示关闭邮件传输加密。

应用可能根据协议选项或 SSL/TLS 变量生成自己的连接配置，并不一定直接读取全部四项。请保持同一列中的值一致，切换端口时一并修改，不要同时开启 `USE_TLS` 和 `USE_SSL`。完整变量定义见 [SMTP 变量参考](/zh/developer/develop/app-env-vars#smtp-设置)。

## 常见问题

### 系统 SMTP 配一次，所有应用都会使用吗？

只有引用系统 SMTP 变量的应用才会使用这组值。可以在**设置** > **应用** > 目标应用 > **管理环境变量**中查看变量的信息提示，确认它是否引用了 `OLARES_USER_SMTP_` 变量。详见[管理应用环境变量](/zh/manual/olares/settings/manage-app-env)。

如果应用不引用系统 SMTP 变量，请使用应用自己的邮件设置。

### 应用没有读取新配置

先确认已在**管理系统环境变量**页面点击**应用**，再检查目标应用是否引用了修改的变量。

变量修改何时生效由应用包决定。支持随变量变更更新的应用会自动重启。未启用此行为的应用需要在升级或重装时加载新值，单纯停止再启动不会刷新这些值。遇到这种情况，请先联系应用维护者确认更新方式。详见 [applyOnChange 说明](/zh/developer/develop/app-env-vars#applyonchange)。

### 提示认证失败或 535 错误

依次检查：

1. 用户名是否为完整的邮箱登录地址。
2. 是否使用了邮箱要求的应用专用密码或授权码。
3. 凭据是否有首尾空格，或已被撤销。
4. 邮箱是否已开启 SMTP 服务，以及账号或组织策略是否允许应用访问。

Gmail、iCloud、Yahoo 和 Fastmail 在本指南中均使用应用专用密码。普通网页登录密码不能代替这些密码。

### 连接一直超时

检查 Olares 中的发信应用是否能够访问对应 SMTP 域名和端口。重点检查 DNS、路由、防火墙和应用的出站访问规则。

如果你维护的是自行打包的应用，还应检查应用包是否声明了 SMTP 出站端口。详见[配置非 HTTP 出站端口](/zh/developer/develop/package/manifest#allowedoutboundports)。

### 出现 SSL 或 TLS 握手错误

先核对端口和加密方式。`465` 使用直接 SSL/TLS，本文 iCloud 的 `587` 配置使用 STARTTLS。

如果错误明确涉及证书，检查设备时间和证书信任。不要通过关闭证书校验来代替修复。

### 应用提示发送成功，但收件人没有收到

检查收件地址、垃圾邮件文件夹和发件邮箱中的退信通知。SMTP 服务器接受邮件后，收件服务仍可能延迟投递或将邮件归类为垃圾邮件。

首次测试保持发件人地址与认证邮箱一致，确认基本发信正常后，再按邮箱服务商要求配置别名。

## 其他邮箱

以下邮箱采用 `465` 的直接 SSL/TLS 连接。展开对应邮箱查看凭据获取步骤和完整配置。

<details>
<summary>QQ 邮箱</summary>

先获取 QQ 邮箱授权码：

1. 登录 [QQ 邮箱网页版](https://mail.qq.com/)。
2. 打开 **设置** > **账户**，找到 **IMAP/SMTP 服务**或 **POP3/SMTP 服务**。
3. 开启包含 SMTP 的服务，按页面提示完成验证并生成授权码。
4. 将授权码填入 Olares 的 `OLARES_USER_SMTP_PASSWORD`。

密码栏使用这串授权码，不使用 QQ 登录密码。[腾讯授权说明](https://hiflow.tencent.com/document/applications/qq-mail/)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.qq.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整 QQ 邮箱地址 |
| `OLARES_USER_SMTP_PASSWORD` | QQ 邮箱生成的授权码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的 QQ 邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **SSL**，值为 `ssl` |

QQ 邮箱的服务器和 `465` 端口组合可参照[腾讯云 SMTP 参数表](https://www.tencentcloud.com/document/product/1266/71700)。个人 QQ 邮箱使用 `smtp.qq.com`，腾讯企业邮箱使用的地址见下文。

</details>

<details>
<summary>163 和 126 邮箱</summary>

1. 登录 [163 邮箱](https://mail.163.com/)或 [126 邮箱](https://mail.126.com/)。
2. 在 **设置** 中找到 **POP3/SMTP/IMAP** 或名称相近的协议设置。
3. 开启包含 SMTP 的服务，按提示完成验证并获取客户端授权码。
4. 将授权码填入 Olares 的密码变量。

163 和 126 使用不同的服务器地址。下表适用于个人邮箱，不适用于网易企业邮箱。[网易邮箱授权操作参考](https://hiflow.tencent.com/document/applications/163mail/)、[163/126 SMTP 参数与授权码说明](https://publications.lexmark.com/publications/lexmark_hardware/CX83x_CX96x/UG/html/sc/configuring-smtp-settings-topic.html)

| 环境变量 | 163 邮箱 | 126 邮箱 |
| --- | --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.163.com` | `smtp.126.com` |
| `OLARES_USER_SMTP_PORT` | `465` | `465` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整 `@163.com` 地址 | 你的完整 `@126.com` 地址 |
| `OLARES_USER_SMTP_PASSWORD` | 163 邮箱授权码 | 126 邮箱授权码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与用户名中的邮箱地址相同 | 与用户名中的邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | **SSL**，值为 `ssl` | **SSL**，值为 `ssl` |

</details>

<details>
<summary>腾讯企业邮箱</summary>

腾讯企业邮箱通常使用公司的域名，例如 `name@example.com`。即使账号绑定了 QQ 或微信，SMTP 用户名仍应填写完整的企业邮箱地址。

1. 登录 [腾讯企业邮箱](https://work.weixin.qq.com/mail/)。
2. 检查账号是否已开启 SMTP/IMAP 服务。若已关闭，在邮箱设置中开启。受组织策略限制时，联系邮箱管理员。
3. 如果已开启安全登录，获取客户端专用密码，填入 Olares 的密码变量。未开启安全登录时，按账号的客户端认证要求填写密码。

腾讯的说明区分了普通登录密码和安全登录下的客户端专用密码，请按账号实际启用的方式选择。[腾讯企业邮箱账号配置说明](https://hiflow.tencent.com/docs/applications/tencent-exmail/)

| 环境变量 | 填写内容 |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.exmail.qq.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | 你的完整企业邮箱地址 |
| `OLARES_USER_SMTP_PASSWORD` | 客户端专用密码，或账号策略允许的 SMTP 登录密码 |
| `OLARES_USER_SMTP_FROM_ADDRESS` | 与上面的企业邮箱地址相同 |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | 选择 **SSL**，值为 `ssl` |

服务器和端口依据[腾讯云 SMTP 参数表](https://www.tencentcloud.com/document/product/1266/71700)。如果企业管理员提供了特定区域或专用服务地址，以管理员提供的完整参数为准。

</details>
