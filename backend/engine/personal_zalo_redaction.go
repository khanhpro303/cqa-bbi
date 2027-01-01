package engine

import "regexp"

var personalZaloSecretPattern = regexp.MustCompile(`(?i)(?:\b(?:otp|mã xác thực|mã đăng nhập)\s*[:=]?\s*[0-9]{4,10}\b|\b(?:password|mật khẩu|token|api[_ -]?key)\s*[:=]\s*[^\s,;]+|\bbearer\s+[A-Za-z0-9._~+/=-]{12,})`)

// PersonalZaloSecretHidden stands where a secret was.
const PersonalZaloSecretHidden = "[Đã ẩn thông tin xác thực]"

// RedactPersonalZaloSecrets masks common credentials before a chat reaches AI.
func RedactPersonalZaloSecrets(text string) string {
	return personalZaloSecretPattern.ReplaceAllString(text, PersonalZaloSecretHidden)
}
