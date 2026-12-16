package redact

import (
	"bytes"
	"cmp"
	"fmt"
	"slices"
)

// Engine executes redaction policies.
type Engine struct {
	scanner *Scanner
	policy  *Policy
}

// NewEngine initializes a redaction engine with the given policy.
// A nil policy defaults to an empty fail-closed policy.
func NewEngine(policy *Policy) (*Engine, error) {
	if policy == nil {
		policy = &Policy{}
	}
	if err := policy.Validate(); err != nil {
		return nil, fmt.Errorf("invalid redaction policy: %w", err)
	}
	s, err := NewScanner()
	if err != nil {
		return nil, err
	}
	return &Engine{scanner: s, policy: policy}, nil
}

// ProcessResult contains the result of redacting a payload.
type ProcessResult struct {
	Content    []byte
	DigestOnly bool
}

type span struct {
	start int
	end   int
}

// Process evaluates a payload (file content or effect value) against the policy.
// It returns the redacted content, a boolean indicating if it should be digest-only,
// or an error if the policy blocks it.
func (e *Engine) Process(pathOrKey string, content []byte) (ProcessResult, error) {
	// First check path-based policy.
	pathAction := e.policy.GetActionForPath(pathOrKey)
	switch pathAction {
	case ActionBlock:
		return ProcessResult{}, fmt.Errorf("blocked by path policy: %s", pathOrKey)
	case ActionDigestOnly:
		return ProcessResult{Content: nil, DigestOnly: true}, nil
	case ActionRedact:
		return ProcessResult{Content: []byte("***"), DigestOnly: false}, nil
	case ActionIgnore:
		// proceed to secret scanning
	default:
		return ProcessResult{}, fmt.Errorf("fail-closed: unrecognized path policy action %q for %s", pathAction, pathOrKey)
	}

	// Scan for secrets.
	findings := e.scanner.Scan(content)
	if len(findings) == 0 {
		return ProcessResult{Content: content, DigestOnly: false}, nil
	}

	// Pass 1: Enforce strict fail-closed precedence across ALL findings before
	// deciding digest-only or redaction. ActionBlock always takes precedence.
	digestOnly := false
	var redactSpans []span
	for _, f := range findings {
		action := e.policy.GetActionForSecret(f.RuleID)
		switch action {
		case ActionBlock:
			return ProcessResult{}, fmt.Errorf("fail-closed: secret %s found in %s with no redaction policy", f.RuleID, pathOrKey)
		case ActionDigestOnly:
			digestOnly = true
		case ActionRedact:
			redactSpans = append(redactSpans, span{start: f.Start, end: f.End})
		case ActionIgnore:
			// explicitly ignored by policy
		default:
			return ProcessResult{}, fmt.Errorf("fail-closed: unrecognized secret policy action %q for %s in %s", action, f.RuleID, pathOrKey)
		}
	}

	if digestOnly {
		return ProcessResult{Content: nil, DigestOnly: true}, nil
	}
	if len(redactSpans) == 0 {
		return ProcessResult{Content: content, DigestOnly: false}, nil
	}

	// Pass 2: Sort and merge overlapping spans to avoid panics or corruption.
	slices.SortFunc(redactSpans, func(a, b span) int {
		if c := cmp.Compare(a.start, b.start); c != 0 {
			return c
		}
		return cmp.Compare(b.end, a.end)
	})
	merged := redactSpans[:0]
	for _, s := range redactSpans {
		if len(merged) > 0 && s.start <= merged[len(merged)-1].end {
			if s.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = s.end
			}
		} else {
			merged = append(merged, s)
		}
	}

	// Single-pass assembly replacing each merged secret span with "***".
	var buf bytes.Buffer
	buf.Grow(len(content))
	pos := 0
	for _, s := range merged {
		buf.Write(content[pos:s.start])
		buf.WriteString("***")
		pos = s.end
	}
	buf.Write(content[pos:])

	return ProcessResult{Content: buf.Bytes(), DigestOnly: false}, nil
}
