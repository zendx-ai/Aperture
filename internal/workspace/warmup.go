package workspace

import (
	"encoding/json"
	"fmt"
	"strings"

	"aperture/internal/domain"
)

// buildWarmupRecipe returns a bounded, task.save-compatible navigation recipe
// for warming a persistent profile without fabricating trust or reputation scores.
func (w *Workspace) buildWarmupRecipe(raw json.RawMessage) (*domain.WarmupRecipeResult, error) {
	var in struct {
		ProfileID    string           `json:"profileId"`
		URLs         []string         `json:"urls"`
		DwellSeconds *int             `json:"dwellSeconds,omitempty"`
		ScrollSteps  *int             `json:"scrollSteps,omitempty"`
		InputMode    domain.InputMode `json:"inputMode,omitempty"`
	}
	if err := strict(raw, &in); err != nil {
		return nil, fail("validation_error", "Provide profileId and 1..10 HTTP(S) urls.", 400)
	}
	if strings.TrimSpace(in.ProfileID) == "" {
		return nil, fail("validation_error", "profileId is required.", 400)
	}
	if len(in.URLs) == 0 || len(in.URLs) > 10 {
		return nil, fail("validation_error", "Provide between 1 and 10 HTTP(S) URLs.", 400)
	}
	dwell := 12
	if in.DwellSeconds != nil {
		dwell = *in.DwellSeconds
	}
	if dwell < 5 || dwell > 60 {
		return nil, fail("validation_error", "dwellSeconds must be between 5 and 60.", 400)
	}
	scrolls := 3
	if in.ScrollSteps != nil {
		scrolls = *in.ScrollSteps
	}
	if scrolls < 1 || scrolls > 6 {
		return nil, fail("validation_error", "scrollSteps must be between 1 and 6.", 400)
	}
	mode := in.InputMode
	if mode == "" {
		mode = "natural"
	}
	if mode != "natural" && mode != "rules" {
		return nil, fail("validation_error", "inputMode must be natural or rules.", 400)
	}

	origins := make([]string, 0, len(in.URLs))
	seen := map[string]bool{}
	for _, u := range in.URLs {
		o, err := origin(u)
		if err != nil {
			return nil, err
		}
		if !seen[o] {
			seen[o] = true
			origins = append(origins, o)
		}
	}

	activeSec := len(in.URLs)*(dwell+15) + 30
	if activeSec > domain.MaximumRunLimits().ActiveSeconds {
		activeSec = domain.MaximumRunLimits().ActiveSeconds
	}
	limits := domain.DefaultRunLimits()
	limits.ActiveSeconds = activeSec
	limits.StepSeconds = max(30, dwell+15)
	limits.MaxPages = 1
	limits.MaxRecords = 1
	limits.MaxDetails = 0

	cfg := domain.TaskConfig{
		Recipe:         domain.RecipeRef{Kind: "portal-collect", Version: 1},
		ProfileID:      in.ProfileID,
		Parameters:     map[string]string{},
		AllowedOrigins: origins,
		InputMode:      mode,
		Formats:        []string{"json"},
		Limits:         limits,
		Source: domain.SourceSpec{
			URL: in.URLs[0],
		},
		Collection: domain.CollectionSpec{
			Rows:     "body",
			Identity: []string{"title"},
			Fields: []domain.FieldSpec{
				{
					Name:      "title",
					Type:      "string",
					Source:    domain.FieldSource{Selector: "h1, title", Read: "text"},
					Required:  false,
					Normalize: "trim",
				},
			},
			Next: domain.PaginationSpec{Kind: "none"},
		},
	}
	cfg.NormalizeForSave()
	if err := w.validateTaskConfig(&cfg); err != nil {
		return nil, err
	}

	steps := make([]string, 0, len(in.URLs)*2)
	for i, u := range in.URLs {
		steps = append(steps, fmt.Sprintf("%d. Navigate to %s (%s input mode)", i*2+1, u, mode))
		steps = append(steps, fmt.Sprintf("%d. Dwell ~%ds with %d progressive scroll steps", i*2+2, dwell, scrolls))
	}
	warnings := []string{
		"Warm-up recipes populate normal browser storage and history locally; Aperture does not compute or guarantee third-party account trust scores.",
	}
	if len(in.URLs) > 1 {
		warnings = append(warnings, "TaskConfig pins Source.URL to the first URL; chain additional URLs as separate warm-up tasks or run steps.")
	}
	return &domain.WarmupRecipeResult{
		Config:   cfg,
		Steps:    steps,
		Warnings: warnings,
	}, nil
}
