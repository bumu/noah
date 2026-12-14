package handlers

import (
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"

	"noah/apps/apigw/data/schema"
	sensitivev1 "noah/gen/go/apigw/v1"

	"github.com/go-chi/render"
)

func (deps registerDeps) GetSensitive(w http.ResponseWriter, r *http.Request) {
	ret, err := deps.SensitiveRepo.Get(r.Context(), 1)
	if err != nil {
		http.Error(w, "get sensitive error", http.StatusInternalServerError)
		return
	}

	render.JSON(w, r, &ret)
}

func (deps registerDeps) ListSensitive(w http.ResponseWriter, r *http.Request) {
	offset := 0
	limit := 10

	ret, err := deps.SensitiveRepo.List(r.Context(), limit, offset)
	if err != nil {
		http.Error(w, "list sensitive error", http.StatusInternalServerError)
		return
	}

	render.JSON(w, r, &ret)
}

func (deps registerDeps) CreateSensitive(w http.ResponseWriter, r *http.Request) {
	p, err := io.ReadAll(r.Body)
	if err != nil {
		w.Write([]byte("create sensitive error" + err.Error()))
		return
	}

	println(err == nil, p)

	var ret sensitivev1.SensitiveRequest

	err = json.Unmarshal(p, &ret)
	if err != nil {
		w.Write([]byte("create sensitive error" + err.Error()))
		return
	}

	fmt.Printf("create sensitive +%v\n", ret.Category)
	schema := schema.Sensitive{
		Category:    ret.Category,
		CountryCode: ret.CountryCode,
		Content:     ret.Content,
	}

	err = deps.SensitiveRepo.Create(r.Context(), &schema)
	if err != nil {
		http.Error(w, "create sensitive error", http.StatusInternalServerError)
		return
	}

	w.Write([]byte("create sensitive"))
}

func (deps registerDeps) UpdateSensitive(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("update sensitive"))
}

func (deps registerDeps) DeleteSensitive(w http.ResponseWriter, r *http.Request) {
	w.Write([]byte("delete sensitive"))
}
