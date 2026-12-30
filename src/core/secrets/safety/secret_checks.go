package safety

import (
	"context"
)

type SecretChecker func(ctx context.Context, fieldName string) (isSecret bool)

var checkers = make([]SecretChecker, 0)

func RegisterChecker(checker SecretChecker) {
	checkers = append(checkers, checker)
}

func IsSecretField(ctx context.Context, fieldName string) bool {
	for _, checker := range checkers {
		if checker(ctx, fieldName) {
			return true
		}
	}
	return false
}

func normalizeFieldName(buf []byte, fieldName string) []byte {
	for i := 0; i < len(fieldName); i++ {
		c := fieldName[i]
		switch {
		case c >= 'A' && c <= 'Z':
			buf = append(buf, c+('a'-'A'))
		case (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.':
			buf = append(buf, c)
		}
	}
	return buf
}

var secretFields = map[string]struct{}{
	// Authentication
	"password":        {},
	"passwordconfirm": {},
	"passwordhash":    {},
	"passwd":          {},
	"passcode":        {},
	"pin":             {},
	"otp":             {},

	// Tokens & keys
	"token":        {},
	"accesstoken":  {},
	"refreshtoken": {},
	"idtoken":      {},
	"apitoken":     {},
	"auth":         {},
	"authkey":      {},
	"authcode":     {},
	"authtoken":    {},
	"secret":       {},
	"secretkey":    {},
	"apikey":       {},
	"appkey":       {},
	"privatekey":   {},
	"publickey":    {}, // sometimes still sensitive
	"sshkey":       {},
	"cert":         {},
	"certificate":  {},
	"keystore":     {},
	"truststore":   {},

	// Database credentials
	"dbpassword": {},
	"dbpasswd":   {},
	"dbuser":     {}, // username may be less sensitive, but can still be protected
	"dbusername": {},
	"dbtoken":    {},

	// Cloud/service credentials
	"awsaccesskeyid":     {},
	"awssecretaccesskey": {},
	"awstoken":           {},
	"azureclientsecret":  {},
	"azuretenantid":      {},
	"gcloudkey":          {},
	"gcpkey":             {},
	"serviceaccountkey":  {},
	"serviceaccountjson": {},
	"slacktoken":         {},
	"slackapikey":        {},
	"pat":                {}, // personal access token
	"ghpat":              {}, // GitHub PAT
	"gitlabtoken":        {},

	// Encryption keys
	"encryptionkey": {},
	"cryptokey":     {},
	"jwtsecret":     {},
	"hmacsecret":    {},
	"salt":          {},
	"pepper":        {},

	// Misc
	"sessionid":           {},
	"sessiontoken":        {},
	"cookie":              {},
	"csrf":                {},
	"csrftoken":           {},
	"csrfmiddlewaretoken": {},
}

func init() {
	RegisterChecker(func(ctx context.Context, fieldName string) (isSecret bool) {
		var stackBuf [64]byte
		norm := normalizeFieldName(stackBuf[:0], fieldName)
		_, isSecret = secretFields[string(norm)]
		return isSecret
	})
}
