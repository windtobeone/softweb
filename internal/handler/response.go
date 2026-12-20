package handler

import (
	"encoding/json"
	"net/http"
)

const MaxJSONBodyBytes = 2 << 20 // 2 MB cap for JSON API request payloads

type APIResponse struct {
	Code int         `json:"code"`
	Msg  string      `json:"msg"`
	Data interface{} `json:"data"`
}

func JSONResponse(w http.ResponseWriter, httpStatus int, code int, msg string, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(httpStatus)
	_ = json.NewEncoder(w).Encode(APIResponse{
		Code: code,
		Msg:  msg,
		Data: data,
	})
}

func DecodeJSON(w http.ResponseWriter, r *http.Request, dst interface{}) error {
	r.Body = http.MaxBytesReader(w, r.Body, MaxJSONBodyBytes)
	return json.NewDecoder(r.Body).Decode(dst)
}

func Success(w http.ResponseWriter, data interface{}) {
	JSONResponse(w, http.StatusOK, 200, "success", data)
}

func SuccessMsg(w http.ResponseWriter, msg string, data interface{}) {
	JSONResponse(w, http.StatusOK, 200, msg, data)
}

func BadRequest(w http.ResponseWriter, msg string) {
	JSONResponse(w, http.StatusBadRequest, 400, msg, nil)
}

func Unauthorized(w http.ResponseWriter, msg string) {
	JSONResponse(w, http.StatusUnauthorized, 401, msg, nil)
}

func NotFound(w http.ResponseWriter, msg string) {
	JSONResponse(w, http.StatusNotFound, 404, msg, nil)
}

func MethodNotAllowed(w http.ResponseWriter, allow string) {
	if allow != "" {
		w.Header().Set("Allow", allow)
	}
	JSONResponse(w, http.StatusMethodNotAllowed, 405, "Method not allowed", nil)
}

func ServerError(w http.ResponseWriter, msg string) {
	JSONResponse(w, http.StatusInternalServerError, 500, msg, nil)
}
