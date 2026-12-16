package analysis

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vyshbuild/internal/api"
	"vyshbuild/internal/server"
	"vyshbuild/internal/upstream"
)

type Service struct {
	root  string
	store upstream.Client
}

func New(root string, store upstream.Client) (*Service, error) {
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	return &Service{root: root, store: store}, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	server.Health(mux, "file-analysis")
	mux.HandleFunc("POST /reports", s.create)
	mux.HandleFunc("GET /reports", s.list)
	mux.HandleFunc("GET /reports/{id}", s.get)
	return mux
}

func (s *Service) create(w http.ResponseWriter, r *http.Request) {
	var req api.CheckRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF ||
		!api.ValidID(req.SubmissionID) || req.SubmissionID != req.ArtifactID ||
		strings.TrimSpace(req.AssignmentID) == "" || len(req.AssignmentID) > 100 ||
		req.Filename == "" || len(req.Filename) > 255 {
		api.Error(w, http.StatusBadRequest, "Некорректные данные для анализа")
		return
	}
	data, err := s.store.Artifact(r.Context(), "/artifacts/"+req.ArtifactID)
	if err != nil {
		var failure *upstream.Failure
		if errors.As(err, &failure) {
			api.Error(w, failure.Status, failure.Message)
		} else {
			s.fail(w, err)
		}
		return
	}
	kind, checks := evaluate(data, req.Filename)
	report := api.Report{
		SubmissionID: req.SubmissionID, AssignmentID: req.AssignmentID,
		Successful: true, Status: api.Passed, ProjectType: kind, Checks: checks, CheckedAt: time.Now().UTC(),
	}
	for _, check := range checks {
		if !check.Passed {
			report.Successful = false
			report.Status = api.Failed
			break
		}
	}
	if err := s.save(report); err != nil {
		s.fail(w, err)
		return
	}
	api.JSON(w, http.StatusCreated, report)
}

func (s *Service) save(report api.Report) error {
	file, err := os.CreateTemp(s.root, ".report-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	writeErr := json.NewEncoder(file).Encode(report)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), filepath.Join(s.root, report.SubmissionID+".json"))
}

func (s *Service) get(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !api.ValidID(id) {
		api.Error(w, http.StatusBadRequest, "Некорректный идентификатор сдачи")
		return
	}
	report, err := s.read(id)
	if errors.Is(err, os.ErrNotExist) {
		api.Error(w, http.StatusNotFound, "Отчёт ещё не сформирован или сдача не найдена")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	api.JSON(w, http.StatusOK, report)
}

func (s *Service) list(w http.ResponseWriter, r *http.Request) {
	assignment := strings.TrimSpace(r.URL.Query().Get("assignment_id"))
	if assignment == "" || len(assignment) > 100 {
		api.Error(w, http.StatusBadRequest, "Укажите assignment_id (до 100 байт)")
		return
	}
	entries, err := os.ReadDir(s.root)
	if err != nil {
		s.fail(w, err)
		return
	}
	reports := make([]api.Report, 0)
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if entry.IsDir() || id == entry.Name() || !api.ValidID(id) {
			continue
		}
		report, err := s.read(id)
		if err != nil {
			s.fail(w, err)
			return
		}
		if report.AssignmentID == assignment {
			reports = append(reports, report)
		}
	}
	sort.SliceStable(reports, func(i, j int) bool {
		return reports[i].CheckedAt.After(reports[j].CheckedAt)
	})
	api.JSON(w, http.StatusOK, reports)
}

func (s *Service) read(id string) (api.Report, error) {
	var report api.Report
	data, err := os.ReadFile(filepath.Join(s.root, id+".json"))
	if err != nil {
		return report, err
	}
	err = json.Unmarshal(data, &report)
	return report, err
}

func (s *Service) fail(w http.ResponseWriter, err error) {
	log.Printf("file-analysis: %v", err)
	api.Error(w, http.StatusInternalServerError, "Ошибка хранилища отчётов")
}
