package domain

import (
	"encoding/json"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type WebsiteAccount struct {
	ID       string `json:"id"`
	Revision int    `json:"revision"`
	Platform string `json:"platform"`
	Username string `json:"username,omitempty"`
	Email    string `json:"email,omitempty"`
}

type ProfileAccounts struct {
	ProfileID        string           `json:"profileId"`
	Items            []WebsiteAccount `json:"items"`
	ExpectedProxyIP  string           `json:"expectedProxyIp,omitempty"`
	LastVerifiedExit *LaunchExit      `json:"lastVerifiedExit,omitempty"`
}

// LaunchExit is the result of an existing proxy check made for a successful
// launch. It is historical evidence, never a claim about a website login.
type LaunchExit struct {
	ExitIP    string `json:"exitIp"`
	Country   string `json:"country,omitempty"`
	CheckedAt string `json:"checkedAt"`
}

type AccountMatch struct {
	ProfileID   string `json:"profileId"`
	ProfileName string `json:"profileName"`
	Platform    string `json:"platform"`
}

type AccountMatches struct {
	Items     []AccountMatch `json:"items"`
	Total     int            `json:"total"`
	Truncated bool           `json:"truncated"`
}

type AccountCommandInput struct {
	Platform         string `json:"platform"`
	Username         string `json:"username"`
	Email            string `json:"email"`
	ID               string `json:"id"`
	ExpectedRevision int    `json:"expectedRevision"`
	Query            string `json:"query"`
}

// IsAccountLookup identifies non-mutating directory reads. Access still depends
// on the command and its input, including the human-only search form.
func IsAccountLookup(kind string) bool {
	return kind == "account.list" || kind == "account.find"
}

func isAccountCommand(kind string) bool {
	return IsAccountLookup(kind) || kind == "account.save" || kind == "account.remove"
}

func DecodeAccountCommandInput(c Command) (AccountCommandInput, error) {
	var input AccountCommandInput
	if c.Type != "account.find" && strings.TrimSpace(c.ProfileID) == "" {
		return input, fmt.Errorf("profileId is required")
	}
	if c.Type == "account.list" {
		return input, nil
	}

	fields, err := objectFields(c.Input)
	if err != nil || !utf8.Valid(c.Input) {
		return input, fmt.Errorf("account input must be a JSON object with unique fields")
	}
	allowed := []string{"platform", "username", "email"}
	switch c.Type {
	case "account.find":
		if _, loose := fields["query"]; loose {
			allowed = []string{"query"}
		}
	case "account.save":
		allowed = append(allowed, "id", "expectedRevision")
	case "account.remove":
		allowed = []string{"id", "expectedRevision"}
	}
	for field, value := range fields {
		if !slices.Contains(allowed, field) || string(value) == "null" {
			return input, fmt.Errorf("account input contains an unsupported or null field")
		}
	}
	if json.Unmarshal(c.Input, &input) != nil {
		return AccountCommandInput{}, fmt.Errorf("account input has a field with an invalid type")
	}
	if _, loose := fields["query"]; loose {
		if hasAccountLineBreakOrControl(input.Query) || strings.TrimSpace(input.Query) == "" {
			return AccountCommandInput{}, fmt.Errorf("query must contain single-line text without control characters")
		}
		input.Query = strings.TrimSpace(input.Query)
		return input, nil
	}

	_, hasID := fields["id"]
	_, hasRevision := fields["expectedRevision"]
	if c.Type == "account.remove" || hasID || hasRevision {
		if !hasID || !hasRevision || strings.TrimSpace(input.ID) == "" || len(input.ID) > 120 ||
			hasAccountLineBreakOrControl(input.ID) || input.ExpectedRevision < 1 {
			return AccountCommandInput{}, fmt.Errorf("provide an account id and a positive expectedRevision together")
		}
	}
	if c.Type == "account.remove" {
		return input, nil
	}

	platform := strings.TrimSpace(input.Platform)
	username := strings.TrimSpace(input.Username)
	email := strings.TrimSpace(input.Email)
	if platform == "" || hasAccountLineBreakOrControl(input.Platform) || utf8.RuneCountInString(platform) > 80 {
		return AccountCommandInput{}, fmt.Errorf("platform must contain 1 to 80 single-line characters without control characters")
	}
	if hasAccountLineBreakOrControl(input.Username) || utf8.RuneCountInString(username) > 160 {
		return AccountCommandInput{}, fmt.Errorf("username must contain at most 160 single-line characters without control characters")
	}
	if hasAccountLineBreakOrControl(input.Email) || email != "" && !validAccountEmail(email) {
		return AccountCommandInput{}, fmt.Errorf("email must be a single email address of at most 254 characters")
	}
	if username == "" && email == "" {
		return AccountCommandInput{}, fmt.Errorf("provide a username or email")
	}
	input.Platform, input.Username, input.Email = platform, username, email
	return input, nil
}

func hasAccountLineBreakOrControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	})
}

func validAccountEmail(value string) bool {
	if utf8.RuneCountInString(value) > 254 {
		return false
	}
	address, err := mail.ParseAddress(value)
	if err != nil || address.Name != "" {
		return false
	}
	return address.Address == value || address.String() == "<"+value+">"
}
