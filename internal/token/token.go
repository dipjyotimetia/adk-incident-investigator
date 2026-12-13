// Package token binds an approval to the exact remediation arguments.
// The execute node signs; the remediation API verifies. Claude never sees the key.
package token

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// TTL is how long a signed approval remains acceptable.
const TTL = 15 * time.Minute

// CanonicalArgs is the stable JSON encoding of an argument map.
// encoding/json sorts map keys.
func CanonicalArgs(args map[string]any) string {
	if args == nil {
		args = map[string]any{}
	}
	b, err := json.Marshal(args)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// ArgsHash is the hex SHA-256 of the canonical arguments.
func ArgsHash(args map[string]any) string {
	sum := sha256.Sum256([]byte(CanonicalArgs(args)))
	return hex.EncodeToString(sum[:])
}

// Sign returns v1.<expiry unix>.<hex hmac> over incident, action, args hash and expiry.
func Sign(secret []byte, incident, action string, args map[string]any, now time.Time) string {
	exp := now.Add(TTL).Unix()
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signedPayload(incident, action, ArgsHash(args), exp)))
	return fmt.Sprintf("v1.%d.%s", exp, hex.EncodeToString(mac.Sum(nil)))
}

// Verify reports whether token matches the incident, action and args and has not expired.
func Verify(secret []byte, token, incident, action string, args map[string]any, now time.Time) error {
	rest, ok := strings.CutPrefix(token, "v1.")
	if !ok {
		return fmt.Errorf("approval token is malformed")
	}
	expRaw, sig, ok := strings.Cut(rest, ".")
	if !ok || expRaw == "" || sig == "" || strings.Contains(sig, ".") {
		return fmt.Errorf("approval token is malformed")
	}
	exp, err := strconv.ParseInt(expRaw, 10, 64)
	if err != nil {
		return fmt.Errorf("approval token expiry is malformed")
	}
	if now.Unix() > exp {
		return fmt.Errorf("approval token expired")
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(signedPayload(incident, action, ArgsHash(args), exp)))
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(want), []byte(sig)) {
		return fmt.Errorf("approval token does not match the action arguments")
	}
	return nil
}

func signedPayload(incident, action, argsHash string, exp int64) string {
	return incident + "\n" + action + "\n" + argsHash + "\n" + strconv.FormatInt(exp, 10)
}
