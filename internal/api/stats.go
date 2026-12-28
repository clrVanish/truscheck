package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"

	"truscheck/internal/checkin"
)

const statsPath = "/api/v1/stats"

type cityStatsResponse struct {
	City                       string `json:"city"`
	WearingUnderwearPercent    int    `json:"wearing_underwear_percent"`
	NotWearingUnderwearPercent int    `json:"not_wearing_underwear_percent"`
	UsersWithCheckins          int    `json:"users_with_checkins"`
}

type statsResponse struct {
	WearingUnderwearPercent    int                 `json:"wearing_underwear_percent"`
	NotWearingUnderwearPercent int                 `json:"not_wearing_underwear_percent"`
	UsersWithCheckins          int                 `json:"users_with_checkins"`
	Cities                     []cityStatsResponse `json:"cities"`
}

type checkInStatsProvider interface {
	Stats(context.Context) (checkin.Stats, error)
}

type statsHandler struct {
	stats  checkInStatsProvider
	logger *slog.Logger
}

func newStatsHandler(stats checkInStatsProvider, logger *slog.Logger) http.Handler {
	return &statsHandler{
		stats:  stats,
		logger: logger,
	}
}

func (h *statsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := userIDFromContext(r.Context()); !ok {
		writeError(w, http.StatusUnauthorized, msgUnauthorized)
		return
	}

	parsed, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(parsed) != 0 {
		writeError(w, http.StatusBadRequest, msgInvalidRequest)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), requestDBTimeout)
	defer cancel()

	summary, err := h.stats.Stats(ctx)
	if err != nil {
		h.writeServerError(w, err)
		return
	}

	cities := make([]cityStatsResponse, 0, len(summary.Cities))
	for _, city := range summary.Cities {
		cities = append(cities, cityStatsResponse{
			City:                       city.City,
			WearingUnderwearPercent:    city.WearingUnderwearPercent,
			NotWearingUnderwearPercent: city.NotWearingUnderwearPercent,
			UsersWithCheckins:          city.UsersWithCheckins,
		})
	}

	writeJSON(w, http.StatusOK, statsResponse{
		WearingUnderwearPercent:    summary.WearingUnderwearPercent,
		NotWearingUnderwearPercent: summary.NotWearingUnderwearPercent,
		UsersWithCheckins:          summary.UsersWithCheckins,
		Cities:                     cities,
	})
}

func (h *statsHandler) writeServerError(w http.ResponseWriter, err error) {
	h.logger.Error("check-in statistics failed", "error", err)
	writeError(w, http.StatusInternalServerError, msgInternalServerError)
}
