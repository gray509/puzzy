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

// RespondWithError writes the standard error envelope:
// {"ok":false,"error":{"code":409,"msg":"..."}}
func RespondWithError(w http.ResponseWriter, code int, msg string) {
	RespondWithJSON(w, code, ApiError{
		Ok:    false,
		Error: ErrorInfo{Code: code, Msg: msg},
	})
}

// InternalError logs the real error server-side and sends a generic
// message to the client. Driver and DB internals never reach the wire.
func InternalError(w http.ResponseWriter, op string, err error) {
	log.Printf("%s: %v", op, err)
	RespondWithError(w, http.StatusInternalServerError, "internal server error")
}
