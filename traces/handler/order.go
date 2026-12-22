package handler

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"

	"observability/traces/middleware"
	"observability/traces/model"
	"observability/traces/service"
)

func Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Order 返回处理 /api/order 的 handler，内部调用业务层。
func Order(db *sql.DB) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		logger := middleware.LoggerFrom(r.Context())
		id := r.URL.Query().Get("id")
		fail := r.URL.Query().Get("fail") == "1"

		o, err := service.GetOrder(r.Context(), db, id, fail)
		switch {
		case errors.Is(err, model.ErrNotFound):
			logger.Error("order query failed", "err", err.Error(), "order_id", id)
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "order not found"})
		case errors.Is(err, service.ErrSimulatedFailure):
			logger.Error("order query failed", "err", err.Error(), "order_id", id)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db timeout"})
		case err != nil:
			logger.Error("order query failed", "err", err.Error(), "order_id", id)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "db error"})
		default:
			logger.Info("order query ok", "order_id", id)
			writeJSON(w, http.StatusOK, o)
		}
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
