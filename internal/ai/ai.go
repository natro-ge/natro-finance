// Package ai suggests categories for merchants that rules and MCC codes
// couldn't place, using Claude Haiku 5.5. Only normalized merchant names and
// the category list are sent: never amounts, dates, accounts or people
// (PLAN.md sections 2 and 7.6).
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// Model is the model PLAN.md names for categorization.
const Model = "claude-haiku-5-5"

// Unknown is the answer for a merchant whose name gives no clue.
const Unknown = "Unknown"

// Suggestion is the model's answer for one merchant.
type Suggestion struct {
	Merchant   string  `json:"merchant"`
	Category   string  `json:"category"`
	Confidence float64 `json:"confidence"`
}

// Suggester calls the Claude API.
type Suggester struct {
	client anthropic.Client
	model  string
}

// New builds a suggester with the given API key.
func New(apiKey string) *Suggester {
	return &Suggester{
		client: anthropic.NewClient(option.WithAPIKey(apiKey), option.WithMaxRetries(2),
			option.WithRequestTimeout(90*time.Second)),
		model: Model,
	}
}

const systemPrompt = `You categorize merchant names from the card statements of a person in Georgia (the country; currency GEL).
Names come from card terminals: they can be Latin or Georgian script, abbreviated, transliterated, or include a city or a legal form (LTD, LLC, შპს).
For each merchant, pick the single category from the list that a typical shopper there would spend on.
Use "Unknown" when the name gives no reasonable clue; a wrong guess is worse than "Unknown".
Confidence is your probability (0 to 1) that the category is right.`

// Suggest asks for categories for up to ~50 merchants at once.
func (s *Suggester) Suggest(ctx context.Context, merchants, categories []string) ([]Suggestion, error) {
	if len(merchants) == 0 {
		return nil, nil
	}
	enum := append(append([]string{}, categories...), Unknown)
	schema := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"results": map[string]any{
				"type": "array",
				"items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"merchant":   map[string]any{"type": "string"},
						"category":   map[string]any{"type": "string", "enum": enum},
						"confidence": map[string]any{"type": "number"},
					},
					"required":             []string{"merchant", "category", "confidence"},
					"additionalProperties": false,
				},
			},
		},
		"required":             []string{"results"},
		"additionalProperties": false,
	}
	input, _ := json.Marshal(map[string]any{"categories": categories, "merchants": merchants})

	resp, err := s.client.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     s.model,
		MaxTokens: 8000,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock("Categorize these merchants:\n" + string(input))),
		},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortLow, // a simple classification
			Format: anthropic.JSONOutputFormatParam{Schema: schema},
		},
	})
	if err != nil {
		var apiErr *anthropic.Error
		if errors.As(err, &apiErr) {
			return nil, fmt.Errorf("claude API: HTTP %d", apiErr.StatusCode)
		}
		return nil, fmt.Errorf("claude API: %w", err)
	}
	switch resp.StopReason {
	case anthropic.StopReasonRefusal:
		return nil, errors.New("claude declined the request")
	case anthropic.StopReasonMaxTokens:
		return nil, errors.New("answer was cut off; try fewer merchants per request")
	}
	var text strings.Builder
	for _, block := range resp.Content {
		if t, ok := block.AsAny().(anthropic.TextBlock); ok {
			text.WriteString(t.Text)
		}
	}
	var out struct {
		Results []Suggestion `json:"results"`
	}
	if err := json.Unmarshal([]byte(text.String()), &out); err != nil {
		return nil, fmt.Errorf("unexpected answer: %w", err)
	}
	return out.Results, nil
}
