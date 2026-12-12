package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// webFontSetting shares the Web preference row. Recheck that row under
// the store lock so a browser edit cannot be lost during owner approval.
func (s *Service) webFontSetting(role string) ownSetting {
	key := "web.fonts." + role
	read := func(ctx context.Context) (webFontChoice, error) {
		v := webFontChoice{Preset: "default"}
		st := s.store()
		if st == nil {
			return v, errors.New("web font settings need a database")
		}
		_, err := st.Setting(ctx, key, &v)
		return v, err
	}
	return ownSetting{
		Setting: settings.ManagerEntry(key, []string{"get", "set"}),
		get: func(ctx context.Context) (string, error) {
			v, err := read(ctx)
			if err != nil {
				return "", err
			}
			return string(marshalCanonicalJSON(v)), nil
		},
		set: func(ctx context.Context, raw json.RawMessage) (*ownChange, error) {
			var next webFontChoice
			if json.Unmarshal(raw, &next) != nil || !next.normalize() || (next.Preset != "custom" && !slices.Contains(assistantwire.WebFontPresets(role), next.Preset)) {
				return nil, errors.New("invalid font choice for " + key)
			}
			old, err := read(ctx)
			if err != nil {
				return nil, err
			}
			before, after := string(marshalCanonicalJSON(old)), string(marshalCanonicalJSON(next))
			if old == next {
				return &ownChange{summary: after}, nil
			}
			return &ownChange{
				applyChecksProposal: true,
				cardText: func(l i18n.Lang) string {
					return i18n.T(l, "assistant-settings_tool."+settingTitles[key]) + " · " + before + " → " + after
				},
				preview: &settingChangePreview{before: before, after: after},
				apply: func(ctx context.Context) (string, error) {
					st, ok := s.store().(interface {
						UpdateSetting(context.Context, string, func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error)
					})
					if !ok {
						return "", errors.New("web font changes require an atomic settings store")
					}
					saved, err := st.UpdateSetting(ctx, key, func(raw json.RawMessage) (json.RawMessage, error) {
						current := webFontChoice{Preset: "default"}
						if len(raw) > 0 {
							if err := json.Unmarshal(raw, &current); err != nil {
								return nil, err
							}
						}
						if current != old {
							return nil, errors.New("font changed during approval, read it again")
						}
						return json.Marshal(next)
					})
					if err != nil {
						return "", err
					}
					return string(saved), nil
				},
			}, nil
		},
	}
}
