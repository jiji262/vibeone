package usage

import "time"

// SessionSummary is the list-safe projection of one session.
type SessionSummary struct {
	Session               Session       `json:"session"`
	Requests              int64         `json:"requests"`
	Attempts              int64         `json:"attempts"`
	Models                []string      `json:"models,omitempty"`
	ActiveSeconds         int64         `json:"activeSeconds"`
	EstimatedCostMicroUSD *int64        `json:"estimatedCostMicroUsd,omitempty"`
	PriceCoverage         PriceCoverage `json:"priceCoverage"`
}

// SessionDetail contains the drill-down facts for a session.
type SessionDetail struct {
	Summary         SessionSummary   `json:"summary"`
	Requests        []RequestSummary `json:"requests"`
	Events          []Event          `json:"events"`
	Artifacts       []Artifact       `json:"artifacts"`
	Observations    []Observation    `json:"observations"`
	ChildSessionIDs []string         `json:"childSessionIds,omitempty"`
	GeneratedAt     time.Time        `json:"generatedAt"` // UTC
}

// RequestSummary is the list-safe projection of one logical request.
type RequestSummary struct {
	Request               LogicalRequest `json:"request"`
	Attempts              int64          `json:"attempts"`
	EstimatedCostMicroUSD *int64         `json:"estimatedCostMicroUsd,omitempty"`
	PriceCoverage         PriceCoverage  `json:"priceCoverage"`
}

// RequestDetail contains the request's attempts and source evidence.
type RequestDetail struct {
	Summary      RequestSummary   `json:"summary"`
	Attempts     []NetworkAttempt `json:"attempts"`
	Events       []Event          `json:"events"`
	Artifacts    []Artifact       `json:"artifacts"`
	Observations []Observation    `json:"observations"`
	GeneratedAt  time.Time        `json:"generatedAt"` // UTC
}

// ArtifactContent carries requested raw evidence without forcing list queries
// to open the artifact store.
type ArtifactContent struct {
	Artifact   Artifact `json:"artifact"`
	Content    []byte   `json:"content"`
	Offset     int64    `json:"offset"`
	TotalBytes int64    `json:"totalBytes"`
	Truncated  bool     `json:"truncated"`
}

// ArtifactQuery selects one bounded byte page of a local artifact.
type ArtifactQuery struct {
	ID     string `json:"id"`
	Offset int64  `json:"offset"`
	Limit  int64  `json:"limit"`
}

// BucketDetail gives the bucket drawer both linked sessions and requests.
type BucketDetail struct {
	Bucket   UsageBucket      `json:"bucket"`
	Sessions []SessionSummary `json:"sessions"`
	Requests []RequestSummary `json:"requests"`
}
