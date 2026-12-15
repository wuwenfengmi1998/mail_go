package smtp_server

import (
	"mail_go/internal/mailauth"

	"github.com/emersion/go-smtp"
)

type inboundSenderAction int

const (
	inboundSenderAllow inboundSenderAction = iota
	inboundSenderReject
	inboundSenderTemporary
)

// evaluateInboundSenderPolicy 执行匿名入站邮件的本地域保护：
//   - From 无法可靠解析时拒收，避免畸形头绕过本域判断；
//   - 外域邮件放行（由 tag 模式仅写入认证结果）；
//   - From 域属于已配置本地域时，必须有对齐的 SPF 或 DKIM 通过；
//   - 暂时无法判定时返回临时失败请对方重试，不永久拒收。
func evaluateInboundSenderPolicy(res mailauth.Result, isLocalDomain func(string) (bool, error)) (inboundSenderAction, string, error) {
	if res.FromMalformed {
		return inboundSenderReject, "From 头无法解析", nil
	}
	local := false
	for _, domain := range res.FromDomains {
		ok, err := isLocalDomain(domain)
		if err != nil {
			return inboundSenderTemporary, "本域查询失败", err
		}
		if ok {
			local = true
			break
		}
	}
	if !local {
		return inboundSenderAllow, "", nil
	}
	if len(res.FromDomains) != 1 {
		return inboundSenderReject, "From 包含多个地址", nil
	}
	if res.AlignedPass {
		return inboundSenderAllow, "", nil
	}
	if res.Inconclusive {
		return inboundSenderTemporary, "认证暂时不可用", nil
	}
	return inboundSenderReject, "本域发件人未通过认证", nil
}

func inboundSenderPolicyError(action inboundSenderAction) *smtp.SMTPError {
	if action == inboundSenderTemporary {
		return &smtp.SMTPError{
			Code:         451,
			EnhancedCode: smtp.EnhancedCode{4, 7, 1},
			Message:      "sender authentication temporarily unavailable, please try again later",
		}
	}
	return &smtp.SMTPError{
		Code:         550,
		EnhancedCode: smtp.EnhancedCode{5, 7, 1},
		Message:      "message rejected by sender authentication policy",
	}
}
