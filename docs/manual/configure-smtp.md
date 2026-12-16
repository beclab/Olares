---
description: Configure SMTP in Olares with Gmail, iCloud Mail, Yahoo Mail, or Fastmail. Find app password steps, complete settings, and delivery troubleshooting.
outline: [2, 3]
head:
  - - meta
    - name: keywords
      content: Olares, SMTP configuration, Gmail SMTP, iCloud Mail, Yahoo Mail, Fastmail, app password, STARTTLS
---

# Configure SMTP for outgoing email

Configure SMTP so that apps can use your email account to send invitations, password reset emails, and notifications. This guide covers getting email credentials, entering the system SMTP variables in Olares, and testing delivery from an app.

System SMTP settings apply to apps that reference these variables, such as Karakeep. Apps with their own email settings, such as [NocoDB](/use-cases/nocodb#configure-email), require configuration within the app.

The `OLARES_USER_SMTP_` variables store the current Olares user's email configuration. Changing the account or credentials also affects other apps that reference the same variables.

## Choosing an email provider

Choose your email provider and follow its section to prepare your credentials. The table lists the connection methods used in this guide.

| Provider | SMTP server | Port and encryption | Authentication requirements |
| --- | --- | --- | --- |
| [Gmail](#gmail) | `smtp.gmail.com` | `465`, SSL/TLS | 2-Step Verification and an app password |
| [iCloud Mail](#icloud-mail) | `smtp.mail.me.com` | `587`, STARTTLS | Two-factor authentication and an app-specific password |
| [Yahoo Mail](#yahoo-mail) | `smtp.mail.yahoo.com` | `465`, SSL/TLS | An app password |
| [Fastmail](#fastmail) | `smtp.fastmail.com` | `465`, SSL/TLS | A plan with SMTP access and an app password with Mail access |
| [Outlook.com / Hotmail](#outlook-com-and-hotmail) | `smtp-mail.outlook.com` | `587`, STARTTLS | An app that supports OAuth2 |
| [Microsoft 365](#microsoft-365-business-accounts) | `smtp.office365.com` | `587`, STARTTLS | SMTP AUTH permitted by the organization and an app that supports its authentication requirements |

For QQ Mail, 163/126 Mail, and Tencent Exmail, see [Other email providers](#other-email-providers).

## Entering system SMTP variables

1. Open **Settings** and go to **Advanced** > **Manage system environment variables**.
2. Find the existing variables whose names start with `OLARES_USER_SMTP_` and click the edit icon.
3. Enter the values from your provider's table below. Click **Confirm** after each edit. This stages the change without applying it.
4. When you have finished editing, follow [Applying settings and testing delivery](#applying-settings-and-testing-delivery).

When entering values:

- **Server address**: Enter only the hostname, such as `smtp.gmail.com`. Do not add `https://` or a port number.
- **Username and sender**: For your first test, use the same full email address for `USERNAME` and `FROM_ADDRESS`.
- **Password**: Use the app password or authorization code required by your provider.
- **Boolean and text values**: Select `true` or `false` from the dropdown. Enter text values without quotation marks.

Each provider's environment variable table contains all ten settings. The port and encryption settings must match. See [Encryption options](#encryption-options) for details. An app might reference only some of these variables. If its documentation specifies a different mapping, follow the app's requirements.

## Email provider settings

### Gmail

For the Gmail setup in this guide, enable 2-Step Verification and create an app password.

1. Open your [Google Account security settings](https://myaccount.google.com/security) and enable **2-Step Verification**.
2. Open [App passwords](https://myaccount.google.com/apppasswords). Sign in again if prompted.
3. Enter a recognizable name, such as `Olares SMTP`, and create the password.
4. Enter the generated 16-character app password in Olares. Remove the spaces used to display the password in groups.

If the App passwords option is unavailable, check whether your account uses Advanced Protection, has 2-Step Verification configured only with security keys, or is subject to work or school account restrictions. See [Google's app password instructions](https://support.google.com/accounts/answer/185833?hl=en).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.gmail.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your full Gmail address |
| `OLARES_USER_SMTP_PASSWORD` | Your Google app password |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same Gmail address as above |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **SSL**, with the value `ssl` |

Google supports implicit SSL/TLS on port `465` and STARTTLS on port `587`. This table uses port `465`. See [Google's SMTP connection requirements](https://developers.google.com/workspace/gmail/imap/imap-smtp).

The sending app on Olares must be able to reach `smtp.gmail.com:465`. If the connection times out, check connectivity from Olares, not just from the browser on your computer.

### iCloud Mail

Make sure you have enabled iCloud Mail and can use your iCloud email account.

1. Sign in to your [Apple Account](https://account.apple.com/) and make sure two-factor authentication is enabled.
2. Under **Sign-In and Security**, open **App-Specific Passwords**.
3. Generate a password for Olares SMTP and enter it in Olares.

Use your full iCloud Mail address as the SMTP username. See [Apple's app-specific password instructions](https://support.apple.com/en-us/102654) and [iCloud Mail server settings](https://support.apple.com/en-us/102525).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.mail.me.com` |
| `OLARES_USER_SMTP_PORT` | `587` |
| `OLARES_USER_SMTP_USERNAME` | Your full iCloud Mail address |
| `OLARES_USER_SMTP_PASSWORD` | Your Apple app-specific password |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same email address as above |
| `OLARES_USER_SMTP_SECURE` | `false` |
| `OLARES_USER_SMTP_USE_TLS` | `true` |
| `OLARES_USER_SMTP_USE_SSL` | `false` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **StartTLS**, with the value `starttls` |

This table uses port `587` with STARTTLS. The combination of `SECURE=false` and `USE_TLS=true` configures encryption through STARTTLS. See [Encryption options](#encryption-options).

### Yahoo Mail

1. Sign in to your [Yahoo Account Security page](https://login.yahoo.com/account/security).
2. Under **External connections**, click **Create app password**.
3. Enter a recognizable name, such as `Olares SMTP`, generate the password, and enter it in Olares.

Yahoo does not make app passwords available to every account. If the option is missing, use an account that supports app passwords or connect through the Yahoo authorization flow offered by your app. See [Yahoo's app password instructions](https://ca.help.yahoo.com/kb/mobile-mail/generate-password-sln15241.html).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.mail.yahoo.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your full Yahoo email address |
| `OLARES_USER_SMTP_PASSWORD` | Your Yahoo app password |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same email address as above |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **SSL**, with the value `ssl` |

Yahoo supports ports `465` and `587`. This table uses the direct encrypted connection on port `465`. SMTP authentication is required, using your full email address as the username. See [Yahoo's SMTP settings](https://help.yahoo.com/kb/imap-settings-sln4075.html).

### Fastmail

Fastmail Basic plans do not support third-party SMTP access or app passwords. For other plans, confirm that your plan includes SMTP access. See [Fastmail's app password requirements](https://www.fastmail.help/hc/en-us/articles/360058752854-App-passwords).

1. Sign in to Fastmail and go to **Settings** > **Privacy & Security**.
2. Under **Connected apps & API tokens**, open **Manage app passwords and access**.
3. Create an app password for Olares with **Mail** access or a permission set that includes mail.
4. Enter this app password in Olares instead of your regular Fastmail password. See [Fastmail's access troubleshooting instructions](https://www.fastmail.help/hc/en-us/articles/1500000277802-Troubleshooting-mail-client-issues).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.fastmail.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your Fastmail login username, including the domain |
| `OLARES_USER_SMTP_PASSWORD` | Your Fastmail app password with Mail access |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same email address as above |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **SSL**, with the value `ssl` |

Use your full account login username for SMTP authentication and, for the first test, as the sender address. Fastmail uses implicit SSL/TLS on port `465` and also supports STARTTLS on port `587`. See [Fastmail's server settings](https://www.fastmail.help/hc/en-us/articles/1500000278342-Server-names-and-ports).

## Microsoft account requirements

Before using a Microsoft email account, confirm that the sending app supports the authentication method required by the account.

### Outlook.com and Hotmail

Outlook.com and Hotmail use these connection settings:

| Setting | Value |
| --- | --- |
| SMTP server | `smtp-mail.outlook.com` |
| Port | `587` |
| Encryption | STARTTLS |
| Authentication | OAuth2 / Modern Auth |

The app must support Microsoft OAuth2 and provide a way to authorize your account. Entering only the system SMTP username and password does not complete OAuth2 authorization. See [Microsoft's Outlook.com SMTP settings](https://support.microsoft.com/en-us/outlook/pop-imap-and-smtp-settings-for-outlook-com).

### Microsoft 365 business accounts

Microsoft 365 client SMTP submission typically uses `smtp.office365.com`, port `587`, and STARTTLS. Microsoft recommends OAuth. Organization and mailbox policies also determine whether SMTP AUTH is available. See [Microsoft's application email setup instructions](https://learn.microsoft.com/exchange/mail-flow-best-practices/how-to-set-up-a-multifunction-device-or-application-to-send-email-using-microsoft-365-or-office-365).

Ask your email administrator to confirm that SMTP AUTH is allowed for the mailbox and that the app's authentication method meets your organization's requirements. See [SMTP AUTH settings](https://learn.microsoft.com/en-us/Exchange/clients-and-mobile-in-exchange-online/authenticated-client-smtp-submission).

## Applying settings and testing delivery

Clicking **Apply** can restart apps that reference the changed variables.

1. On the **Manage system environment variables** page, click **Apply** and wait for confirmation that the settings were saved. If the sending app restarts, wait for it to finish.
2. Open the app that needs to send email and send a test message to an inbox you can access.
3. Check the inbox and spam folder. Confirm that the message arrived and the sender address is correct.

If the app has a test button, use it. Karakeep uses system SMTP settings by default. After applying the settings and waiting for Karakeep to restart, send an invitation from the admin user management page. See [Karakeep email invitations](/use-cases/karakeep#configure-smtp-for-email-invitations).

For apps with independent SMTP settings, enter your email provider's settings in the app. In NocoDB, go to **Account Settings** > **Configure E-mail** > **Configure** > **SMTP**, click **Test**, and then click **Save**. See [NocoDB email configuration](/use-cases/nocodb#configure-email).

Receiving the test message confirms that the app sent email successfully. If the app still uses old settings after saving, see [The app has not loaded the new settings](#the-app-has-not-loaded-the-new-settings).

## Encryption options

SMTP commonly uses two methods to establish an encrypted connection:

| Connection method | Common port | How encryption starts |
| --- | --- | --- |
| Direct SSL/TLS, also called implicit TLS | `465` | The TLS handshake starts as soon as the connection is established |
| STARTTLS | `587` | An SMTP connection is established, then upgraded to TLS |

This guide uses these combinations:

| Environment variable | Port 465 with implicit SSL/TLS | Port 587 with STARTTLS |
| --- | --- | --- |
| `OLARES_USER_SMTP_SECURE` | `true` | `false` |
| `OLARES_USER_SMTP_USE_TLS` | `false` | `true` |
| `OLARES_USER_SMTP_USE_SSL` | `true` | `false` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | `ssl` | `starttls` |

In these combinations, `USE_TLS` is used for STARTTLS and `USE_SSL` for implicit SSL/TLS. For apps that map `SECURE` to an implicit TLS switch, use `true` with port `465` and `false` with port `587`. Neither of the `false` values in these combinations means that email transport encryption is disabled.

Apps may derive their connection settings from the protocol selection or SSL/TLS variables instead of reading all four values directly. Keep the values consistent within one column and update them together when changing ports. Do not enable both `USE_TLS` and `USE_SSL`. See the [SMTP variable reference](/developer/develop/app-env-vars#smtp-settings) for the available variables.

## FAQs

### Will all apps use the system SMTP settings?

Only apps that reference the system SMTP variables use these values. Go to **Settings** > **Applications** > your app > **Manage environment variables** and check the variable information tooltips for references to `OLARES_USER_SMTP_` variables. See [Manage application environment variables](/manual/olares/settings/manage-app-env).

If an app does not reference these variables, use its own email settings.

### The app has not loaded the new settings

First, confirm that you clicked **Apply** on the **Manage system environment variables** page. Then check whether the app references the variables you changed.

The application package determines when changes take effect. Apps configured to update when a variable changes restart automatically. For apps without this behavior, new values are loaded during an upgrade or reinstallation. Stopping and starting the app alone does not refresh these values. Contact the app maintainer to confirm how to apply the update. See [applyOnChange](/developer/develop/app-env-vars#applyonchange).

### Authentication fails or returns a 535 error

Check the following:

1. The username is the full email login address.
2. The password is the app password or authorization code required by the provider.
3. The credential has no leading or trailing spaces and has not been revoked.
4. SMTP is enabled for the account, and the account or organization permits app access.

The Gmail, iCloud, Yahoo, and Fastmail configurations in this guide all use app passwords. A regular web login password cannot replace them.

### The connection times out

Check whether the sending app on Olares can reach the SMTP hostname and port. Review DNS, routing, firewall rules, and the app's outbound access rules.

If you maintain a custom application package, also check that it declares the SMTP outbound port. See [Non-HTTP outbound ports](/developer/develop/package/manifest#allowedoutboundports).

### An SSL or TLS handshake error occurs

Check that the port and encryption method match. Port `465` uses implicit SSL/TLS. The iCloud configuration in this guide uses STARTTLS on port `587`.

If the error concerns a certificate, check the device time and certificate trust. Fix the cause rather than disabling certificate validation.

### The app reports success, but the message does not arrive

Check the recipient address, the spam folder, and any delivery failure notices in the sending mailbox. Even after an SMTP server accepts a message, the receiving service may delay delivery or classify it as spam.

For the first test, use the authenticated email address as the sender. Once basic delivery works, configure aliases according to your provider's requirements.

## Other email providers

These providers use implicit SSL/TLS on port `465`. Expand a provider to view the credential steps and all ten settings.

<details>
<summary>QQ Mail</summary>

First, get a QQ Mail authorization code:

1. Sign in to [QQ Mail on the web](https://mail.qq.com/).
2. Open **Settings** > **Account** and find **IMAP/SMTP service** or **POP3/SMTP service**.
3. Enable a service that includes SMTP, complete the verification steps, and generate an authorization code.
4. Enter the code in `OLARES_USER_SMTP_PASSWORD` in Olares.

Use this authorization code instead of your QQ login password. See [Tencent's authorization instructions (in Chinese)](https://hiflow.tencent.com/document/applications/qq-mail/).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.qq.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your full QQ Mail address |
| `OLARES_USER_SMTP_PASSWORD` | Your QQ Mail authorization code |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same QQ Mail address as above |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **SSL**, with the value `ssl` |

Tencent lists this server and port combination in its [SMTP settings table](https://www.tencentcloud.com/document/product/1266/71700). Personal QQ Mail uses `smtp.qq.com`. Tencent Exmail uses the different address listed below.

</details>

<details>
<summary>163 and 126 Mail</summary>

1. Sign in to [163 Mail](https://mail.163.com/) or [126 Mail](https://mail.126.com/).
2. In **Settings**, find **POP3/SMTP/IMAP** or the equivalent protocol settings.
3. Enable a service that includes SMTP, complete verification, and get a client authorization code.
4. Enter the code in the Olares password variable.

163 and 126 use different SMTP servers. This table applies to personal accounts, not NetEase enterprise email. See [163 authorization instructions (in Chinese)](https://hiflow.tencent.com/document/applications/163mail/) and [163/126 SMTP settings and authorization codes (in Chinese)](https://publications.lexmark.com/publications/lexmark_hardware/CX83x_CX96x/UG/html/sc/configuring-smtp-settings-topic.html).

| Environment variable | 163 Mail | 126 Mail |
| --- | --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.163.com` | `smtp.126.com` |
| `OLARES_USER_SMTP_PORT` | `465` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your full `@163.com` address | Your full `@126.com` address |
| `OLARES_USER_SMTP_PASSWORD` | Your 163 authorization code | Your 126 authorization code |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same address as the username | The same address as the username |
| `OLARES_USER_SMTP_SECURE` | `true` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | **SSL**, with the value `ssl` | **SSL**, with the value `ssl` |

</details>

<details>
<summary>Tencent Exmail</summary>

Tencent Exmail typically uses your organization's domain, such as `name@example.com`. Use your full business email address as the SMTP username, even if the account is linked to QQ or WeChat.

1. Sign in to [Tencent Exmail](https://work.weixin.qq.com/mail/).
2. Check that SMTP/IMAP access is enabled. If it is disabled, enable it in the mailbox settings. Contact your email administrator if an organization policy restricts access.
3. If secure login is enabled, get a client-specific password and enter it in Olares. Otherwise, use the password permitted by your account's client authentication policy.

Tencent distinguishes between a regular login password and the client-specific password used with secure login. Use the credential required by your account. See [Tencent Exmail account settings (in Chinese)](https://hiflow.tencent.com/docs/applications/tencent-exmail/).

| Environment variable | Value |
| --- | --- |
| `OLARES_USER_SMTP_ENABLED` | `true` |
| `OLARES_USER_SMTP_SERVER` | `smtp.exmail.qq.com` |
| `OLARES_USER_SMTP_PORT` | `465` |
| `OLARES_USER_SMTP_USERNAME` | Your full business email address |
| `OLARES_USER_SMTP_PASSWORD` | A client-specific password, or an SMTP login password allowed by your account policy |
| `OLARES_USER_SMTP_FROM_ADDRESS` | The same business email address as above |
| `OLARES_USER_SMTP_SECURE` | `true` |
| `OLARES_USER_SMTP_USE_TLS` | `false` |
| `OLARES_USER_SMTP_USE_SSL` | `true` |
| `OLARES_USER_SMTP_SECURITY_PROTOCOLS` | Select **SSL**, with the value `ssl` |

The server and port follow [Tencent's SMTP settings table](https://www.tencentcloud.com/document/product/1266/71700). If your administrator provides a regional or dedicated server address, use the complete settings they provide.

</details>
