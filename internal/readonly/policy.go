package readonly

import (
	"errors"
	"regexp"
	"strings"
)

type Column struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Nullable bool   `json:"nullable"`
	Key      string `json:"key,omitempty"`
	Comment  string `json:"comment,omitempty"`
}

func quoteIdentifier(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

var identifier = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_]{0,63}$`)
var wordBoundary = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func normalizedName(name string) string {
	return strings.ToLower(wordBoundary.ReplaceAllString(name, "${1}_${2}"))
}

var secrets = regexp.MustCompile(`password|passwd|pwd|passphrase|secret|token|credential|privatekey|apikey|accesskey|appkey|signkey|authkey|keymaterial|encryptionkey|mnemonic|seedphrase|recoverycode|otpcode|verificationcode|sessionid|cookie|authorization|bearer|salt|webhook|authcode|securitycode|passcode|recoverykey|signingkey|encryptioniv|paymentlink|paymenturl|paylink|payurl|密码|密钥|令牌|私钥|验证码`)
var hiddenTables = regexp.MustCompile(`(^|_)(config|settings?|credentials?|secrets?|sessions?|tokens?|keystore|keys?|verification_codes?|auth|logs?|audit|outbox)(_|$)`)
var hiddenColumns = regexp.MustCompile(`(^|_)(pass|auth|key|signature|sign|seed|jwt|otp|totp|pin|hash|email|mail|phone|mobile|tel|ip|payload|request|response|headers?|body|raw|json|snapshot|config|data|extra|params|content|metadata|ext|code_verifier|id_card|real_name|bank_account)(_|$)|邮箱|手机号|身份证`)

func sensitive(name string) bool {
	return secrets.MatchString(strings.ReplaceAll(strings.ToLower(name), "_", ""))
}

func VisibleTable(name string) bool {
	return identifier.MatchString(name) && !sensitive(name) && !hiddenTables.MatchString(normalizedName(name))
}

func visibleField(name string) bool {
	return identifier.MatchString(name) && !sensitive(name) && !hiddenColumns.MatchString(normalizedName(name))
}

func SafeColumn(c Column) bool {
	if !visibleField(c.Name) || sensitive(c.Comment) || hiddenColumns.MatchString(normalizedName(c.Comment)) {
		return false
	}
	switch strings.ToLower(c.Type) {
	case "json", "blob", "tinyblob", "mediumblob", "longblob", "binary", "varbinary", "geometry", "longtext", "mediumtext":
		return false
	}
	return true
}

var ErrNoTable = errors.New("该表不存在、没有可读字段或受到保护，请用 list_tables 核对当前连接的权限")
