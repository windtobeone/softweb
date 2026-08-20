package handler

import (
	"encoding/json"
	"net/http"
)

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

func Success(w http.ResponseWriter, data interface{}) {
	JSONResponse(w, http.StatusOK, 200, "success", data)
}

func SuccessMsg(w http.ResponseWriter, msg string, data interface{}) {
	JSONResponse(w, http.StatusOK, 200, msg, data)
}

func Error(w http.ResponseWriter, code int, msg string) {
	JSONResponse(w, http.StatusOK, code, msg, nil)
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

func ServerError(w http.ResponseWriter, msg string) {
	JSONResponse(w, http.StatusInternalServerError, 500, msg, nil)
}
