package handlers

import (
	"encoding/json/v2"
	"strings"
	"testing"

	"noah/apps/apigw/data/schema"
)

func TestSensitiveFieldsOmittedFromJSON(t *testing.T) {
	userBytes, err := json.Marshal(schema.User{
		LoginName: "octocat",
		Password:  "super-secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(userBytes), "super-secret-password") || strings.Contains(string(userBytes), "Password") {
		t.Fatalf("User.Password leaked in JSON: %s", string(userBytes))
	}

	keyBytes, err := json.Marshal(schema.Key{
		Title:  "prod",
		Vendor: "openai",
		Token:  "sk-secret-token-value",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(keyBytes), "sk-secret-token-value") || strings.Contains(string(keyBytes), "Token") {
		t.Fatalf("Key.Token leaked in JSON: %s", string(keyBytes))
	}
}

func TestCryptoRandStr(t *testing.T) {
	a, err := cryptoRandStr(32)
	if err != nil {
		t.Fatalf("cryptoRandStr failed: %v", err)
	}
	b, err := cryptoRandStr(32)
	if err != nil {
		t.Fatalf("cryptoRandStr failed: %v", err)
	}
	if len(a) != 32 || len(b) != 32 {
		t.Fatalf("unexpected lengths: %d, %d", len(a), len(b))
	}
	if a == b {
		t.Fatalf("expected distinct random keys, got identical %q", a)
	}
}
