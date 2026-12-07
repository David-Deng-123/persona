package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	approvalops "github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// ReadModelGroupSetting returns only providers compatible with this purpose. ModelProvider and ModelPurpose contain
// connection metadata and effective bindings, never API keys, sealed keys, tokens or secret header values.
func (c *Component) ReadModelGroupSetting(ctx context.Context, id string) (string, error) {
	providers := c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, id, providers)
	if err != nil {
		return "", err
	}
	compatible := make([]ModelProvider, 0, len(p.ProviderIDs))
	for _, provider := range providers {
		if slices.Contains(p.ProviderIDs, provider.ID) {
			compatible = append(compatible, provider)
		}
	}
	p = p.Localized(c.RequestCtxLang(ctx))
	raw, err := json.Marshal(map[string]any{"key": ModelKey(id), "purpose": p, "providers": compatible})
	return string(raw), err
}

func modelGroupProviderValue(v json.RawMessage) (string, error) {
	var provider string
	if len(v) == 0 || json.Unmarshal(v, &provider) != nil || strings.TrimSpace(provider) != provider || provider == "" || len(provider) > 512 || strings.ContainsAny(provider, "\r\n\x00") {
		return "", errors.New("value must be one provider ID string from get's purpose.provider_ids")
	}
	return provider, nil
}

// modelGroupProviderChoice is deliberately checked before a card or a probe. An unknown or incompatible value can
// neither create an approval nor cause a paid request, and the refusal tells the assistant exactly what is configured.
func modelGroupProviderChoice(p ModelPurpose, providers []ModelProvider, id string) (ModelProvider, error) {
	for _, provider := range providers {
		if provider.ID == id && slices.Contains(p.ProviderIDs, id) {
			return provider, nil
		}
	}
	choices := strings.Join(p.ProviderIDs, ", ")
	if choices == "" {
		choices = "(none configured)"
	}
	return ModelProvider{}, fmt.Errorf("%q is not a valid provider for %s; valid configured providers: %s", id, ModelKey(p.ID), choices)
}

// TestModelGroupProvider is the read-only test action. It uses the existing launcher check and returns an ordinary
// result even when the remote check fails: the structured check, not a tool transport error, is what failed.
func (c *Component) TestModelGroupProvider(ctx context.Context, id, action string, v json.RawMessage) (string, error) {
	if action != "test" {
		return "", fmt.Errorf("%s does not take %q", ModelKey(id), action)
	}
	providerID, err := modelGroupProviderValue(v)
	if err != nil {
		return "", err
	}
	providers := c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, id, providers)
	if err != nil {
		return "", err
	}
	provider, err := modelGroupProviderChoice(p, providers, providerID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, LauncherCheckTimeout)
	defer cancel()
	machine, check, err := c.CheckModelProvider(ctx, provider, "", "model_run")
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(map[string]any{"key": ModelKey(id), "provider": providerID, "machine": machine, "check": check, "api_warning": c.BindingAPIWarning(ctx, p.Kind, assistantwire.ModelBinding{Provider: providerID, Model: provider.Model})})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// modelGroupProviderPreparation is one validated provider edit at one model-record revision.
type modelGroupProviderPreparation struct {
	purpose         ModelPurpose
	binding         assistantwire.ModelBinding
	before, after   assistantwire.ModelBinding
	inheritedBefore bool
	unchanged       bool
	apiWarning      string
}

func (p modelGroupProviderPreparation) card(l i18n.Lang) string {
	before := ModelGroupCardBinding(l, p.before)
	after := ModelGroupCardBinding(l, p.after)
	if p.inheritedBefore {
		before += " (" + i18n.T(l, "assistant-settings_tool.model_group_inherited") + ")"
	} else {
		before += " (" + i18n.T(l, "assistant-settings_tool.model_group_explicit") + ")"
	}
	after += " (" + i18n.T(l, "assistant-settings_tool.model_group_explicit") + ")"
	text := i18n.T(l, "assistant-settings_tool.change_model_group_provider", i18n.Args{
		"purpose": PurposeName(l, p.purpose.ID) + " (" + ModelKey(p.purpose.ID) + ")",
		"before":  before,
		"after":   after,
	})
	if p.apiWarning != "" {
		text += "\n\n" + i18n.T(l, "assistant-models.claude_api_warning")
	}
	return text
}

// ModelGroupCardBinding formats a model binding without credentials for a settings approval.
func ModelGroupCardBinding(l i18n.Lang, b assistantwire.ModelBinding) string {
	provider, model := b.Provider, b.Model
	if provider == "" {
		provider = i18n.T(l, "assistant-settings_tool.none")
	}
	if model == "" {
		model = i18n.T(l, "assistant-settings_tool.none")
	}
	text := provider + " · " + model
	if b.Effort != "" {
		text += " · effort=" + b.Effort
	}
	return text
}

// prepareModelGroupProviderLocked follows the HTTP model-config update's compatibility, inheritance, triage and
// validation path. The caller holds the model configuration lock so the validated revision and the eventual write cannot drift apart.
func (c *Component) prepareModelGroupProviderLocked(ctx context.Context, id, providerID string) (modelGroupProviderPreparation, error) {
	var out modelGroupProviderPreparation
	if c.host.Store() == nil {
		return out, i18n.Err("assistant-models.err_no_database")
	}
	providers := c.ModelProviders(ctx)
	p, err := c.ModelPurpose(ctx, id, providers)
	if err != nil {
		return out, err
	}
	selected, err := modelGroupProviderChoice(p, providers, providerID)
	if err != nil {
		return out, err
	}
	out.purpose, out.before, out.inheritedBefore = p, p.Effective, p.Override.Provider == ""
	if p.Override.Provider == providerID {
		out.unchanged = true
		return out, nil
	}
	raw, _ := json.Marshal(providerID)
	b, err := PatchModel(p.Override, ModelPatch{Provider: raw})
	if err != nil {
		return out, err
	}
	base, _, err := c.ModelBaseline(ctx, p)
	if err != nil {
		return out, err
	}
	effective := EffectiveModel(p, base, b)
	if body, err := c.TriageInUse(ctx, id, effective); err != nil {
		return out, err
	} else if body != nil {
		return out, fmt.Errorf("%v", body["error"])
	}
	if err := c.ValidateModel(ctx, p, effective, providers); err != nil {
		return out, err
	}
	out.binding, out.after = b, effective
	out.apiWarning = c.BindingAPIWarning(ctx, p.Kind, effective)
	if out.after.Model == "" {
		out.after.Model = selected.Model
	}
	return out, nil
}

// ModelGroupChange holds an exact provider edit prepared against the current model configuration.
type ModelGroupChange struct {
	id, providerID string
	prep           modelGroupProviderPreparation
	summary        string
}

// PrepareModelGroupChange validates the proposed provider and captures the current model revision.
func (c *Component) PrepareModelGroupChange(ctx context.Context, id string, raw json.RawMessage) (ModelGroupChange, error) {
	providerID, err := modelGroupProviderValue(raw)
	if err != nil {
		return ModelGroupChange{}, err
	}
	c.LockModels()
	prep, err := c.prepareModelGroupProviderLocked(ctx, id, providerID)
	c.UnlockModels()
	if err != nil {
		return ModelGroupChange{}, err
	}
	change := ModelGroupChange{id: id, providerID: providerID, prep: prep}
	if prep.unchanged {
		change.summary = fmt.Sprintf("%s already has provider %s; nothing to change.", ModelKey(id), providerID)
		if warning := c.BindingAPIWarning(ctx, prep.purpose.Kind, prep.purpose.Effective); warning != "" {
			change.summary += "\n\n" + warning
		}
	}
	return change, nil
}

// Unchanged returns the tool result and reports whether the provider already matches.
func (c ModelGroupChange) Unchanged() (string, bool) { return c.summary, c.prep.unchanged }

// Approval returns the card text in the requested language and its saved revision.
func (c ModelGroupChange) Approval(l i18n.Lang) (string, int64) {
	return c.prep.card(l), c.prep.purpose.Revision
}

// ApplyModelGroupChange revalidates the exact approved card under the model-configuration lock. A record revision
// or approved effective-binding change invalidates the approval instead of rebasing it onto something else.
func (c *Component) ApplyModelGroupChange(ctx context.Context, change ModelGroupChange, l i18n.Lang, approved string) (string, error) {
	id, providerID, revision := change.id, change.providerID, change.prep.purpose.Revision
	c.LockModels()
	fresh, err := c.prepareModelGroupProviderLocked(ctx, id, providerID)
	if err != nil {
		c.UnlockModels()
		return "", fmt.Errorf("%w: revalidate the approved model-group provider: %v", approvalops.ErrNotApplied, err)
	}
	if fresh.unchanged || fresh.purpose.Revision != revision || fresh.card(l) != approved {
		c.UnlockModels()
		return "", fmt.Errorf("the model group or its providers changed after the card was shown, so nothing was saved: %w", approvalops.ErrStale)
	}
	err = c.WriteModelRecord(ctx, id, fresh.purpose.Revision, fresh.binding, nil, false)
	c.UnlockModels()
	if err != nil {
		return "", err
	}
	text, err := c.ReadModelGroupSetting(ctx, id)
	if err != nil {
		return fmt.Sprintf("Saved %s, but reading back the saved view failed: %v", ModelKey(id), err), nil
	}
	return text, nil
}
