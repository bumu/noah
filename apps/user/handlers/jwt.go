package handlers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"strconv"
	"strings"
	"time"
)

var (
	errInvalidToken = errors.New("invalid token")
	errExpiredToken = errors.New("expired token")
	errEmptySecret  = errors.New("session secret is not configured")
)

type jwtHeader struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
}

type sessionClaims struct {
	JTI      string `json:"jti"`
	Sub      string `json:"sub"`
	GitHubID int64  `json:"github_id"`
	Username string `json:"username"`
	Iat      int64  `json:"iat"`
	Exp      int64  `json:"exp"`
}

func randomToken(byteLen int) (string, error) {
	buf := make([]byte, byteLen)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func signHS256(secret, signingInput string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(signingInput))
	return mac.Sum(nil)
}

func signSessionJWT(secret string, claims sessionClaims) (string, error) {
	if secret == "" {
		return "", errEmptySecret
	}

	headerBytes, err := json.Marshal(jwtHeader{Alg: "HS256", Typ: "JWT"})
	if err != nil {
		return "", err
	}
	payloadBytes, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	encodedHeader := base64.RawURLEncoding.EncodeToString(headerBytes)
	encodedPayload := base64.RawURLEncoding.EncodeToString(payloadBytes)
	signingInput := encodedHeader + "." + encodedPayload
	sig := base64.RawURLEncoding.EncodeToString(signHS256(secret, signingInput))

	return signingInput + "." + sig, nil
}

func verifySessionJWT(secret, token string, now time.Time, allowExpired bool) (*sessionClaims, error) {
	if secret == "" {
		return nil, errEmptySecret
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errInvalidToken
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errInvalidToken
	}
	var header jwtHeader
	if err := json.Unmarshal(headerBytes, &header); err != nil {
		return nil, errInvalidToken
	}
	if header.Alg != "HS256" {
		return nil, errInvalidToken
	}

	gotSig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil, errInvalidToken
	}
	expectedSig := signHS256(secret, parts[0]+"."+parts[1])
	if !hmac.Equal(gotSig, expectedSig) {
		return nil, errInvalidToken
	}

	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errInvalidToken
	}
	var claims sessionClaims
	if err := json.Unmarshal(payloadBytes, &claims); err != nil {
		return nil, errInvalidToken
	}
	if claims.JTI == "" || claims.Sub == "" {
		return nil, errInvalidToken
	}
	if !allowExpired && claims.Exp <= now.Unix() {
		return nil, errExpiredToken
	}

	return &claims, nil
}

type oauthStatePayload struct {
	Nonce    string `json:"n"`
	Exp      int64  `json:"e"`
	Redirect string `json:"r,omitempty"`
}

func signOAuthStateCookie(secret, nonce string, exp int64, redirect string) string {
	raw, _ := json.Marshal(oauthStatePayload{
		Nonce:    nonce,
		Exp:      exp,
		Redirect: redirect,
	})
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sig := hex.EncodeToString(signHS256(secret, "oauth_state:"+encoded))
	return encoded + "." + sig
}

func parseOAuthStateCookie(secret, cookieVal string, now time.Time) (*oauthStatePayload, bool) {
	if secret == "" || cookieVal == "" {
		return nil, false
	}

	parts := strings.Split(cookieVal, ".")
	if len(parts) == 2 {
		encoded, sigHex := parts[0], parts[1]
		gotSig, err := hex.DecodeString(sigHex)
		if err != nil {
			return nil, false
		}
		expectedSig := signHS256(secret, "oauth_state:"+encoded)
		if !hmac.Equal(gotSig, expectedSig) {
			return nil, false
		}
		raw, err := base64.RawURLEncoding.DecodeString(encoded)
		if err != nil {
			return nil, false
		}
		var payload oauthStatePayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return nil, false
		}
		if payload.Nonce == "" || payload.Exp <= now.Unix() {
			return nil, false
		}
		return &payload, true
	}

	// Backward compatibility with legacy nonce.exp.sig format.
	if len(parts) == 3 {
		cookieNonce, expStr, sigHex := parts[0], parts[1], parts[2]
		exp, err := strconv.ParseInt(expStr, 10, 64)
		if err != nil || exp <= now.Unix() {
			return nil, false
		}
		gotSig, err := hex.DecodeString(sigHex)
		if err != nil {
			return nil, false
		}
		expectedSig := signHS256(secret, "oauth_state:"+cookieNonce+"."+expStr)
		if !hmac.Equal(gotSig, expectedSig) {
			return nil, false
		}
		return &oauthStatePayload{Nonce: cookieNonce, Exp: exp}, true
	}

	return nil, false
}

func verifyOAuthStateCookie(secret, cookieVal, queryState string, now time.Time) (*oauthStatePayload, bool) {
	if queryState == "" {
		return nil, false
	}
	payload, ok := parseOAuthStateCookie(secret, cookieVal, now)
	if !ok {
		return nil, false
	}
	if subtle.ConstantTimeCompare([]byte(queryState), []byte(payload.Nonce)) != 1 {
		return nil, false
	}
	return payload, true
}
