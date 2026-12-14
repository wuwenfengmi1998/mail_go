# 外部邮件投递功能状态与 TODO

> 最后核对：2026-12-14（依据 main 分支提交记录）

## 目标

实现认证用户通过 Outlook/Web 向外部邮箱地址发送邮件，例如：

- `someone@qq.com`
- `someone@gmail.com`
- `someone@outlook.com`

外部投递已实现并上线：外发队列、MX 直投/智能主机中继、STARTTLS、DKIM 签名、退信、每用户限速与管理后台。本文保留实现清单、验收记录和剩余待办。

## 提交记录对照

| 功能 | 提交 |
|---|---|
| 外发队列、MX 直投、STARTTLS、DKIM、退信、限速、管理后台 | `5eb9bc2` |
| mailer/DKIM 单元测试 | `3bc3321` |
| smarthost 中继 + IPv4 优先 | `8fb7aef` |
| `ip_family` / `source_ip` 可配置 | `7ce8751` |
| worker 池、每域并发、原子 Claim | `b158b8f` |
| 8-bit 报文降级为 7-bit | `3685f29` |
| 中继 TLS 证书校验等安全加固 | `3f28ec2` |
| 本地认证提交 DKIM/Authentication-Results | `864871b` |
| 入站 SPF/DKIM/DMARC 校验标记（相关能力） | `535be6a` |

## 阶段 1：最小可用外部投递（已完成）

### 安全策略

- [x] 仅允许已认证用户外发。
- [x] `MAIL FROM` 必须等于登录用户邮箱。
- [x] Web 发信的 From 必须等于当前登录用户邮箱。
- [x] 限制单封邮件最大外部收件人数。
- [x] 限制单封邮件大小。
- [x] 明确拒绝未认证外部投递，防止开放中继。
- [x] 认证外发仅通过 TLS 提交端口 587/465；25 端口只接收服务器间投递，不提供 AUTH（`cccbef8`）。

### DNS / MX 查询

- [x] 从外部收件人地址解析目标域名。
- [x] 使用 `net.LookupMX(domain)` 查询 MX 记录。
- [x] 按 MX 优先级排序。
- [x] 如果没有 MX，可按 RFC 规则尝试直接连接域名本身。
- [x] 记录 MX 查询失败原因（按临时失败处理）。

### SMTP 出站发送

- [x] 新增内部 outbound mailer 模块（`internal/outbound/`）。
- [x] 实现连接目标 MX 的 `:25` 端口。
- [x] 发送 `EHLO`。
- [x] 解析对方 SMTP 能力。
- [x] 如支持 `STARTTLS`，执行 STARTTLS。
- [x] TLS 成功后重新 `EHLO`。
- [x] 发送 `MAIL FROM`。
- [x] 发送 `RCPT TO`。
- [x] 发送 `DATA`。
- [x] 发送邮件原始内容。
- [x] 发送 `QUIT`。
- [x] 区分临时失败和永久失败。
- [x] 对不宣告 `8BITMIME` 的收件域自动把 8-bit 报文降级为 7-bit（`3685f29`）。
- [x] 支持 smarthost 中继与 IPv4 优先连接（`8fb7aef`）。
- [x] 支持 `ip_family` / `source_ip` 配置（`7ce8751`）。

### SMTP 客户端提交集成

- [x] 修改 `internal/smtp_server/server.go`。
- [x] 对认证用户提交的外部收件人，不再直接拒绝。
- [x] 本地收件人仍走本地 INBOX 投递。
- [x] 外部收件人调用 outbound mailer。
- [x] 外部投递成功后保存 Sent 副本。
- [x] 外部投递失败时向 SMTP 客户端返回明确错误。
- [x] 未认证用户拒绝外部收件人（relay denied）；认证用户 `MAIL FROM` 必须与登录身份一致。

### Web 发信集成

- [x] 修改 `internal/web/handlers/mail.go`。
- [x] Web 发信支持外部收件人。
- [x] 本地收件人走本地投递。
- [x] 外部收件人调用 outbound mailer。
- [x] 外部投递失败时页面显示错误。
- [x] 成功后保存 Sent 副本。

### 日志与错误

- [x] 记录每次外部投递的目标域名、收件人、状态与结果（MX 主机当前不单独持久化）。
- [x] 记录 SMTP 响应码和响应文本。
- [x] 临时失败返回可识别错误。
- [x] 永久失败返回可识别错误。

### 验收与测试

- [x] 外部投递线上验证：Gmail 250 OK；QQ 企业邮在 8-bit 降级后 250 OK（`3685f29`）。
- [x] 目标邮箱不存在：`TestMailerPermanentFailure`（550 5.1.1）。
- [x] 对方服务器临时拒收：`TestManagerRetriesTemporaryFailure`（deferred + 退避）。
- [x] 未认证用户不能外发：SMTP `Rcpt` 返回 relay denied（`5eb9bc2`）；建议补专项自动化测试。
- [ ] Outlook 客户端外发专项回归。
- [ ] Web 发信 UI 端到端回归。
- [ ] MX 查询失败自动化测试（当前代码按临时失败处理）。

## 阶段 2：生产级出站队列（已完成）

### 出站队列表

- [x] 新增 outbound queue 数据表。
- [x] 保存发件人、收件人、RawData、状态、重试次数、下一次重试时间。
- [x] 保存最后一次 SMTP 响应。
- [x] 保存创建时间、更新时间、完成时间。

### 后台投递 worker

- [x] 实现后台 worker 扫描待投递队列。
- [x] 实现指数退避重试。
- [x] 临时失败进入重试。
- [x] 永久失败进入失败状态。
- [x] 超过最大重试周期后生成失败状态。
- [x] 支持 worker 池并发投递与每收件域并发上限（`b158b8f`）。
- [x] 使用原子 Claim 防止并发重复投递（`b158b8f`）。

### 退信

- [x] 为永久失败生成退信邮件。
- [x] 为超过重试周期的临时失败生成退信邮件。
- [x] 将退信投递到发件人 INBOX。
- [x] 退信中包含原始错误和目标收件人。

### DKIM 签名

- [x] 使用域名 DKIM 私钥为外发邮件签名。
- [x] 添加 `DKIM-Signature` 头。
- [x] 支持当前域名的 selector。
- [x] 后台 DNS 提示页展示期望的 DKIM TXT 记录。
- [ ] 实际 DNS 生效核对（可选在线校验）。

### 发送限制与防滥用

- [x] 每用户每分钟发送限制。
- [x] 每用户每日发送限制。
- [x] 单封最大收件人数限制。
- [x] 单封最大大小限制。
- [x] 记录异常发送行为（限速命中、失败原因等）。
- [x] 管理员可通过禁用整个账号（`is_active=false`）阻止该用户外发。
- [x] 全局关闭外部投递：`[outbound] max_per_day = 0`。
- [ ] 独立的用户级“允许外发”开关（不冻结收信/登录）——当前未实现。

### 管理后台

- [x] 增加外发队列页面。
- [x] 显示投递状态。
- [x] 显示失败原因。
- [x] 支持手动重试。
- [x] 支持取消队列任务。

## DNS 与服务器配置检查

外部投递不仅需要代码，还需要正确 DNS 和服务器信誉配置。

- [x] SPF 记录，例如：`v=spf1 mx ip4:服务器IP -all`。
- [x] DKIM 记录，例如：`default._domainkey.example.com TXT ...`（后台提供期望值，需在 DNS 服务商实际配置）。
- [x] DMARC 记录，例如：`v=DMARC1; p=quarantine; rua=mailto:dmarc@example.com`。
- [ ] PTR / rDNS 反向解析指向邮件主机名。
- [x] 邮件主机名 A/AAAA 记录指向服务器。
- [x] 服务器 25 端口出站未被云厂商封锁。
- [x] 主机名、HELO/EHLO 名称、证书域名尽量一致。
- [x] 无 PTR / 住宅 IP 场景可使用 smarthost 中继（`8fb7aef`）。
- [x] 出站地址族与源地址可配置（`7ce8751`）。

## 后续增强（已上线）

- [x] smarthost 中继（`8fb7aef`）。
- [x] IPv4 优先 + `ip_family` / `source_ip`（`8fb7aef`、`7ce8751`）。
- [x] worker 池、每域并发与原子 Claim（`b158b8f`）。
- [x] 8-bit 报文降级为 7-bit（`3685f29`）。
- [x] 中继 TLS 证书校验与 `relay_tls_insecure` 显式开关（`3f28ec2`）。
- [x] 本地认证提交 DKIM 签名与 Authentication-Results（`864871b`）。
- [x] 入站 SPF/DKIM/DMARC 校验与标记（`535be6a`）。

## 当前边界与后续

- 外部投递已实现并默认启用；`[outbound] max_per_day = 0` 可全局关闭。
- 已支持：MX 直投、smarthost 中继、IPv4/IPv6/`source_ip`、STARTTLS、DKIM、退信、每用户每分钟/每日限速、8-bit 降级、管理后台重试/取消。
- 未实现：独立的用户级“允许外发”开关（当前只能禁用整个账号）。
- 运维/验收待办：PTR/rDNS、SPF/DKIM/DMARC 实际生效、Outlook/Web 客户端专项回归、MX 查询失败与未认证中继专项测试。
- 相关入口：`internal/outbound/`、`internal/smtp_server/server.go`、`internal/web/handlers/mail.go`、`internal/web/handlers/admin.go`、`config/config.go`。

## 剩余待办

- [ ] 用户级外发开关（独立于账号禁用）。
- [ ] PTR / rDNS 反向解析配置。
- [ ] Outlook 客户端外发专项回归。
- [ ] Web 发信 UI 端到端回归。
- [ ] MX 查询失败自动化测试。
- [ ] 未认证中继拒绝专项自动化测试（代码已实现）。
- [ ] 可选的 DKIM TXT 在线校验。
