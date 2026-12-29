package memgate

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
)

var sensitive = regexp.MustCompile(`[\w.+-]+@[\w-]+(?:\.[\w-]+)+|\b\d{1,3}(?:\.\d{1,3}){3}\b|\b[\w-]+(?:\.[\w-]+)*\.internal\b`)

// Redact 脱敏一个用例。names 是需要替换的已知名称（租户、命名空间）。
// token 决定替换成什么：Pseudonym 保留“同一个还是不同”的关系，MaskAll 不保留。
func Redact(c Case, names []string, token func(string) string) (Case, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return Case{}, err
	}
	pairs := make([]string, 0, len(names)*2)
	for _, n := range names {
		pairs = append(pairs, n, token(n))
	}
	s := strings.NewReplacer(pairs...).Replace(string(raw))
	s = sensitive.ReplaceAllStringFunc(s, token)
	var out Case
	err = json.Unmarshal([]byte(s), &out)
	return out, err
}

// Pseudonym 用带密钥的摘要生成稳定代号；密钥不进仓库。
// 代号只用字母，避免混进数字后干扰“数值是否在引文里”的检查。
func Pseudonym(key []byte) func(string) string {
	return func(s string) string {
		m := hmac.New(sha256.New, key)
		m.Write([]byte(s))
		h := hex.EncodeToString(m.Sum(nil))[:12]
		return "x" + strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return 'g' + (r - '0')
			}
			return r
		}, h)
	}
}

func MaskAll(string) string { return "REDACTED" }
