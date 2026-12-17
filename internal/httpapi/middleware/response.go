package middleware

import (
	"encoding/json"
	"net/http"
)

type apiErrorResponse struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeMiddlewareError(
	w http.ResponseWriter,
	status int,
	code string,
	message string,
) {
	body, _ := json.Marshal(apiErrorResponse{
		Error: apiError{
			Code:    code,
			Message: message,
		},
	})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
