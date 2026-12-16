package api

import (
	"encoding/json"
	"net/http"
	"time"
)

const MaxArtifactSize = 16 << 20
const MaxUploadSize = MaxArtifactSize + (64 << 10)

const (
	Passed     = "PASSED"
	Failed     = "FAILED"
	NotChecked = "NOT_CHECKED"
)

type Submission struct {
	ID           string    `json:"submission_id"`
	ArtifactID   string    `json:"artifact_id"`
	Student      string    `json:"student"`
	AssignmentID string    `json:"assignment_id"`
	Filename     string    `json:"filename"`
	Size         int64     `json:"size_bytes"`
	SubmittedAt  time.Time `json:"submitted_at"`
}

type CheckRequest struct {
	Filename     string `json:"filename"`
	SubmissionID string `json:"submission_id"`
	ArtifactID   string `json:"artifact_id"`
	AssignmentID string `json:"assignment_id"`
}

type Check struct {
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Detail string `json:"detail"`
}

type Report struct {
	SubmissionID string    `json:"submission_id"`
	AssignmentID string    `json:"assignment_id"`
	Status       string    `json:"status"`
	Successful   bool      `json:"successful"`
	ProjectType  string    `json:"project_type"`
	Checks       []Check   `json:"checks"`
	CheckedAt    time.Time `json:"checked_at"`
}

type Result struct {
	Submission Submission `json:"submission"`
	Status     string     `json:"status"`
	Report     *Report    `json:"report,omitempty"`
}

type Summary struct {
	AssignmentID string   `json:"assignment_id"`
	Total        int      `json:"total"`
	Passed       int      `json:"passed"`
	Failed       int      `json:"failed"`
	NotChecked   int      `json:"not_checked"`
	Results      []Result `json:"results"`
}

type Problem struct {
	Message      string `json:"error"`
	SubmissionID string `json:"submission_id,omitempty"`
}

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, Problem{Message: message})
}

func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
