package httpx

import (
	"encoding/json"
	"log"
	"net/http"
)

type ApiError struct {
	Ok    bool      `json:"ok"`
	Error ErrorInfo `json:"error"`
}

type ErrorInfo struct {
	Code int    `json:"code"`
	Msg  string `json:"msg"`
}

func RespondWithJSON(w http.ResponseWriter, code int, payload interface{}) {
	w.Header().Set("Content-Type", "application/json")
	dat, err := json.Marshal(payload)
	if err != nil {
		log.Printf("Error marshalling JSON: %s", err)
		w.WriteHeader(500)
		return
	}
	w.WriteHeader(code)
	w.Write(dat)
}
