package domain

type ValidationError struct{ Field, Message string }
type ValidationDetails struct {
	Field    string    `json:"field,omitempty"`
	Blockers []Blocker `json:"blockers,omitempty"`
}

func (e *ValidationError) Error() string          { return e.Message }
func (e *ValidationError) CodeValue() string      { return "validation_error" }
func (e *ValidationError) FieldPathValue() string { return e.Field }

func invalidField(field, message string) error {
	return &ValidationError{Field: field, Message: message}
}
