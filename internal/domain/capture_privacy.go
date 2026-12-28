package domain

import (
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/url"
	"strconv"
	"strings"
)

// AppendCaptureProxySecrets builds private redaction input. Never publish the
// returned slice or attach it to a Session, Task, public error or archive.
func AppendCaptureProxySecrets(values []string, proxy *RuntimeProxy, relayAddresses ...string) []string {
	if proxy == nil || proxy.Username == "" && proxy.Password == "" {
		return values
	}
	values = appendCaptureSecretForms(values, relayAddresses...)
	values = appendCaptureSecretForms(values, proxy.Username, proxy.Password, proxy.Username+":"+proxy.Password, proxy.Server)
	if endpoint, err := ParseProxyServer(proxy.Server); err == nil {
		values = appendCaptureSecretForms(values, endpoint.Canonical(), net.JoinHostPort(endpoint.Host, strconv.Itoa(endpoint.Port)))
	}
	return values
}

func appendCaptureSecretForms(values []string, secrets ...string) []string {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		raw := []byte(secret)
		hexText := hex.EncodeToString(raw)
		values = append(values, secret, base64.RawStdEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw),
			hexText, strings.ToUpper(hexText), url.PathEscape(secret), url.QueryEscape(secret))
	}
	return values
}
