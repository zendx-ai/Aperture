package domain

type ValidationError struct{ Field, Message string }
type ValidationDetails struct {
	Field           string           `json:"field,omitempty"`
	Blockers        []Blocker        `json:"blockers,omitempty"`
	ProxyIPMismatch *ProxyIPMismatch `json:"proxyIpMismatch,omitempty"`
	Health          *SessionHealth   `json:"health,omitempty"`
}

// Structured details stay out of the durable error message and diagnostic logs.
type ProxyIPMismatch struct {
	Expected  string `json:"expected"`
	Observed  string `json:"observed"`
	CheckedAt string `json:"checkedAt"`
}

func (e *ValidationError) Error() string          { return e.Message }
func (e *ValidationError) CodeValue() string      { return "validation_error" }
func (e *ValidationError) FieldPathValue() string { return e.Field }

func invalidField(field, message string) error {
	return &ValidationError{Field: field, Message: message}
}
