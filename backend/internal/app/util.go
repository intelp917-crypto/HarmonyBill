package app

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

type apiError struct {
	Status int
	Code   string
	Msg    string
}

func (e *apiError) Error() string { return e.Msg }

func errf(status int, code, msg string) error {
	return &apiError{Status: status, Code: code, Msg: msg}
}

func badReq(msg string) error { return errf(http.StatusBadRequest, "BAD_REQUEST", msg) }
func notFound(msg string) error { return errf(http.StatusNotFound, "NOT_FOUND", msg) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code})
}

func writeAppErr(w http.ResponseWriter, err error) {
	var ae *apiError
	if errors.As(err, &ae) {
		writeErr(w, ae.Status, ae.Code, ae.Msg)
		return
	}
	writeErr(w, http.StatusInternalServerError, "INTERNAL", "خطای داخلی سرور: "+err.Error())
}

func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
	if err != nil {
		return badReq("خواندن درخواست ناموفق بود")
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, v); err != nil {
		return badReq("ساختار داده ارسالی نامعتبر است")
	}
	return nil
}

func qInt(r *http.Request, key string, def int64) int64 {
	v := strings.TrimSpace(r.URL.Query().Get(key))
	if v == "" {
		return def
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return def
	}
	return n
}

func qStr(r *http.Request, key string) string {
	return strings.TrimSpace(r.URL.Query().Get(key))
}

func pathInt(r *http.Request, name string) (int64, error) {
	v := r.PathValue(name)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, badReq("شناسه نامعتبر است")
	}
	return n, nil
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// nullable converts 0 to nil for optional foreign keys.
func nullID(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullStr(s string) any {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	return s
}
