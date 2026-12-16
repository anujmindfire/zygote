package cli_test

// JSON contract DTOs for asserting `zyg verify --json` output in black-box CLI tests.

type approvalWarning struct {
	Recording string `json:"recording"`
	Step      *int   `json:"step,omitempty"`
	Class     string `json:"class"`
	Reason    string `json:"reason"`
	Problem   string `json:"problem"`
}

type recordingResult struct {
	Bundle         string `json:"bundle"`
	Verdict        string `json:"verdict"`
	Class          string `json:"class,omitempty"`
	Step           *int   `json:"step,omitempty"`
	StepName       string `json:"step_name,omitempty"`
	Message        string `json:"message,omitempty"`
	ApprovalReason string `json:"approval_reason,omitempty"`
	DurationMs     int64  `json:"duration_ms"`
}

type verifySummary struct {
	Total    int `json:"total"`
	Matched  int `json:"matched"`
	Approved int `json:"approved"`
	Diverged int `json:"diverged"`
	Invalid  int `json:"invalid"`
	Error    int `json:"error"`
}

type verifyReport struct {
	SchemaVersion int               `json:"schema_version"`
	Corpus        string            `json:"corpus"`
	Summary       verifySummary     `json:"summary"`
	ExitCode      int               `json:"exit_code"`
	Recordings    []recordingResult `json:"recordings"`
	Warnings      []approvalWarning `json:"warnings"`
}

type continueOutput struct {
	Status            string `json:"status"`
	ContinuedFromStep int    `json:"continued_from_step"`
	Output            string `json:"output"`
	Steps             int    `json:"steps"`
}
