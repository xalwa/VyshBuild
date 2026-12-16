package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"vyshbuild/internal/api"
	"vyshbuild/internal/server"
)

type Store struct {
	root string
}

func New(root string) (*Store, error) {
	if err := os.MkdirAll(root, 0750); err != nil {
		return nil, err
	}
	return &Store{root: root}, nil
}

func (s *Store) Handler() http.Handler {
	mux := http.NewServeMux()
	server.Health(mux, "file-store")
	mux.HandleFunc("POST /submissions", s.create)
	mux.HandleFunc("GET /submissions", s.list)
	mux.HandleFunc("GET /artifacts/{id}", s.artifact)
	return mux
}

func (s *Store) create(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, api.MaxUploadSize)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var oversized *http.MaxBytesError
		if errors.As(err, &oversized) || errors.Is(err, multipart.ErrMessageTooLarge) {
			api.Error(w, http.StatusRequestEntityTooLarge, "Максимальный размер файла — 16 МиБ")
		} else {
			api.Error(w, http.StatusBadRequest, "Ожидается multipart/form-data с полями student, assignment_id, file")
		}
		return
	}
	defer r.MultipartForm.RemoveAll()

	student := strings.TrimSpace(r.PostForm.Get("student"))
	assignment := strings.TrimSpace(r.PostForm.Get("assignment_id"))
	if len(student) == 0 || len(student) > 200 || len(assignment) == 0 || len(assignment) > 100 {
		api.Error(w, http.StatusBadRequest, "Укажите student (до 200 байт) и assignment_id (до 100 байт)")
		return
	}
	if len(r.MultipartForm.File["file"]) != 1 {
		api.Error(w, http.StatusBadRequest, "Прикрепите один файл в поле file")
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		api.Error(w, http.StatusBadRequest, "Не удалось открыть загруженный файл")
		return
	}
	defer file.Close()
	if header.Size > api.MaxArtifactSize {
		api.Error(w, http.StatusRequestEntityTooLarge, "Максимальный размер файла — 16 МиБ")
		return
	}
	name := filepath.Base(strings.ReplaceAll(header.Filename, "\\", "/"))
	if name == "." || name == "/" || len(name) > 255 {
		api.Error(w, http.StatusBadRequest, "Некорректное имя файла")
		return
	}

	var rawID [16]byte
	if _, err := rand.Read(rawID[:]); err != nil {
		s.fail(w, err)
		return
	}
	id := hex.EncodeToString(rawID[:])
	sub := api.Submission{
		ID: id, ArtifactID: id, Student: student, AssignmentID: assignment,
		Filename: name, Size: header.Size, SubmittedAt: time.Now().UTC(),
	}
	if err := s.save(sub, file); err != nil {
		s.fail(w, err)
		return
	}
	api.JSON(w, http.StatusCreated, sub)
}

func (s *Store) save(sub api.Submission, file io.Reader) error {
	dir, err := os.MkdirTemp(s.root, ".upload-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	artifact, err := os.OpenFile(filepath.Join(dir, "artifact"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(artifact, file)
	if err := errors.Join(copyErr, artifact.Close()); err != nil {
		return err
	}
	data, err := json.Marshal(sub)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "metadata.json"), data, 0600); err != nil {
		return err
	}
	return os.Rename(dir, filepath.Join(s.root, sub.ID))
}

func (s *Store) list(w http.ResponseWriter, r *http.Request) {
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
	result := make([]api.Submission, 0)
	for _, entry := range entries {
		if !entry.IsDir() || !api.ValidID(entry.Name()) {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, entry.Name(), "metadata.json"))
		if err != nil {
			s.fail(w, err)
			return
		}
		var sub api.Submission
		if err := json.Unmarshal(data, &sub); err != nil {
			s.fail(w, err)
			return
		}
		if sub.AssignmentID == assignment {
			result = append(result, sub)
		}
	}
	sort.SliceStable(result, func(i, j int) bool {
		return result[i].SubmittedAt.After(result[j].SubmittedAt)
	})
	api.JSON(w, http.StatusOK, result)
}

func (s *Store) artifact(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !api.ValidID(id) {
		api.Error(w, http.StatusBadRequest, "Некорректный идентификатор артефакта")
		return
	}
	file, err := os.Open(filepath.Join(s.root, id, "artifact"))
	if errors.Is(err, os.ErrNotExist) {
		api.Error(w, http.StatusNotFound, "Артефакт не найден")
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "artifact", info.ModTime(), file)
}

func (s *Store) fail(w http.ResponseWriter, err error) {
	log.Printf("file-store: %v", err)
	api.Error(w, http.StatusInternalServerError, "Ошибка хранилища сдач")
}
