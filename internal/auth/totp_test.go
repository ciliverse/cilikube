package auth

import (
	"encoding/base32"
	"net/url"
	"testing"
	"time"
)

func TestTOTPRoundTrip(t *testing.T) {
	secret, err := GenerateTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	code := totpAt(key, now.Unix()/30)
	if !ValidateTOTP(secret, code, now) {
		t.Fatalf("code %s rejected", code)
	}
}

func TestAuthenticatorURIEscapesAccountAndIssuer(t *testing.T) {
	label := "alice?issuer=other&secret=extra/path#fragment"
	uri, err := url.Parse(TOTPAuthURL("Team & Lab", label, "EXAMPLE"))
	if err != nil || uri.Scheme != "otpauth" || uri.Host != "totp" || uri.Fragment != "" || uri.Path != "/Team & Lab:"+label {
		t.Fatal("incorrect authenticator URI")
	}
	q := uri.Query()
	if len(q["secret"]) != 1 || q.Get("secret") != "EXAMPLE" || q.Get("issuer") != "Team & Lab" || q.Get("period") != "30" || q.Get("digits") != "6" {
		t.Fatal("incorrect authenticator parameters")
	}
}
