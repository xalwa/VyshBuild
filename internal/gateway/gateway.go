package gateway

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"vyshbuild/internal/api"
	"vyshbuild/internal/server"
	"vyshbuild/internal/upstream"
)

//go:embed web/index.html
var indexHTML []byte

type Gateway struct {
	store    upstream.Client
	analysis upstream.Client
}

func New(store, analysis upstream.Client) *Gateway {
	return &Gateway{store: store, analysis: analysis}
}

func (g *Gateway) Handler() http.Handler {
	mux := http.NewServeMux()
	server.Health(mux, "gateway")
	mux.HandleFunc("GET /health/services", g.health)
	mux.HandleFunc("POST /submissions", g.submit)
	mux.HandleFunc("GET /submissions/{id}/report", g.report)
	mux.HandleFunc("GET /assignments/{assignment_id}/reports", g.summary)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(indexHTML)
	})
	return mux
}

func (g *Gateway) health(w http.ResponseWriter, r *http.Request) {
	statuses := map[string]string{
		"file-store":    healthOf(r.Context(), g.store),
		"file-analysis": healthOf(r.Context(), g.analysis),
	}
	if statuses["file-store"] != "ok" || statuses["file-analysis"] != "ok" {
		api.JSON(w, http.StatusServiceUnavailable, map[string]any{"status": "degraded", "services": statuses})
		return
	}
	api.JSON(w, http.StatusOK, map[string]any{"status": "ok", "services": statuses})
}

func healthOf(parent context.Context, client upstream.Client) string {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	var result struct {
		Status string `json:"status"`
	}
	if err := client.JSON(ctx, http.MethodGet, "/health", "", nil, &result); err != nil {
		return "unavailable"
	}
	if result.Status != "ok" {
		return "unhealthy"
	}
	return "ok"
}

func (g *Gateway) submit(w http.ResponseWriter, r *http.Request) {
	if r.ContentLength > api.MaxUploadSize {
		api.Error(w, http.StatusRequestEntityTooLarge, "Максимальный размер файла — 16 МиБ")
		return
	}
	body := http.MaxBytesReader(w, r.Body, api.MaxUploadSize)
	defer body.Close()

	var sub api.Submission
	err := g.store.JSON(r.Context(), http.MethodPost, "/submissions", r.Header.Get("Content-Type"), body, &sub)
	if err != nil {
		writeFailure(w, err, "")
		return
	}

	check := api.CheckRequest{
		Filename: sub.Filename, SubmissionID: sub.ID, ArtifactID: sub.ArtifactID, AssignmentID: sub.AssignmentID,
	}
	payload, _ := json.Marshal(check)
	var report api.Report
	err = g.analysis.JSON(r.Context(), http.MethodPost, "/reports", "application/json", bytes.NewReader(payload), &report)
	if err != nil {
		writeFailure(w, err, sub.ID)
		return
	}
	api.JSON(w, http.StatusCreated, api.Result{Submission: sub, Status: report.Status, Report: &report})
}

func (g *Gateway) report(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !api.ValidID(id) {
		api.Error(w, http.StatusBadRequest, "Некорректный идентификатор сдачи")
		return
	}
	var report api.Report
	if err := g.analysis.JSON(r.Context(), http.MethodGet, "/reports/"+id, "", nil, &report); err != nil {
		writeFailure(w, err, "")
		return
	}
	api.JSON(w, http.StatusOK, report)
}

func (g *Gateway) summary(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("assignment_id"))
	if id == "" || len(id) > 100 {
		api.Error(w, http.StatusBadRequest, "Укажите assignment_id (до 100 байт)")
		return
	}
	query := "?" + url.Values{"assignment_id": {id}}.Encode()
	var subs []api.Submission
	if err := g.store.JSON(r.Context(), http.MethodGet, "/submissions"+query, "", nil, &subs); err != nil {
		writeFailure(w, err, "")
		return
	}
	var reports []api.Report
	if err := g.analysis.JSON(r.Context(), http.MethodGet, "/reports"+query, "", nil, &reports); err != nil {
		writeFailure(w, err, "")
		return
	}
	byID := make(map[string]*api.Report, len(reports))
	for i := range reports {
		byID[reports[i].SubmissionID] = &reports[i]
	}
	result := api.Summary{
		AssignmentID: id, Total: len(subs), Results: make([]api.Result, 0, len(subs)),
	}
	for _, sub := range subs {
		report := byID[sub.ID]
		row := api.Result{Submission: sub, Status: api.NotChecked, Report: report}
		switch {
		case report == nil:
			result.NotChecked++
		case report.Successful:
			result.Passed++
			row.Status = api.Passed
		default:
			result.Failed++
			row.Status = api.Failed
		}
		result.Results = append(result.Results, row)
	}
	api.JSON(w, http.StatusOK, result)
}

func writeFailure(w http.ResponseWriter, err error, submissionID string) {
	status := http.StatusBadGateway
	message := "Ошибка межсервисного запроса"
	var oversized *http.MaxBytesError
	var failure *upstream.Failure
	switch {
	case errors.As(err, &oversized):
		status, message = http.StatusRequestEntityTooLarge, "Максимальный размер файла — 16 МиБ"
	case errors.As(err, &failure):
		status, message = failure.Status, failure.Message
	}
	if submissionID != "" {
		if status < 500 {
			status = http.StatusBadGateway
		}
		message = "Сдача сохранена. Получить результат проверки не удалось. " + message
	}
	api.JSON(w, status, api.Problem{Message: message, SubmissionID: submissionID})
}
