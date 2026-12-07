package assistant

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
)

// modelGroupOwnSettings exposes the existing model configuration through the same approval gate as other own settings.
// Provider IDs, effective bindings and revisions come from modelPurpose; no credential field is part of either view.
func (s *Service) modelGroupOwnSettings() []ownSetting {
	actions := []string{"get", "set", "test"}
	out := make([]ownSetting, 0, len(models.BackgroundModelGroupIDs))
	for _, id := range models.BackgroundModelGroupIDs {
		id := id
		out = append(out, ownSetting{
			Setting: Setting{
				Key:     models.ModelKey(id),
				Title:   models.PurposeName(i18n.En, id),
				Actions: actions,
				About:   "provider for this background model group; get returns the effective provider, model, effort and revision plus valid provider IDs; set waits for phone approval and a provider change clears the old provider's model, effort and permission mode; test makes one bounded connection request and saves no model-group setting",
				Value:   "provider ID string from get's purpose.provider_ids (set and test)",
			},
			get: func(ctx context.Context) (string, error) { return s.models().ReadModelGroupSetting(ctx, id) },
			set: func(ctx context.Context, v json.RawMessage) (*ownChange, error) {
				return s.setModelGroupProvider(ctx, id, v)
			},
			change: func(ctx context.Context, action string, v json.RawMessage) (*ownChange, error) {
				text, err := s.models().TestModelGroupProvider(ctx, id, action, v)
				if err != nil {
					return nil, err
				}
				return &ownChange{summary: text}, nil
			},
			cardTitle: func(l i18n.Lang) string { return models.PurposeName(l, id) },
		})
	}
	return out
}

func (s *Service) setModelGroupProvider(ctx context.Context, id string, v json.RawMessage) (*ownChange, error) {
	plan, err := s.models().PrepareModelGroupChange(ctx, id, v)
	if err != nil {
		return nil, err
	}
	if summary, unchanged := plan.Unchanged(); unchanged {
		return &ownChange{summary: summary}, nil
	}
	l := s.lang(ctx)
	approved, revision := plan.Approval(l)
	return &ownChange{
		applyChecksProposal: true,
		revision:            &revision,
		cardText:            func(lang i18n.Lang) string { text, _ := plan.Approval(lang); return text },
		apply: func(ctx context.Context) (string, error) {
			return s.models().ApplyModelGroupChange(ctx, plan, l, approved)
		},
	}, nil
}
