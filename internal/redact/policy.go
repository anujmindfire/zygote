package redact

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// Action represents a policy action.
type Action string

const (
	// ActionRedact strips the secret.
	ActionRedact Action = "redact"
	// ActionDigestOnly hashes the content.
	ActionDigestOnly Action = "digest-only"
	// ActionBlock blocks export.
	ActionBlock Action = "block"
	// ActionIgnore skips.
	ActionIgnore Action = "ignore"
)

// IsValid reports whether a is a recognized policy action.
func (a Action) IsValid() bool {
	switch a {
	case ActionRedact, ActionDigestOnly, ActionBlock, ActionIgnore:
		return true
	default:
		return false
	}
}

// PolicyRule defines a rule.
type PolicyRule struct {
	ID     string `yaml:"id"`
	Path   string `yaml:"path"` // glob pattern
	Action Action `yaml:"action"`
}

// Policy defines the redaction configuration.
type Policy struct {
	Rules []PolicyRule `yaml:"rules"`
}

// Validate checks that all rules in the policy have valid actions and glob patterns.
func (p *Policy) Validate() error {
	if p == nil {
		return nil
	}
	for i, r := range p.Rules {
		if !r.Action.IsValid() {
			return fmt.Errorf("redact policy rule %d: invalid action %q", i, r.Action)
		}
		if r.Path != "" {
			if _, err := path.Match(r.Path, ""); err != nil {
				return fmt.Errorf("redact policy rule %d: invalid path glob %q: %w", i, r.Path, err)
			}
		}
	}
	return nil
}

// LoadPolicy loads a policy from a file.
func LoadPolicy(filePath string) (*Policy, error) {
	b, err := os.ReadFile(filePath) //nolint:gosec // user/repo-configured redaction policy file path
	if err != nil {
		if os.IsNotExist(err) {
			return &Policy{}, nil // default empty policy
		}
		return nil, err
	}

	var p Policy
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return &p, nil
}

// GetActionForSecret looks up the action for a secret ID.
// Unrecognized or missing actions fail closed to ActionBlock (FR-9.5).
func (p *Policy) GetActionForSecret(id string) Action {
	if p == nil {
		return ActionBlock
	}
	for _, r := range p.Rules {
		if r.ID == id {
			if !r.Action.IsValid() {
				return ActionBlock
			}
			return r.Action
		}
	}
	return ActionBlock // FR-9.5 Fail closed
}

// GetActionForPath looks up the action for a given file path.
// Patterns without a slash match against both the full normalized path and its basename.
// Invalid globs or unrecognized actions fail closed to ActionBlock (FR-9.5).
func (p *Policy) GetActionForPath(targetPath string) Action {
	if p == nil {
		return ActionIgnore
	}
	norm := filepath.ToSlash(targetPath)
	base := path.Base(norm)
	for _, r := range p.Rules {
		if r.Path == "" {
			continue
		}
		matched, err := path.Match(r.Path, norm)
		if err != nil {
			return ActionBlock // fail closed on invalid glob
		}
		if !matched && !strings.ContainsRune(r.Path, '/') {
			matched, err = path.Match(r.Path, base)
			if err != nil {
				return ActionBlock
			}
		}
		if matched {
			if !r.Action.IsValid() {
				return ActionBlock
			}
			return r.Action
		}
	}
	return ActionIgnore
}
