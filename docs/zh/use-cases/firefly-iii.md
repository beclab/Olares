---
outline: [2, 3]
description: Firefly III 按账户和分类管理交易。无需连接银行即可手动记账。
head:
  - - meta
    - name: keywords
      content: "Olares, Firefly III, 个人记账, 交易记录"
app_version: "1.0.25"
doc_version: "1.1"
doc_updated: "2026-12-30"
---

:::warning
本文档由 AI 自动翻译，仅供参考。涉及关键操作或信息时，请以[英文原文](../../use-cases/firefly-iii.md)为准。
:::

# 在 Firefly III 中记录支出

Firefly III 按账户和分类管理交易。无需连接银行即可手动记账。

## 设置账号

:::details 升级前的准备
升级前，请为受影响的文件预留一份副本的空间。如果升级后 Firefly III 无法启动，请保留应用，按[恢复指南](https://github.com/beclab/apps/blob/main/fireflyiii/RECOVERY.md)处理。
:::

1. 在 Olares 1.12.7 或更高版本的应用市场安装 Firefly III。可选的 `SITE_OWNER` 用于设置站点联系邮箱。保留 `USE_SYSTEM_SMTP_SETTINGS` 默认开启状态即可使用 [Olares 邮件设置](../manual/configure-smtp.md)。
2. 从启动台打开 Firefly III，注册登录邮箱和密码。选择常用的记账币种。

## 添加交易

1. 创建一个资产账户，例如现金账户，填写期初余额和日期。
2. 新建支出交易，选择该资产账户作为转出账户，填写收款方、金额和日期并保存。
3. 打开账户明细，查看这笔支出和更新后的余额。

## 了解更多

- [管理 Firefly III 账户](https://docs.firefly-iii.org/how-to/firefly-iii/finances/accounts/)
- [记录不同类型的交易](https://docs.firefly-iii.org/how-to/firefly-iii/finances/transactions/)
