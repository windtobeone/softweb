package middleware

import (
	"log"
	"net/http"
	"runtime/debug"
	"time"
)

type responseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.statusCode = code
	rw.ResponseWriter.WriteHeader(code)
}

func Logger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		wrapped := &responseWriter{ResponseWriter: w, statusCode: http.StatusOK}

		defer func() {
			if rec := recover(); rec != nil {
				log.Printf("[PANIC RECOVER] %v\n%s", rec, debug.Stack())
				http.Error(w, `{"code":500,"msg":"Internal Server Error","data":null}`, http.StatusInternalServerError)
			}
			duration := time.Since(start)
			log.Printf("[HTTP] %s %s %d %s %s", r.Method, r.URL.Path, wrapped.statusCode, duration, r.RemoteAddr)
		}()

		next.ServeHTTP(wrapped, r)
	})
}
