package handlers

import (
	"crypto/rand"
	"math/big"
	"net/http"

	"noah/apps/apigw/data/schema"
	userv1 "noah/gen/go/user/v1"

	"github.com/go-chi/render"
)

// Refer: https://google.aip.dev/131
func (desp registerDeps) GetKey(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("get key"))
}

func (deps registerDeps) ListKeys(w http.ResponseWriter, r *http.Request) {
	offset := 0
	limit := 10

	keys, err := deps.KeyRepo.List(r.Context(), limit, offset)
	if err != nil {
		http.Error(w, "get key error", http.StatusInternalServerError)
		return
	}

	render.JSON(w, r, &keys)
}

func (deps registerDeps) CreateKeys(w http.ResponseWriter, r *http.Request) {
	suffix, err := cryptoRandStr(32)
	if err != nil {
		http.Error(w, "failed to generate key", http.StatusInternalServerError)
		return
	}
	skey := "sk-" + suffix

	entity := schema.Key{
		Title:  "test",
		Vendor: "openai",
		Token:  skey,
	}

	if err := deps.KeyRepo.Create(r.Context(), &entity); err != nil {
		http.Error(w, "create key error", http.StatusInternalServerError)
		return
	}

	resp := userv1.UserKeyResponse{}
	resp.Status = skey

	render.JSON(w, r, &resp)
}

func (deps registerDeps) UpdateKey(w http.ResponseWriter, r *http.Request) {
}

func (deps registerDeps) DeleteKey(w http.ResponseWriter, r *http.Request) {
}

const keyAlphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func cryptoRandStr(n int) (string, error) {
	b := make([]byte, n)
	max := big.NewInt(int64(len(keyAlphabet)))
	for i := range b {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			return "", err
		}
		b[i] = keyAlphabet[v.Int64()]
	}
	return string(b), nil
}
