package smtp_server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	netmail "net/mail"
	"strconv"
	"strings"
	"time"

	"mail_go/config"
	"mail_go/internal/autoclassify"
	"mail_go/internal/autoreply"
	"mail_go/internal/connhub"
	"mail_go/internal/db"
	"mail_go/internal/forwarding"
	"mail_go/internal/imap_server"
	"mail_go/internal/mailauth"
	"mail_go/internal/mailutil"
	"mail_go/internal/outbound"
	"mail_go/internal/storage"
	"mail_go/internal/store"
	"mail_go/internal/tlsutil"

	"github.com/emersion/go-message/mail"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
)

type smtpMode int

const (
	smtpModeInbound smtpMode = iota
	smtpModeSubmission
	smtpModeImplicitTLS
)

// SMTPServer wraps go-smtp servers and provides local mail delivery.
type SMTPServer struct {
	stores    *store.Stores
	storage   *storage.AttachmentStorage
	outbound  *outbound.Manager
	cfg       config.SMTPConfig
	banCfg    config.BanConfig
	tlsLoader *tlsutil.Loader
	hub       *connhub.Hub
	pusher    imap_server.Pusher // 本地投递成功推送（IMAP 新邮件），可空
	// forwarder 用户转发规则执行器（本地投递成功后触发）。
	forwarder *forwarding.Forwarder
	// autoReplier 用户自动回复规则执行器（本地投递成功后触发）。
	autoReplier *autoreply.Dispatcher
	// classifier 自动分类规则执行器（投递前决定目标文件夹）。
	classifier *autoclassify.Classifier
	// authVerifier 入站 SPF/DKIM/DMARC 校验器；inbound_auth=off 时为 nil。
	authVerifier *mailauth.Verifier
}

// NewSMTPServer creates a new SMTP server instance. tlsLoader may be nil
// when TLS is not configured.
func NewSMTPServer(cfg config.SMTPConfig, stores *store.Stores, attStorage *storage.AttachmentStorage, ob *outbound.Manager, tlsLoader *tlsutil.Loader, banCfg config.BanConfig, hub *connhub.Hub, pusher imap_server.Pusher) *SMTPServer {
	srv := &SMTPServer{stores: stores, storage: attStorage, outbound: ob, cfg: cfg, banCfg: banCfg, tlsLoader: tlsLoader, hub: hub, pusher: pusher}
	var enqueuer forwarding.Enqueuer
	if ob != nil {
		enqueuer = ob
	}
	srv.forwarder = forwarding.NewForwarder(stores, attStorage, enqueuer, pusher)
	srv.autoReplier = autoreply.NewDispatcher(stores, enqueuer, pusher)
	srv.classifier = autoclassify.NewClassifier(stores)
	switch strings.ToLower(strings.TrimSpace(cfg.InboundAuth)) {
	case config.InboundAuthOff:
		// 显式关闭，不创建校验器
	case config.InboundAuthTag, "":
		srv.authVerifier = mailauth.New(cfg.Domain, time.Duration(cfg.InboundAuthTimeout)*time.Second, cfg.InboundAuthMaxDKIM)
	default:
		log.Printf("SMTP: 未知的 inbound_auth 模式 %q，已按 tag 处理", cfg.InboundAuth)
		srv.authVerifier = mailauth.New(cfg.Domain, time.Duration(cfg.InboundAuthTimeout)*time.Second, cfg.InboundAuthMaxDKIM)
	}
	return srv
}

func (s *SMTPServer) tlsConfig() (*tls.Config, error) {
	if s.tlsLoader == nil {
		return nil, fmt.Errorf("SMTP TLS certificate or key not configured")
	}
	// GetCertificate 每次握手按需重载证书，证书更新后无需重启服务
	return &tls.Config{GetCertificate: s.tlsLoader.GetCertificate}, nil
}

func (s *SMTPServer) newServer(addr string, mode smtpMode, tlsConfig *tls.Config) *smtp.Server {
	be := &smtpBackend{server: s, mode: mode}
	srv := smtp.NewServer(be)
	srv.Addr = addr
	srv.Domain = s.cfg.Domain
	srv.MaxMessageBytes = s.cfg.MaxMessage
	// 密码认证只允许在 TLS 加密连接上进行。入站端口（25）即使配置了
	// STARTTLS 也不接受客户端认证；认证发信统一走提交端口 587/465。
	srv.AllowInsecureAuth = false
	srv.ReadTimeout = 60 * time.Second
	srv.WriteTimeout = 60 * time.Second
	srv.TLSConfig = tlsConfig
	return srv
}

// Start starts the inbound SMTP server.
func (s *SMTPServer) Start() error {
	tlsConfig, err := s.tlsConfig()
	if err != nil {
		log.Printf("SMTP STARTTLS 未启用: %v", err)
	}

	log.Printf("SMTP server listening on %s", s.cfg.Addr)
	return s.newServer(s.cfg.Addr, smtpModeInbound, tlsConfig).ListenAndServe()
}

// StartTLS starts the implicit TLS SMTP submission server.
func (s *SMTPServer) StartTLS() error {
	tlsConfig, err := s.tlsConfig()
	if err != nil {
		return err
	}

	log.Printf("SMTPS server listening on %s", s.cfg.TLSAddr)
	return s.newServer(s.cfg.TLSAddr, smtpModeImplicitTLS, tlsConfig).ListenAndServeTLS()
}

// StartSubmission starts the SMTP submission server with STARTTLS support.
func (s *SMTPServer) StartSubmission() error {
	tlsConfig, err := s.tlsConfig()
	if err != nil {
		return err
	}

	log.Printf("SMTP submission server listening on %s", s.cfg.SubmissionAddr)
	return s.newServer(s.cfg.SubmissionAddr, smtpModeSubmission, tlsConfig).ListenAndServe()
}

// smtpBackend implements the smtp.Backend interface.
type smtpBackend struct {
	server *SMTPServer
	mode   smtpMode
}

// NewSession creates a new SMTP session for the incoming connection.
func (be *smtpBackend) NewSession(c *smtp.Conn) (smtp.Session, error) {
	clientIP := store.ClientIPFromAddr(c.Conn().RemoteAddr())
	conn := be.server.hub.Register("smtp", clientIP, be.server.sessionPort(be.mode), be.server.tlsActive(c))
	if conn != nil {
		// 强制断开：关闭底层连接后 go-smtp 读到 EOF，正常走 Logout 收尾
		raw := c.Conn()
		conn.SetDisconnect(func() { _ = raw.Close() })
	}
	return &smtpSession{
		backend:   be,
		mode:      be.mode,
		rcpts:     make([]string, 0),
		clientIP:  clientIP,
		startedAt: time.Now(),
		port:      be.server.sessionPort(be.mode),
		conn:      conn,
		smtpConn:  c,
	}, nil
}

// tlsActive 判断当前连接是否处于 TLS 加密状态（implicit TLS 或 STARTTLS）。
func (s *SMTPServer) tlsActive(c *smtp.Conn) bool {
	_, ok := c.TLSConnectionState()
	return ok
}

// sessionPort 返回该会话监听的端口号（区分明文/TLS/提交端口），解析失败返回 0。
func (s *SMTPServer) sessionPort(mode smtpMode) int {
	addr := s.cfg.Addr
	switch mode {
	case smtpModeSubmission:
		addr = s.cfg.SubmissionAddr
	case smtpModeImplicitTLS:
		addr = s.cfg.TLSAddr
	}
	_, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return 0
	}
	return port
}

// debugRecipient 是未认证入站会话中待存入调试库的收件人。
type debugRecipient struct {
	Address   string
	Kind      string
	DedupeKey string
}

// smtpSession implements the smtp.Session interface for handling a single connection.
type smtpSession struct {
	backend       *smtpBackend
	mode          smtpMode
	from          string
	rcpts         []string
	localRcpts    []string
	externalRcpts []string
	debugRcpts    []debugRecipient
	authenticated bool
	userID        uint
	email         string
	user          *db.User
	clientIP      string

	// 会话日志累积状态
	startedAt    time.Time
	port         int
	authTried    bool
	authOK       bool
	authUsername string
	failReason   string // 首个失败原因
	msgCount     int    // 成功处理的邮件数（本地投递 + 外发队列）
	detailParts  []string

	// 连接追踪
	conn *connhub.Conn
	// smtpConn 是 go-smtp 的底层连接，Data 阶段用于读取 HELO 主机名。
	smtpConn *smtp.Conn
}

// AuthMechanisms returns supported SMTP AUTH mechanisms.
// 入站端口只负责服务器间投递，不向客户端提供认证能力。
func (s *smtpSession) AuthMechanisms() []string {
	if s.mode == smtpModeInbound {
		return nil
	}
	return []string{sasl.Plain}
}

// recordFail 记录会话中第一个失败原因（日志用途，不改变协议行为）。
func (s *smtpSession) recordFail(reason string) {
	if s.failReason == "" {
		s.failReason = reason
	}
}

// recordDetail 追加一条操作摘要。
func (s *smtpSession) recordDetail(part string) {
	s.detailParts = append(s.detailParts, part)
}

// Auth authenticates the user with SASL PLAIN credentials.
// 入站端口不开放 AUTH，客户端认证只能走提交端口。
func (s *smtpSession) Auth(mech string) (sasl.Server, error) {
	if s.mode == smtpModeInbound {
		s.recordFail("入站端口不支持认证")
		return nil, smtp.ErrAuthUnknownMechanism
	}
	if mech != sasl.Plain {
		s.recordFail("不支持的认证机制")
		return nil, smtp.ErrAuthUnknownMechanism
	}
	return sasl.NewPlainServer(func(identity, username, password string) error {
		s.authTried = true
		s.authUsername = username
		s.conn.Touch()
		// 已封禁 IP 一律拒绝认证（防协议层暴力破解）
		if banned, _ := s.backend.server.stores.Bans.IsBanned(s.clientIP); banned {
			s.recordFail("IP已被封禁")
			return smtp.ErrAuthFailed
		}

		user, err := s.backend.server.stores.Users.AuthenticateLogin(username, password)
		if err != nil {
			// 认证失败计数，达到阈值按档位封禁（与 Web 登录共用 ban_entries）。
			// 用户名不存在（枚举型爆破）跳过宽限首次触发即封。
			s.backend.server.stores.RecordAuthFailure(
				s.clientIP,
				s.backend.server.banCfg.MaxFailAttempts,
				s.backend.server.banCfg.BanDurationMin,
				"邮件协议认证失败次数过多",
				s.backend.server.stores.Users.LoginExists(username),
			)
			s.recordFail("用户名或密码错误")
			return smtp.ErrAuthFailed
		}

		// 登录成功清零失败计数（与 Web 登录一致）：防止合法用户 IP
		// 因失败计数只增不减被反复误封。
		s.backend.server.stores.Bans.ResetFail(s.clientIP)

		domainName := user.Domain.Name
		if domainName == "" {
			domain, err := s.backend.server.stores.Domains.GetByID(user.DomainID)
			if err == nil {
				domainName = domain.Name
			}
		}
		if domainName == "" {
			s.recordFail("用户名或密码错误")
			return smtp.ErrAuthFailed
		}

		s.authenticated = true
		s.authOK = true
		s.userID = user.ID
		s.user = user
		s.email = user.Username + "@" + domainName
		if s.conn != nil {
			s.conn.SetUser(s.email)
		}
		return nil
	}), nil
}

// Mail records the sender address (MAIL FROM command).
func (s *smtpSession) Mail(from string, opts *smtp.MailOptions) error {
	if s.mode != smtpModeInbound && !s.authenticated {
		s.recordFail("未认证用户尝试发信")
		return smtp.ErrAuthRequired
	}
	// Authenticated users may only send as themselves, preventing spoofing.
	if s.authenticated && !mailutil.SameMailbox(strings.TrimSpace(from), s.email) {
		s.recordFail("发件人地址与登录用户不一致")
		return fmt.Errorf("sender address must match authenticated user")
	}

	s.from = from
	s.rcpts = s.rcpts[:0]
	s.localRcpts = s.localRcpts[:0]
	s.externalRcpts = s.externalRcpts[:0]
	s.debugRcpts = s.debugRcpts[:0]
	return nil
}

// Rcpt validates and records a recipient address (RCPT TO command).
// Local recipients are delivered to the mailbox; external recipients are
// allowed only for authenticated users and go to the outbound queue,
// which prevents open relay.
func (s *smtpSession) Rcpt(to string, opts *smtp.RcptOptions) error {
	to = strings.TrimSpace(to)
	if to == "" {
		s.recordFail("无效的收件人地址")
		return fmt.Errorf("invalid recipient address: %s", to)
	}

	if _, err := s.localUserByEmail(to); err == nil {
		s.rcpts = append(s.rcpts, to)
		s.localRcpts = append(s.localRcpts, to)
		return nil
	}

	domainPart := ""
	if at := strings.LastIndex(to, "@"); at >= 0 && at < len(to)-1 {
		domainPart = strings.TrimSpace(to[at+1:])
	}
	localDomain := false
	if domainPart != "" {
		if exists, err := s.backend.server.stores.Domains.ExistsByNameFold(domainPart); err == nil {
			localDomain = exists
		}
	}

	if s.authenticated {
		// 已认证用户向不存在的本地账户发信：返回 550 5.1.1，让发信方
		// 立即发现地址错误，不进入外部投递队列，也不写入调试库。
		if localDomain {
			s.recordFail("收件人不存在")
			return &smtp.SMTPError{
				Code:         550,
				EnhancedCode: smtp.EnhancedCode{5, 1, 1},
				Message:      fmt.Sprintf("user unknown: %s", to),
			}
		}
		// External recipient: only authenticated local users may relay.
		// Sender verification must have been enforced in Mail() already.
		ob := s.backend.server.outbound
		if ob == nil || !ob.Enabled() {
			s.recordFail("外部投递未启用")
			return fmt.Errorf("external delivery is disabled: %s", to)
		}
		s.rcpts = append(s.rcpts, to)
		s.externalRcpts = append(s.externalRcpts, to)
		return nil
	}

	// 未认证入站：调试捕获开启且配额未满时，本地域未知账户和未配置域名
	// 都先应答 250 以便进入 DATA；DATA 结束后仍返回原 relay denied 拒绝
	// 响应（见 Data），邮件只保存到后台调试库。
	if domainPart != "" && s.debugCaptureAvailable() {
		kind := db.UnmatchedKindUnknownDomain
		if localDomain {
			kind = db.UnmatchedKindUnknownUser
		}
		s.rcpts = append(s.rcpts, to)
		s.debugRcpts = append(s.debugRcpts, debugRecipient{Address: to, Kind: kind})
		return nil
	}

	s.recordFail("中继访问被拒绝")
	return fmt.Errorf("relay access denied: %s", to)
}

// debugCaptureAvailable 判断调试捕获是否开启且配额仍有空间。设置读取
// 失败（如旧库未迁移）时按关闭处理，保持原有拒绝行为。
func (s *smtpSession) debugCaptureAvailable() bool {
	if s.backend == nil || s.backend.server == nil || s.backend.server.stores == nil {
		return false
	}
	settings, err := s.backend.server.stores.Unmatched.GetSettings()
	if err != nil {
		return false
	}
	return settings.Enabled && settings.UsedBytes < settings.QuotaBytes
}

func (s *smtpSession) localUserByEmail(email string) (*db.User, error) {
	return s.backend.server.stores.Users.GetByEmail(strings.TrimSpace(email))
}

// Data handles the message body and stores it for local recipients.
// External recipients (authenticated sessions only) are queued for
// outbound delivery.
func (s *smtpSession) Data(r io.Reader) error {
	if s.conn != nil {
		s.conn.Touch()
	}
	if len(s.rcpts) == 0 {
		s.recordFail("未指定收件人")
		return fmt.Errorf("no accepted recipients")
	}

	data, err := io.ReadAll(r)
	if err != nil {
		s.recordFail("读取邮件数据失败")
		return fmt.Errorf("failed to read message data: %w", err)
	}
	// 去重指纹基于入站原始数据计算（认证结果头写入前后保持一致）。
	contentHash := sha256.Sum256(data)

	var submitter string
	if s.authenticated && s.mode != smtpModeInbound {
		submitter = s.email
	}
	parsed, err := parseSubmittedMessage(data, submitter)
	if err != nil {
		s.recordFail("邮件格式或发件人无效")
		return err
	}

	// 入站发件人认证：结果写入邮件；外域仅标记，本域匿名发件人还必须
	// 有对齐的 SPF/DKIM 通过（见下方策略判断）。认证提交（本地用户）
	// 跳过；本地收件人与调试暂存收件人都需要校验。
	var inboundAuth *mailauth.Result
	if s.mode == smtpModeInbound && !s.authenticated && (len(s.localRcpts) > 0 || len(s.debugRcpts) > 0) && s.backend.server.authVerifier != nil {
		helo := ""
		if s.smtpConn != nil {
			helo = s.smtpConn.Hostname()
		}
		authRes := s.backend.server.authVerifier.Verify(context.Background(), data, net.ParseIP(s.clientIP), helo, s.from)
		parsed.authSPF = authRes.SPF
		parsed.authDKIM = authRes.DKIM
		parsed.authDMARC = authRes.DMARC
		parsed.authDetail = authRes.Detail
		if authRes.AlignedPass {
			if from, err := mailauth.FromHeaderAddresses(data); err == nil && len(from) == 1 {
				parsed.verifiedFrom = from[0].Address
			}
		}
		data = mailauth.PrependAuthenticationResults(data, authRes.Header)
		s.recordDetail(fmt.Sprintf("认证 SPF=%s DKIM=%s DMARC=%s", authRes.SPF, authRes.DKIM, authRes.DMARC))
		inboundAuth = &authRes
	}

	// 本地认证提交（网页之外：SMTP AUTH 直投本地收件人）：用发件域 DKIM
	// 私钥现签一封并写入可信 Authentication-Results，供要求 From 已认证的
	// 下游消费者使用（匿名入站不走这里，仍由上面的 SPF/DKIM/DMARC 校验）。
	// 签名/自验失败时按未认证处理，消息原样投递，不伪造 pass。
	if s.authenticated && s.mode != smtpModeInbound && len(s.localRcpts) > 0 {
		if at := strings.LastIndex(s.email, "@"); at >= 0 && at < len(s.email)-1 {
			domName := strings.ToLower(s.email[at+1:])
			if dom, derr := s.backend.server.stores.Domains.GetByName(domName); derr != nil {
				log.Printf("SMTP: 本地提交查不到发件域 %q: %v", domName, derr)
			} else if stamped, serr := outbound.SignAndStampLocalSubmission(data, s.email, dom, s.backend.server.cfg.Domain); serr != nil {
				log.Printf("SMTP: 本地提交签名/标记失败，按未认证处理: %v", serr)
			} else {
				data = stamped
				parsed.authDKIM = mailauth.ResultPass
				parsed.authDetail = "local submission: dkim=pass"
			}
		}
	}

	attTotal := attachmentSize(parsed)
	msgBytes := messageStorageSize(parsed, data)
	perCopyBytes := msgBytes + attTotal

	// 本域发件人保护必须在任何用户配额预扣和落库之前判定。策略拒收的
	// 邮件不投递给任何用户；若开启调试捕获且配额充足，仅留存管理员可见
	// 的调试副本（不改变对发件方的拒绝应答）。临时失败不留副本，避免
	// 发件方重试成功后调试信箱残留重复邮件。
	if inboundAuth != nil {
		action, reason, policyErr := evaluateInboundSenderPolicy(*inboundAuth, s.backend.server.stores.Domains.IsLocalDomain)
		if policyErr != nil {
			log.Printf("SMTP: 入站发件人策略查询本域失败: %v", policyErr)
		}
		if action != inboundSenderAllow {
			if action == inboundSenderReject {
				captured := s.captureAuthRejectedMessage(parsed, data, msgBytes, contentHash, perCopyBytes)
				s.recordDetail(fmt.Sprintf("入站认证拒收（%s），调试暂存%d", reason, captured))
			}
			s.recordFail(reason)
			return inboundSenderPolicyError(action)
		}
	}

	// 存储配额：按实际持久化内容计量（原始邮件 + 正文 + 附件），不只看
	// 附件。无附件邮件同样会写入 RawData/TextBody/HtmlBody，若不计费外部
	// 匿名发件人可无限投递耗尽共享磁盘。任一本地收件人配额不足则整封以
	// 452 临时失败拒收（发件方按退避重试），避免部分投递；总量在 DATA
	// 阶段才可知，无法在 RCPT 阶段按收件人拒绝。
	rcptUser, charged, qerr := s.reserveLocalQuota(perCopyBytes)
	if qerr != nil {
		return qerr
	}

	// 调试邮件预扣：先排除重试重复指纹，再按份数原子预扣配额。预扣失败
	// 只跳过调试暂存，不影响同一事务内的真实收件人投递；若整封只有调试
	// 收件人，Data 末尾仍返回原 451 relay denied 拒绝响应。
	pendingDebug, debugReserved := s.reserveDebugCopies(s.debugRcpts, contentHash, perCopyBytes)

	// Local recipients: classify into a target folder (INBOX by default),
	// then deliver the message.
	localDelivered := 0
	storedByUser := make(map[uint]int64, len(charged))
	forwardedUsers := make(map[uint]bool, len(s.localRcpts))
	autoRepliedUsers := make(map[uint]bool, len(s.localRcpts))
	for _, rcpt := range s.localRcpts {
		if _, reserved := rcptUser[rcpt]; !reserved {
			// 预扣阶段未覆盖的收件人（当时不存在）：跳过，避免绕过配额
			log.Printf("SMTP: recipient %s missing at quota reservation, skipping", rcpt)
			continue
		}
		user, err := s.localUserByEmail(rcpt)
		if err != nil {
			log.Printf("SMTP: recipient not found %s, skipping", rcpt)
			continue
		}
		folder := autoclassify.InboxFolder
		if classifier := s.backend.server.classifier; classifier != nil {
			folder = classifier.TargetFolder(user.ID, parsed.fromAddr, parsed.subject)
		}
		msg, stored, err := s.saveMessage(user.ID, folder, parsed, data, false)
		if err != nil {
			log.Printf("SMTP: failed to create message for %s: %v", rcpt, err)
			continue
		}
		storedByUser[user.ID] += stored
		log.Printf("SMTP: message delivered to %s (%s)", rcpt, folder)
		localDelivered++
		// 本地投递成功 → IMAP 新邮件推送（IDLE 客户端实时收到通知）
		if pusher := s.backend.server.pusher; pusher != nil && msg != nil {
			pusher.PushNewMessage(user.Username+"@"+user.Domain.Name, msg)
		}
		if forwarder := s.backend.server.forwarder; forwarder != nil && !forwardedUsers[user.ID] {
			forwardedUsers[user.ID] = true
			forwarder.Dispatch(user, forwardingMessage(parsed, data))
		}
		if replier := s.backend.server.autoReplier; replier != nil && !autoRepliedUsers[user.ID] {
			autoRepliedUsers[user.ID] = true
			replier.Dispatch(user, autoreply.Message{
				EnvelopeFrom: s.from,
				Subject:      parsed.subject,
				MessageID:    parsed.messageID,
				RawData:      data,
			})
		}
	}
	// 配额对账：退还预扣量中未真正落库的部分（收件人被删、落库失败、
	// 部分附件保存失败），保证配额与实际占用一致。
	s.reconcileQuota(charged, storedByUser)
	s.msgCount += localDelivered

	// 调试邮件暂存：仅写入后台调试库，不进入任何用户邮箱；失败的副本
	// 通过配额对账回退预扣量。
	debugCaptured := s.saveDebugCopies(pendingDebug, debugReserved, parsed, data, msgBytes)

	// External recipients: queue for outbound delivery.
	externalQueued := 0
	if len(s.externalRcpts) > 0 {
		ob := s.backend.server.outbound
		if ob == nil {
			s.recordFail("外部投递服务不可用")
			return fmt.Errorf("outbound delivery is unavailable")
		}
		maxRcpt := ob.MaxRecipients()
		if maxRcpt > 0 && len(s.externalRcpts) > maxRcpt {
			s.recordFail("外部收件人数量超出限制")
			return fmt.Errorf("too many external recipients: %d (max %d)", len(s.externalRcpts), maxRcpt)
		}
		for _, rcpt := range s.externalRcpts {
			if _, err := ob.Enqueue(s.user, s.email, rcpt, data); err != nil {
				s.recordFail("外发队列投递失败")
				return fmt.Errorf("failed to queue external recipient %s: %v", rcpt, err)
			}
			log.Printf("SMTP: external message queued for %s", rcpt)
			externalQueued++
		}
	}
	s.msgCount += externalQueued

	if s.authenticated && s.userID != 0 && s.mode != smtpModeInbound {
		// Sent 副本尽力而为：本地/外发投递已完成，不因配额回滚整封。
		// 与 IMAP APPEND 共用去重键，避免客户端发信后再 APPEND 产生重复。
		s.saveSentCopy(parsed, data, msgBytes, attTotal)
	}

	s.recordDetail(fmt.Sprintf("MAIL FROM:<%s> RCPT×%d 本地投递%d 外发%d 调试暂存%d",
		s.from, len(s.rcpts), localDelivered, externalQueued, debugCaptured))
	// 整封只有调试收件人时，对外仍返回与原先一致的 451 relay denied，
	// 不向发件方暴露地址是否存在/域名是否配置，也不返回投递成功。
	if len(s.localRcpts) == 0 && len(s.externalRcpts) == 0 && len(s.debugRcpts) > 0 {
		s.recordFail("中继访问被拒绝")
		return &smtp.SMTPError{
			Code:         451,
			EnhancedCode: smtp.EnhancedCode{4, 0, 0},
			Message:      fmt.Sprintf("relay access denied: %s", s.debugRcpts[0].Address),
		}
	}
	return nil
}

type parsedSMTPMessage struct {
	messageID   string
	fromAddr    string
	toAddr      string
	ccAddr      string
	subject     string
	textBody    string
	htmlBody    string
	hasCalendar bool
	date        time.Time
	attachments []*parsedAttachment
	// 入站认证结果（仅匿名入站本地投递填充）。
	authSPF      string
	authDKIM     string
	authDMARC    string
	authDetail   string
	verifiedFrom string
}

// parsedAttachment holds an extracted MIME attachment part.
type parsedAttachment struct {
	fileName    string
	contentType string
	data        []byte
}

func parseSMTPMessage(data []byte) (*parsedSMTPMessage, error) {
	return parseSubmittedMessage(data, "")
}

func parseSubmittedMessage(data []byte, submitter string) (*parsedSMTPMessage, error) {
	mr, err := mail.CreateReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to parse MIME message: %w", err)
	}

	header := mr.Header
	msg := &parsedSMTPMessage{}
	if submitter != "" {
		parser := netmail.AddressParser{WordDecoder: mailutil.NewWordDecoder()}
		from, err := parser.Parse(header.Get("From"))
		if header.FieldsByKey("From").Len() != 1 || err != nil || !mailutil.SameMailbox(from.Address, submitter) {
			return nil, &smtp.SMTPError{
				Code: 550, EnhancedCode: smtp.EnhancedCode{5, 7, 1},
				Message: "From header must contain only the authenticated mailbox",
			}
		}
		msg.fromAddr = from.Address
		msg.verifiedFrom = from.Address
		if from.Name != "" {
			msg.fromAddr = from.String()
		}
	} else {
		msg.fromAddr = mailutil.FormatAddressList(&header, "From")
	}
	msg.toAddr = mailutil.FormatAddressList(&header, "To")
	msg.ccAddr = mailutil.FormatAddressList(&header, "Cc")
	msg.subject, _ = header.Subject()
	msg.messageID, _ = header.MessageID()
	msg.date, _ = header.Date()
	if msg.date.IsZero() {
		msg.date = time.Now()
	}

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			log.Printf("SMTP: error reading MIME part: %v", err)
			break
		}

		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			contentType, params, _ := h.ContentType()
			buf, readErr := io.ReadAll(p.Body)
			if readErr != nil {
				log.Printf("SMTP: error reading inline part: %v", readErr)
				continue
			}
			charset := ""
			if cs, ok := params["charset"]; ok {
				charset = cs
			}
			decoded := mailutil.DecodeCharset(buf, charset)
			if strings.HasPrefix(contentType, "text/plain") {
				msg.textBody = decoded
			} else if strings.HasPrefix(contentType, "text/html") {
				msg.htmlBody = decoded
			} else if strings.HasPrefix(contentType, "text/calendar") {
				msg.hasCalendar = true
			}

		case *mail.AttachmentHeader:
			if ct, _, _ := h.ContentType(); strings.HasPrefix(strings.ToLower(ct), "text/calendar") {
				msg.hasCalendar = true
			}
			filename, _ := h.Filename()
			if filename == "" {
				filename = "unnamed_attachment"
			}
			contentType, _, _ := h.ContentType()
			buf, readErr := io.ReadAll(p.Body)
			if readErr != nil {
				log.Printf("SMTP: error reading attachment part: %v", readErr)
				continue
			}
			msg.attachments = append(msg.attachments, &parsedAttachment{
				fileName:    filename,
				contentType: contentType,
				data:        buf,
			})
		}
	}

	if msg.textBody == "" && msg.htmlBody == "" && !msg.hasCalendar {
		msg.textBody = string(data)
	}
	return msg, nil
}

// attachmentSize 汇总邮件附件总字节数（落盘 + 附件记录口径）。
func attachmentSize(parsed *parsedSMTPMessage) int64 {
	total := int64(0)
	for _, att := range parsed.attachments {
		total += int64(len(att.data))
	}
	return total
}

// messageStorageSize 返回一封邮件写入数据库正文列的字节数：
// RawData + TextBody + HtmlBody。三列都会实际持久化，必须计入配额，
// 否则无附件邮件可以绕过配额耗尽共享磁盘。
func messageStorageSize(parsed *parsedSMTPMessage, raw []byte) int64 {
	return db.MessageContentBytes(string(raw), parsed.textBody, parsed.htmlBody)
}

// forwardingMessage 把 SMTP 解析结果转换为转发模块使用的消息结构。
func forwardingMessage(parsed *parsedSMTPMessage, data []byte) forwarding.Message {
	attachments := make([]forwarding.Attachment, 0, len(parsed.attachments))
	for _, att := range parsed.attachments {
		attachments = append(attachments, forwarding.Attachment{
			FileName:    att.fileName,
			ContentType: att.contentType,
			Data:        att.data,
		})
	}
	return forwarding.Message{
		MessageID:    parsed.messageID,
		FromAddr:     parsed.fromAddr,
		ToAddr:       parsed.toAddr,
		CcAddr:       parsed.ccAddr,
		Subject:      parsed.subject,
		TextBody:     parsed.textBody,
		HtmlBody:     parsed.htmlBody,
		Date:         parsed.date,
		RawData:      data,
		AuthSPF:      parsed.authSPF,
		AuthDKIM:     parsed.authDKIM,
		AuthDMARC:    parsed.authDMARC,
		AuthDetail:   parsed.authDetail,
		VerifiedFrom: parsed.verifiedFrom,
		Attachments:  attachments,
	}
}

// reserveLocalQuota 为本地收件人预扣存储配额（TryReserveQuota 原子预扣，
// 防止并发投递绕过配额）。amount 是单份邮件实际持久化字节数（正文 +
// 附件）。任一收件人配额不足则回退全部已预扣量，并返回 452 临时失败
// （普通 error 会被 go-smtp 映射为 554 永久失败，语义错误）。
// 同一收件人重复 RCPT TO 时投递多份，预扣量按用户聚合且按份数计费。
// 返回 rcpt→userID 映射与各用户预扣量，供投递与对账使用。
func (s *smtpSession) reserveLocalQuota(amount int64) (map[string]uint, map[uint]int64, *smtp.SMTPError) {
	rcptUser := make(map[string]uint, len(s.localRcpts))
	quotaNeed := make(map[uint]int64, len(s.localRcpts))
	for _, rcpt := range s.localRcpts {
		user, err := s.localUserByEmail(rcpt)
		if err != nil {
			continue // 投递阶段同样会跳过
		}
		rcptUser[rcpt] = user.ID
		if amount > 0 {
			quotaNeed[user.ID] += amount
		}
	}
	if amount <= 0 {
		return rcptUser, nil, nil
	}
	charged := make(map[uint]int64, len(quotaNeed))
	for uid, amount := range quotaNeed {
		ok, err := s.backend.server.stores.Users.TryReserveQuota(uid, amount)
		if err != nil {
			s.refundQuota(charged)
			s.recordFail("配额检查失败")
			return nil, nil, &smtp.SMTPError{
				Code:         452,
				EnhancedCode: smtp.EnhancedCode{4, 3, 0},
				Message:      fmt.Sprintf("Temporary quota check failure: %v", err),
			}
		}
		if !ok {
			s.refundQuota(charged)
			log.Printf("SMTP: recipient over quota (needs %d bytes), rejecting message", amount)
			s.recordFail("收件人邮箱配额不足")
			return nil, nil, &smtp.SMTPError{
				Code:         452,
				EnhancedCode: smtp.EnhancedCode{4, 2, 2},
				Message:      "Insufficient system storage",
			}
		}
		charged[uid] = amount
	}
	return rcptUser, charged, nil
}

// refundQuota 回退预扣阶段已扣减的配额（整封拒收时保持原子性）。
func (s *smtpSession) refundQuota(charged map[uint]int64) {
	for uid, amount := range charged {
		_ = s.backend.server.stores.Users.UpdateUsedBytes(uid, -amount)
	}
}

// reconcileQuota 对账：退还预扣量中未真正落库的部分（收件人被删、落库
// 失败、部分附件保存失败），使配额与实际占用一致。
func (s *smtpSession) reconcileQuota(charged, storedByUser map[uint]int64) {
	for uid, amount := range charged {
		if refund := amount - storedByUser[uid]; refund > 0 {
			_ = s.backend.server.stores.Users.UpdateUsedBytes(uid, -refund)
		}
	}
}

func (s *smtpSession) smtpHelo() string {
	if s.smtpConn == nil {
		return ""
	}
	return s.smtpConn.Hostname()
}

// captureAuthRejectedMessage 在发件人认证策略最终拒收时，尽力保存管理员
// 可见的调试副本。调试关闭、配额不足或保存失败都不影响拒收结果，也绝不
// 回退为向用户投递。
func (s *smtpSession) captureAuthRejectedMessage(parsed *parsedSMTPMessage, data []byte, msgBytes int64, contentHash [32]byte, perCopyBytes int64) int {
	if !s.debugCaptureAvailable() {
		return 0
	}
	candidates := make([]debugRecipient, 0, len(s.localRcpts)+len(s.debugRcpts))
	for _, addr := range s.localRcpts {
		candidates = append(candidates, debugRecipient{Address: addr, Kind: db.UnmatchedKindSenderAuthFailed})
	}
	for _, rcpt := range s.debugRcpts {
		rcpt.Kind = db.UnmatchedKindSenderAuthFailed
		candidates = append(candidates, rcpt)
	}
	if len(candidates) == 0 {
		return 0
	}
	pending, reserved := s.reserveDebugCopies(candidates, contentHash, perCopyBytes)
	return s.saveDebugCopies(pending, reserved, parsed, data, msgBytes)
}

// reserveDebugCopies 按重试去重指纹筛选后，原子预扣全部调试副本配额。
func (s *smtpSession) reserveDebugCopies(candidates []debugRecipient, contentHash [32]byte, perCopyBytes int64) ([]debugRecipient, int64) {
	if len(candidates) == 0 {
		return nil, 0
	}
	seen := make(map[string]bool, len(candidates))
	pending := make([]debugRecipient, 0, len(candidates))
	for _, rcpt := range candidates {
		key := unmatchedDedupeKey(s.from, rcpt.Address, contentHash)
		if seen[key] {
			continue
		}
		seen[key] = true
		exists, err := s.backend.server.stores.Unmatched.ExistsDedupeKey(key)
		if err != nil {
			log.Printf("SMTP: 调试邮件查重失败 %s: %v", rcpt.Address, err)
			continue
		}
		if exists {
			log.Printf("SMTP: duplicate undeliverable message skipped for %s", rcpt.Address)
			continue
		}
		rcpt.DedupeKey = key
		pending = append(pending, rcpt)
	}
	if len(pending) == 0 {
		return nil, 0
	}
	total := perCopyBytes * int64(len(pending))
	if perCopyBytes > 0 && int64(len(pending)) > math.MaxInt64/perCopyBytes {
		total = math.MaxInt64
	}
	okReserve, err := s.backend.server.stores.Unmatched.TryReserveQuota(total)
	if err != nil {
		log.Printf("SMTP: 调试邮件配额预扣失败: %v", err)
		okReserve = false
	}
	if !okReserve {
		log.Printf("SMTP: 调试邮件存储配额不足，跳过暂存（%d 份）", len(pending))
		return nil, 0
	}
	return pending, total
}

// saveDebugCopies 保存已预扣配额的调试副本，并退还实际未落库部分的配额。
func (s *smtpSession) saveDebugCopies(pending []debugRecipient, reserved int64, parsed *parsedSMTPMessage, data []byte, msgBytes int64) int {
	if len(pending) == 0 {
		return 0
	}
	helo := s.smtpHelo()
	storedTotal := int64(0)
	captured := 0
	for _, rcpt := range pending {
		_, stored, err := s.saveUnmatchedMessage(rcpt, parsed, data, msgBytes, helo)
		if err != nil {
			log.Printf("SMTP: failed to save undeliverable message for %s: %v", rcpt.Address, err)
			continue
		}
		storedTotal += stored
		captured++
		log.Printf("SMTP: undeliverable message captured for %s (%s)", rcpt.Address, rcpt.Kind)
	}
	if refund := reserved - storedTotal; refund > 0 {
		if err := s.backend.server.stores.Unmatched.RefundQuota(refund); err != nil {
			log.Printf("SMTP: 调试邮件配额回退失败: %v", err)
		}
	}
	return captured
}

// unmatchedDedupeKey 计算调试邮件的去重指纹：信封发件人、信封收件人与
// 原始内容摘要（避免 451 重试造成重复入库占满配额）。
func unmatchedDedupeKey(envelopeFrom, envelopeTo string, contentHash [32]byte) string {
	h := sha256.New()
	h.Write([]byte(strings.ToLower(strings.TrimSpace(envelopeFrom))))
	h.Write([]byte{0})
	h.Write([]byte(strings.ToLower(strings.TrimSpace(envelopeTo))))
	h.Write([]byte{0})
	h.Write(contentHash[:])
	return hex.EncodeToString(h.Sum(nil))
}

// saveUnmatchedMessage 保存一封调试邮件副本及其附件。返回的 stored 是
// 实际计费字节数（正文列 + 成功落盘的附件）。
func (s *smtpSession) saveUnmatchedMessage(rcpt debugRecipient, parsed *parsedSMTPMessage, data []byte, baseSize int64, helo string) (*db.UnmatchedMessage, int64, error) {
	msg := &db.UnmatchedMessage{
		EnvelopeFrom: s.from,
		EnvelopeTo:   rcpt.Address,
		Kind:         rcpt.Kind,
		ClientIP:     s.clientIP,
		Helo:         helo,
		MessageID:    parsed.messageID,
		FromAddr:     parsed.fromAddr,
		ToAddr:       parsed.toAddr,
		CcAddr:       parsed.ccAddr,
		Subject:      parsed.subject,
		TextBody:     parsed.textBody,
		HtmlBody:     parsed.htmlBody,
		RawData:      string(data),
		SizeBytes:    baseSize,
		AuthSPF:      parsed.authSPF,
		AuthDKIM:     parsed.authDKIM,
		AuthDMARC:    parsed.authDMARC,
		AuthDetail:   parsed.authDetail,
		DedupeKey:    rcpt.DedupeKey,
	}
	unmatchedStore := s.backend.server.stores.Unmatched
	if err := unmatchedStore.CreateMessage(msg); err != nil {
		return nil, 0, err
	}

	savedAttachments := int64(0)
	for _, att := range parsed.attachments {
		if s.backend.server.storage == nil {
			log.Printf("SMTP: attachment storage unavailable, dropping %s", att.fileName)
			continue
		}
		relPath, err := s.backend.server.storage.Save(att.fileName, att.data)
		if err != nil {
			log.Printf("SMTP: failed to save undeliverable attachment %s: %v", att.fileName, err)
			continue
		}
		rec := &db.UnmatchedAttachment{
			UnmatchedMessageID: msg.ID,
			FileName:           att.fileName,
			FilePath:           relPath,
			ContentType:        att.contentType,
			FileSize:           int64(len(att.data)),
		}
		if err := unmatchedStore.AddAttachment(rec); err != nil {
			log.Printf("SMTP: failed to create undeliverable attachment record: %v", err)
			_ = s.backend.server.storage.Delete(relPath)
			continue
		}
		savedAttachments += rec.FileSize
	}

	total := baseSize + savedAttachments
	if total != msg.SizeBytes {
		if err := unmatchedStore.UpdateMessageSize(msg.ID, total); err != nil {
			log.Printf("SMTP: failed to update undeliverable message size: %v", err)
		} else {
			msg.SizeBytes = total
		}
	}
	return msg, total, nil
}

// buildMessage 根据解析结果构造待落库的邮件记录。
func (s *smtpSession) buildMessage(userID uint, folder string, parsed *parsedSMTPMessage, data []byte, read bool) *db.Message {
	return &db.Message{
		UserID:       userID,
		MessageID:    parsed.messageID,
		Folder:       folder,
		FromAddr:     parsed.fromAddr,
		ToAddr:       parsed.toAddr,
		CcAddr:       parsed.ccAddr,
		Subject:      parsed.subject,
		TextBody:     parsed.textBody,
		HtmlBody:     parsed.htmlBody,
		RawData:      string(data),
		SizeBytes:    messageStorageSize(parsed, data),
		AuthSPF:      parsed.authSPF,
		AuthDKIM:     parsed.authDKIM,
		AuthDMARC:    parsed.authDMARC,
		AuthDetail:   parsed.authDetail,
		VerifiedFrom: parsed.verifiedFrom,
		IsRead:       read,
		IsFlagged:    false,
		Date:         parsed.date,
	}
}

// saveAttachments 落盘附件并建立记录（不计邮件正文本体配额），返回实际
// 成功保存的附件字节数。
func (s *smtpSession) saveAttachments(messageID uint, parsed *parsedSMTPMessage) int64 {
	var stored int64
	for _, att := range parsed.attachments {
		if s.backend.server.storage == nil {
			log.Printf("SMTP: attachment storage unavailable, dropping %s", att.fileName)
			continue
		}
		relPath, err := s.backend.server.storage.Save(att.fileName, att.data)
		if err != nil {
			log.Printf("SMTP: failed to save attachment %s: %v", att.fileName, err)
			continue
		}
		rec := &db.Attachment{
			MessageID:   messageID,
			FileName:    att.fileName,
			FilePath:    relPath,
			ContentType: att.contentType,
			FileSize:    int64(len(att.data)),
		}
		if err := s.backend.server.stores.Attachments.Create(rec); err != nil {
			log.Printf("SMTP: failed to create attachment record: %v", err)
			_ = s.backend.server.storage.Delete(relPath)
			continue
		}
		stored += int64(len(att.data))
	}
	return stored
}

// saveMessage 存储一封邮件及其附件。配额由调用方预扣并对账：本函数返回
// 实际落库的总字节数（邮件记录 SizeBytes + 附件），调用方据此退还未落库
// 的预扣量；Mails.Create 失败时附件尚未处理，调用方应退还全部预扣量。
func (s *smtpSession) saveMessage(userID uint, folder string, parsed *parsedSMTPMessage, data []byte, read bool) (*db.Message, int64, error) {
	msg := s.buildMessage(userID, folder, parsed, data, read)
	if err := s.backend.server.stores.Mails.Create(msg); err != nil {
		return nil, 0, err
	}
	stored := msg.SizeBytes + s.saveAttachments(msg.ID, parsed)
	return msg, stored, nil
}

// saveSentCopy 保存认证提交的 Sent 副本，并与 IMAP APPEND 去重。
// 尽力而为：失败只记录日志，不影响已完成的实际投递。
func (s *smtpSession) saveSentCopy(parsed *parsedSMTPMessage, data []byte, msgBytes, attTotal int64) {
	stores := s.backend.server.stores
	userID := s.userID
	sentTotal := msgBytes + attTotal

	existing, err := stores.Mails.FindSentDuplicate(userID, parsed.messageID, parsed.fromAddr, parsed.toAddr, parsed.ccAddr)
	if err == nil {
		if existing.SentDedupeKey == nil {
			// 历史重复副本不修改，也不再新增第三封。
			log.Printf("SMTP: duplicate sent copy skipped for %s (existing id=%d)", s.email, existing.ID)
			return
		}
		// APPEND 先落库（带去重键）：升级为带服务器签名/附件的副本。
		s.upgradeSentCopy(existing, parsed, data, 0, sentTotal)
		return
	}
	if !errors.Is(err, store.ErrRecordNotFound) {
		log.Printf("SMTP: sent duplicate check for %s failed: %v", s.email, err)
		return
	}

	ok, qerr := stores.Users.TryReserveQuota(userID, sentTotal)
	if qerr != nil {
		log.Printf("SMTP: quota check for sent copy of %s failed: %v", s.email, qerr)
		return
	}
	if !ok {
		log.Printf("SMTP: sender %s over quota, skipping sent copy", s.email)
		return
	}
	reserved := sentTotal

	msg := s.buildMessage(userID, "Sent", parsed, data, true)
	saved, created, err := stores.Mails.CreateSentIfAbsent(msg)
	if err != nil {
		s.refundSentQuota(reserved)
		log.Printf("SMTP: failed to save sent copy for %s: %v", s.email, err)
		return
	}
	if !created {
		if saved.SentDedupeKey == nil {
			s.refundSentQuota(reserved)
			log.Printf("SMTP: duplicate sent copy skipped for %s (existing id=%d)", s.email, saved.ID)
			return
		}
		// 与 IMAP APPEND 并发：预扣的是整封配额，升级已有副本后统一对账。
		s.upgradeSentCopy(saved, parsed, data, reserved, sentTotal)
		return
	}

	stored := saved.SizeBytes + s.saveAttachments(saved.ID, parsed)
	s.refundSentQuota(reserved - stored)
}

// upgradeSentCopy 把并发先到的 IMAP APPEND Sent 副本更新为服务器签名
// 版本。reserved 是为本次操作新预扣的配额（预检查重路径为 0，并发冲突
// 路径为整封 sentTotal）。已有附件的历史/异常副本不覆盖。
func (s *smtpSession) upgradeSentCopy(existing *db.Message, parsed *parsedSMTPMessage, data []byte, reserved, sentTotal int64) {
	stores := s.backend.server.stores
	atts, err := stores.Attachments.ListByMessage(existing.ID)
	if err != nil {
		s.refundSentQuota(reserved)
		log.Printf("SMTP: failed to inspect sent copy attachments id=%d: %v", existing.ID, err)
		return
	}
	if len(atts) > 0 {
		s.refundSentQuota(reserved)
		return
	}

	oldTotal := existing.SizeBytes
	if reserved == 0 {
		need := sentTotal - oldTotal
		if need > 0 {
			ok, qerr := stores.Users.TryReserveQuota(s.userID, need)
			if qerr != nil {
				log.Printf("SMTP: quota check for sent copy upgrade of %s failed: %v", s.email, qerr)
				return
			}
			if !ok {
				log.Printf("SMTP: sender %s over quota, keeping appended sent copy", s.email)
				return
			}
			reserved = need
		}
	}

	updated := s.buildMessage(s.userID, "Sent", parsed, data, true)
	if err := stores.Mails.ReplaceSentCopyContent(existing.ID, updated); err != nil {
		s.refundSentQuota(reserved)
		log.Printf("SMTP: failed to update appended sent copy for %s: %v", s.email, err)
		return
	}
	stored := updated.SizeBytes + s.saveAttachments(existing.ID, parsed)
	s.refundSentQuota(oldTotal + reserved - stored)
}

func (s *smtpSession) refundSentQuota(amount int64) {
	if amount <= 0 {
		return
	}
	if err := s.backend.server.stores.Users.UpdateUsedBytes(s.userID, -amount); err != nil {
		log.Printf("SMTP: refund sent quota for %s failed: %v", s.email, err)
	}
}

// Reset clears the session state for the next message on the same connection.
func (s *smtpSession) Reset() {
	s.from = ""
	s.rcpts = s.rcpts[:0]
	s.localRcpts = s.localRcpts[:0]
	s.externalRcpts = s.externalRcpts[:0]
	s.debugRcpts = s.debugRcpts[:0]
}

// Logout is called when the SMTP connection is closed.
func (s *smtpSession) Logout() error {
	s.writeProtocolLog()
	if s.conn != nil {
		s.conn.Close()
	}
	return nil
}

// writeProtocolLog 汇总本会话状态写入协议调用日志（供后台分析攻击/滥用）。
func (s *smtpSession) writeProtocolLog() {
	success := s.failReason == ""
	detail := strings.Join(s.detailParts, "; ")
	username := s.authUsername
	if username == "" && s.email != "" {
		username = s.email
	}
	if detail == "" {
		if s.authTried {
			if s.authOK {
				detail = "AUTH 成功"
			} else {
				detail = "AUTH 失败"
			}
		} else if success {
			detail = "连接建立，无邮件操作"
		}
	}
	if success && s.authTried && !s.authOK {
		success = false
	}

	entry := &db.ProtocolLog{
		Protocol:   db.ProtocolSMTP,
		Port:       s.port,
		ClientIP:   s.clientIP,
		Username:   username,
		Success:    success,
		FailReason: s.failReason,
		Detail:     detail,
		MsgCount:   s.msgCount,
		DurationMs: time.Since(s.startedAt).Milliseconds(),
		CreatedAt:  time.Now(),
	}
	if err := s.backend.server.stores.ProtocolLogs.Create(entry); err != nil {
		log.Printf("SMTP: 写入协议日志失败: %v", err)
	}
}
